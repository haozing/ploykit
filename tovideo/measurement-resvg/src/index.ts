/**
 * Real MeasurementProvider backed by the same @resvg/resvg-js rasterizer that
 * renders the artifact.
 *
 * Performance shape: rasterizing every candidate line or cumulative prefix
 * would reload system fonts hundreds of times and grow the canvas linearly
 * with prefix length (O(L^2) pixels), so measurement is:
 *   1. deduplicate break units (word / space / wide char) and measure each
 *      unique unit's advance once (`u+u - u`, spaces via `"x x" - "xx"`), in
 *      batches bounded by a raster pixel budget;
 *   2. wrap greedily using prefix sums of those unit advances;
 *   3. rasterize only the final lines once more and publish their exact ink
 *      widths (the cache is a bounded LRU keyed by font set + style + text);
 *   4. rasterize the unwrapped text once for `naturalWidth`, the metric a
 *      definition template needs to size a single-line frame.
 *
 * Contract:
 *   - line `width` is the rasterized ink extent of that line, in CSS pixels,
 *     using the same font stack and size the backend will use;
 *   - `naturalWidth` is the ink extent of the whole trimmed text with no
 *     wrapping, and `wrapSlack` is the per-text difference between the
 *     smallest one-line `maxWidth` and `naturalWidth` (advance vs exact ink);
 *   - `height` is `lines.length * fontSize * lineHeight`, matching the baseline
 *     math both reference backends use;
 *   - spaces have no ink, so their advance is derived from `"x x" - "xx"`.
 *
 * Identity is not decorative: `fontFingerprint` hashes the OS font directory
 * metadata plus the resvg version, so changing the font set changes provenance.
 * When `fontFiles` is supplied the identity instead hashes each file's absolute
 * path, byte size and content SHA-256: the set is closed (system fonts are not
 * loaded), so OS font metadata must not leak into provenance.
 */

import { createHash } from 'node:crypto';
import { accessSync, constants, readdirSync, readFileSync, statSync } from 'node:fs';
import { homedir } from 'node:os';
import { isAbsolute, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { Resvg } from '@resvg/resvg-js';

import type {
  MeasurementProviderIdentity,
  MeasurementRequest,
  MeasurementSnapshot,
  MeasuredText,
  Outcome,
} from 'semantic-node-compiler/spi';
import { measurementContextKey } from 'semantic-node-compiler/spi';

const RESVG_VERSION = (() => {
  try {
    const path = fileURLToPath(new URL('../node_modules/@resvg/resvg-js/package.json', import.meta.url));
    return JSON.parse(readFileSync(path, 'utf8')).version as string;
  } catch {
    return 'unknown';
  }
})();

const FONT_EXTENSIONS = /\.(?:ttf|otf|ttc|TTF|OTF|TTC)$/u;

function fontDirectories(): string[] {
  if (process.platform === 'win32') {
    return [join(process.env.WINDIR ?? 'C:\\Windows', 'Fonts')];
  }
  if (process.platform === 'darwin') {
    return ['/System/Library/Fonts', '/Library/Fonts', join(homedir(), 'Library/Fonts')];
  }
  return ['/usr/share/fonts', '/usr/local/share/fonts', join(homedir(), '.fonts'), join(homedir(), '.local/share/fonts')];
}

function walkFontFiles(directory: string, depth: number, output: string[]): void {
  if (depth > 4) return;
  let entries;
  try {
    entries = readdirSync(directory, { withFileTypes: true });
  } catch {
    return;
  }
  for (const entry of entries) {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) {
      walkFontFiles(path, depth + 1, output);
    } else if (FONT_EXTENSIONS.test(entry.name)) {
      try {
        output.push(`${relative(directory, path)}:${statSync(path).size}`);
      } catch {
        // A race with a font update is not fatal: skip that file.
      }
    }
  }
}

/**
 * Metadata fingerprint: file names + sizes, not file contents. Hashing every
 * font file would delay startup for seconds; production providers may hash
 * contents if they need a stronger guarantee.
 */
function computeFontFingerprint(): string {
  const files: string[] = [];
  for (const directory of fontDirectories()) walkFontFiles(directory, 0, files);
  files.sort();
  return createHash('sha256')
    .update(`${process.platform}/${process.arch}|resvg@${RESVG_VERSION}|${files.join('\n')}`, 'utf8')
    .digest('hex');
}

let cachedIdentity: MeasurementProviderIdentity | undefined;

function baseIdentity(): MeasurementProviderIdentity {
  if (cachedIdentity === undefined) {
    cachedIdentity = Object.freeze({
      id: 'resvg-measurement',
      version: '1',
      fontFingerprint: computeFontFingerprint(),
    });
  }
  return cachedIdentity;
}

interface ResolvedFontSet {
  /** Absolute, de-duplicated, lexicographically sorted file paths. */
  readonly files: readonly string[];
  /** SHA-256 over the canonical (path, byte size, content SHA-256) manifest. */
  readonly fingerprint: string;
}

/**
 * Content hashes are expensive, so they are memoized by a cheap stat signature
 * (path + size + mtime/ctime + inode). The provider factory resolves this once
 * per construction; exported standalone helpers reuse the memoized result for
 * identical file metadata.
 */
const fontSetCache = new Map<string, ResolvedFontSet>();

function errorCode(cause: unknown): string {
  if (cause !== null && typeof cause === 'object' && 'code' in cause) {
    return String((cause as { code: unknown }).code);
  }
  return cause instanceof Error ? cause.message : String(cause);
}

function resolveFontSet(fontFiles: readonly string[]): ResolvedFontSet {
  if (fontFiles.length === 0) {
    throw new Error('measurement-resvg: fontFiles must contain at least one path when provided.');
  }

  const paths = [...new Set(fontFiles.map((input) => {
    if (typeof input !== 'string' || input.length === 0) {
      throw new Error('measurement-resvg: fontFiles entries must be non-empty strings.');
    }
    if (!isAbsolute(input)) {
      throw new Error(
        `measurement-resvg: font file paths must be absolute, got "${input}". `
        + 'Resolve the path before passing fontFiles.',
      );
    }
    return resolve(input);
  }))].sort();

  const stats = paths.map((path) => {
    let info;
    try {
      info = statSync(path);
    } catch (cause) {
      throw new Error(
        `measurement-resvg: font file not found or inaccessible: ${path} (${errorCode(cause)}).`,
      );
    }
    if (!info.isFile()) {
      throw new Error(`measurement-resvg: font file is not a regular file: ${path}.`);
    }
    try {
      accessSync(path, constants.R_OK);
    } catch (cause) {
      throw new Error(
        `measurement-resvg: font file is not readable: ${path} (${errorCode(cause)}).`,
      );
    }
    return { path, byteSize: info.size, mtimeMs: info.mtimeMs, ctimeMs: info.ctimeMs, ino: info.ino };
  });

  const signature = stats
    .map((entry) => `${entry.path}\u0000${entry.byteSize}\u0000${entry.mtimeMs}\u0000${entry.ctimeMs}\u0000${entry.ino}`)
    .join('\u0001');
  const cached = fontSetCache.get(signature);
  if (cached !== undefined) return cached;

  const hashed = stats.map(({ path, byteSize }) => {
    let bytes: Buffer;
    try {
      bytes = readFileSync(path);
    } catch (cause) {
      throw new Error(
        `measurement-resvg: cannot read font file: ${path} (${errorCode(cause)}).`,
      );
    }
    return {
      path,
      byteSize,
      sha256: createHash('sha256').update(bytes).digest('hex'),
    };
  });
  const manifest = hashed
    .map((entry) => `${entry.path}\u0000${entry.byteSize}\u0000${entry.sha256}`)
    .join('\n');
  const fingerprint = createHash('sha256')
    .update(`resvg@${RESVG_VERSION}|font-set-v1\n${manifest}`, 'utf8')
    .digest('hex');
  const resolved: ResolvedFontSet = Object.freeze({
    files: Object.freeze(hashed.map((entry) => entry.path)),
    fingerprint,
  });
  fontSetCache.set(signature, resolved);
  return resolved;
}

interface MeasurementFontContext {
  /** Empty when system fonts are in use. */
  readonly files: readonly string[];
  /** Width-cache namespace: font-set identity, never just the family string. */
  readonly cacheKey: string;
  /** What the provider advertises as provenance. */
  readonly fontFingerprint: string;
  readonly loadSystemFonts: boolean;
}

let systemFontContext: MeasurementFontContext | undefined;

function fontContext(fontFiles?: readonly string[]): MeasurementFontContext {
  if (fontFiles === undefined || fontFiles.length === 0) {
    if (systemFontContext === undefined) {
      const identity = baseIdentity();
      systemFontContext = Object.freeze({
        files: Object.freeze([]),
        cacheKey: `system:${identity.fontFingerprint}`,
        fontFingerprint: identity.fontFingerprint,
        loadSystemFonts: true,
      });
    }
    return systemFontContext;
  }
  const set = resolveFontSet(fontFiles);
  return {
    files: set.files,
    cacheKey: `files:${set.fingerprint}`,
    fontFingerprint: set.fingerprint,
    loadSystemFonts: false,
  };
}

function resvgFontOption(
  context: MeasurementFontContext,
): { loadSystemFonts: boolean; fontFiles?: string[] } {
  if (context.loadSystemFonts) return { loadSystemFonts: true };
  return { loadSystemFonts: false, fontFiles: [...context.files] };
}

function identityFor(context: MeasurementFontContext): MeasurementProviderIdentity {
  if (context.loadSystemFonts) return baseIdentity();
  return Object.freeze({
    id: 'resvg-measurement',
    version: '1',
    fontFingerprint: context.fontFingerprint,
  });
}

function escapeXml(value: string): string {
  return value
    .replace(/&/gu, '&amp;')
    .replace(/</gu, '&lt;')
    .replace(/>/gu, '&gt;')
    .replace(/"/gu, '&quot;')
    .replace(/'/gu, '&apos;');
}

export interface TextStyleForMeasurement {
  fontSize: number;
  fontFamily: string;
  lineHeight: number;
}

/**
 * Bounded LRU cache of measured ink widths. The key includes the font-set and
 * style namespace, so entries never leak across font sets or sizes. Long
 * strings are measured without caching to bound memory below the key length.
 */
const WIDTH_CACHE_MAX_ENTRIES = 2048;
const WIDTH_CACHE_MAX_TEXT_LENGTH = 512;
const widthCache = new Map<string, number>();

function cacheGetWidth(key: string): number | undefined {
  const cached = widthCache.get(key);
  if (cached === undefined) return undefined;
  // Refresh recency: Map preserves insertion order, so re-insert at the end.
  widthCache.delete(key);
  widthCache.set(key, cached);
  return cached;
}

function cacheSetWidth(key: string, value: number, textLength: number): void {
  if (textLength > WIDTH_CACHE_MAX_TEXT_LENGTH) return;
  if (widthCache.has(key)) {
    widthCache.delete(key);
  } else if (widthCache.size >= WIDTH_CACHE_MAX_ENTRIES) {
    const oldest = widthCache.keys().next().value;
    if (oldest !== undefined) widthCache.delete(oldest);
  }
  widthCache.set(key, value);
}

function styleKey(style: TextStyleForMeasurement): string {
  return `${style.fontFamily}\u0000${style.fontSize}`;
}

function measureCanvas(
  texts: readonly string[],
  style: TextStyleForMeasurement,
  context: MeasurementFontContext,
): Map<string, number> {
  const result = new Map<string, number>();
  if (texts.length === 0) return result;

  const fontSize = style.fontSize;
  const rowHeight = Math.max(4, fontSize * 2.5);
  const padX = fontSize * 2;
  const maxChars = Math.max(...texts.map((text) => text.length));
  const canvasWidth = Math.max(64, Math.ceil(maxChars * fontSize * 2 + padX * 2));
  const canvasHeight = Math.max(1, Math.ceil(texts.length * rowHeight));
  const rows = texts.map((text, index) =>
    `<text x="${padX.toFixed(3)}" y="${((index + 0.9) * rowHeight).toFixed(3)}" font-family="${escapeXml(style.fontFamily)}" font-size="${fontSize}" fill="#000000">${escapeXml(text)}</text>`,
  ).join('');
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${canvasWidth}" height="${canvasHeight}" viewBox="0 0 ${canvasWidth} ${canvasHeight}">${rows}</svg>`;
  const image = new Resvg(svg, {
    fitTo: { mode: 'original' },
    font: resvgFontOption(context),
    logLevel: 'error',
  }).render();

  // `image.pixels` is a getter; cache it once or every access copies the
  // whole RGBA buffer.
  const pixels = image.pixels;
  for (let index = 0; index < texts.length; index += 1) {
    const top = Math.floor(index * rowHeight);
    const bottom = Math.min(image.height, Math.ceil((index + 1) * rowHeight));
    let minX = Number.POSITIVE_INFINITY;
    let maxX = Number.NEGATIVE_INFINITY;
    for (let y = top; y < bottom; y += 1) {
      const row = y * image.width * 4;
      for (let x = 0; x < image.width; x += 1) {
        if ((pixels[row + x * 4 + 3] as number) > 0) {
          if (x < minX) minX = x;
          if (x > maxX) maxX = x;
        }
      }
    }
    result.set(texts[index] as string, maxX >= minX ? maxX - minX + 1 : 0);
  }
  return result;
}

/**
 * Measured ink widths for arbitrary strings, cached and batched.
 *
 * `fontFiles` switches to a closed font set: system fonts are not consulted,
 * matching `renderToDirectory`/`rasterizeSvg` semantics in the renderer.
 */
export function measureStrings(
  texts: readonly string[],
  style: TextStyleForMeasurement,
  fontFiles?: readonly string[],
): Map<string, number> {
  return measureStringsWithContext(texts, style, fontContext(fontFiles));
}

/**
 * Maximum rasterized pixels (width * height) per Resvg render. Batches are
 * built dynamically from this budget instead of a fixed row count, because a
 * single long line can width the canvas far more than a short one.
 */
const MAX_RASTER_PIXELS = 4_000_000;

function measureStringsWithContext(
  texts: readonly string[],
  style: TextStyleForMeasurement,
  context: MeasurementFontContext,
): Map<string, number> {
  const keyPrefix = `${context.cacheKey}\u0000${styleKey(style)}\u0000`;
  const output = new Map<string, number>();
  const missing: string[] = [];
  const pending = new Set<string>();
  for (const text of texts) {
    if (text.length === 0) {
      output.set(text, 0);
      continue;
    }
    const cached = cacheGetWidth(`${keyPrefix}${text}`);
    if (cached !== undefined) {
      output.set(text, cached);
    } else if (!pending.has(text)) {
      pending.add(text);
      missing.push(text);
    }
  }

  // Dynamic pixel-budget batching: estimate each batch's canvas from its
  // longest text and row count, flush before exceeding MAX_RASTER_PIXELS.
  const fontSize = style.fontSize;
  const rowHeight = Math.max(4, fontSize * 2.5);
  const padX = fontSize * 2;
  let start = 0;
  while (start < missing.length) {
    let end = start;
    let maxChars = 0;
    while (end < missing.length) {
      const candidate = missing[end] as string;
      const nextMaxChars = Math.max(maxChars, candidate.length);
      const estimatedWidth = Math.max(64, Math.ceil(nextMaxChars * fontSize * 2 + padX * 2));
      const estimatedHeight = Math.max(1, Math.ceil((end - start + 1) * rowHeight));
      if (end > start && estimatedWidth * estimatedHeight > MAX_RASTER_PIXELS) break;
      maxChars = nextMaxChars;
      end += 1;
    }
    const chunk = missing.slice(start, end);
    const measured = measureCanvas(chunk, style, context);
    for (const [text, width] of measured) {
      cacheSetWidth(`${keyPrefix}${text}`, width, text.length);
      output.set(text, width);
    }
    start = end;
  }
  return output;
}

function isBreakableChar(char: string): boolean {
  const code = char.codePointAt(0) ?? 0;
  return (code >= 0x2E80 && code <= 0x9FFF)
    || (code >= 0xAC00 && code <= 0xD7AF)
    || (code >= 0xF900 && code <= 0xFAFF)
    // Full-width forms (，！？：； （）) and General Punctuation (— … “ ”):
    // marks that must be able to move to a line of their own for kinsoku.
    // Before they were glued to the preceding word, so a line could START
    // with "，" with nothing the breaker could do about it.
    || (code >= 0xFF00 && code <= 0xFFEF)
    || (code >= 0x2010 && code <= 0x2029)
    || (code >= 0x1F000 && code <= 0x1FAFF)
    || (code >= 0x3000 && code <= 0x303F);
}

/**
 * 禁则 (kinsoku): a closing mark never STARTS a line and an opening mark
 * never ENDS one — the greedy cut moves one unit earlier so the mark travels
 * with the character before it. (Delivery audit R-09 visual review: a
 * hero-title subtitle drew "…不裁字 / 、不溢出安全区。" — a line opening with
 * "、". The native Go templates apply the same rule in titleLines.)
 */
const NO_LINE_START = new Set([... '，。、！？；：）】」”’,.!?:;)]}']);
const NO_LINE_END = new Set([... '（【「『“‘([{']);

/** Splits into break units: words, spaces, and single wide characters. */
export function breakUnits(text: string): string[] {
  const units: string[] = [];
  let word = '';
  for (const char of text) {
    if (/\s/u.test(char)) {
      if (word.length > 0) {
        units.push(word);
        word = '';
      }
      units.push(' ');
    } else if (isBreakableChar(char)) {
      if (word.length > 0) {
        units.push(word);
        word = '';
      }
      units.push(char);
    } else {
      word += char;
    }
  }
  if (word.length > 0) units.push(word);
  return units;
}

/**
 * Measures the advance width of each break unit once, batched, without any
 * cumulative prefix materialization. For a non-space unit, `width(u+u) -
 * width(u)` isolates its advance (glyph ink alone undercounts CJK glyphs whose
 * ink is narrower than their em advance); spaces have no ink, so their advance
 * comes from `"x x" - "xx"`. Duplicate units share one rasterization.
 */
function unitAdvanceWidths(
  units: readonly string[],
  style: TextStyleForMeasurement,
  context: MeasurementFontContext,
): number[] {
  if (units.length === 0) return [];
  const unique = [...new Set(units)];
  const probes = ['xx', 'x x'];
  for (const unit of unique) {
    if (unit === ' ' || unit.length > 256) continue;
    probes.push(unit, `${unit}${unit}`);
  }
  const measured = measureStringsWithContext(probes, style, context);
  const spaceAdvance = Math.max(0, (measured.get('x x') ?? 0) - (measured.get('xx') ?? 0));
  const byUnit = new Map<string, number>();
  for (const unit of unique) {
    if (unit === ' ') {
      byUnit.set(unit, spaceAdvance);
      continue;
    }
    const single = measured.get(unit) ?? 0;
    const doubled = measured.get(`${unit}${unit}`);
    byUnit.set(unit, doubled === undefined ? single : Math.max(single, doubled - single));
  }
  return units.map((unit) => byUnit.get(unit) ?? 0);
}

function splitLongUnit(
  unit: string,
  style: TextStyleForMeasurement,
  maxWidth: number,
  context: MeasurementFontContext,
): string[] {
  const chars = [...unit];
  if (chars.length <= 1) return [unit];
  const widths = unitAdvanceWidths(chars, style, context);
  const prefix = new Array<number>(chars.length + 1);
  prefix[0] = 0;
  for (let index = 0; index < chars.length; index += 1) {
    prefix[index + 1] = (prefix[index] ?? 0) + (widths[index] ?? 0);
  }
  const parts: string[] = [];
  let start = 0;
  while (start < chars.length) {
    let end = start;
    while (end < chars.length && (prefix[end + 1]! - prefix[start]!) <= maxWidth) end += 1;
    if (end === start) end = start + 1;
    parts.push(chars.slice(start, end).join(''));
    start = end;
  }
  return parts;
}

/**
 * Greedy line breaker over per-unit advance widths.
 *
 * Each unique break unit (word, space, or wide character) is measured once,
 * then the line fit is a prefix-sum lookup: `fit(start, end)` is the sum of
 * unit advances in `[start, end)`. The returned line widths are re-measured
 * exactly once by the caller.
 *
 * `fontFiles` switches to a closed font set; pass the same files to the
 * renderer or line breaks and glyphs will disagree.
 */
export function wrapText(
  text: string,
  style: TextStyleForMeasurement,
  maxWidth: number,
  fontFiles?: readonly string[],
): string[] {
  return wrapTextWithContext(text, style, maxWidth, fontContext(fontFiles));
}

function wrapTextWithContext(
  text: string,
  style: TextStyleForMeasurement,
  maxWidth: number,
  context: MeasurementFontContext,
): string[] {
  const trimmed = text.replace(/\s+$/u, '');
  if (trimmed.length === 0) return [];

  const units = breakUnits(trimmed);
  const N = units.length;
  const unitWidths = unitAdvanceWidths(units, style, context);
  const prefix = new Array<number>(N + 1);
  prefix[0] = 0;
  for (let index = 0; index < N; index += 1) {
    prefix[index + 1] = (prefix[index] ?? 0) + (unitWidths[index] ?? 0);
  }
  const budget = Math.max(1, maxWidth - 2);
  const lines: string[] = [];

  let start = 0;
  while (start < N) {
    while (start < N && units[start] === ' ') start += 1;
    if (start >= N) break;

    let end = start;
    while (end < N && (prefix[end + 1]! - prefix[start]!) <= budget) end += 1;

    if (end === start) {
      // A single unit is wider than the line. Split it by character; if even a
      // character does not fit, it stays as an unavoidable overflow.
      const parts = splitLongUnit(units[start] as string, style, budget, context);
      for (const part of parts) {
        if (part.length > 0) lines.push(part);
      }
      start += 1;
      continue;
    }

    // Do not end a line on spaces; the next line skips leading spaces.
    let cut = end;
    while (cut > start + 1 && units[cut - 1] === ' ') cut -= 1;
    const greedy = cut;
    // 禁则 (kinsoku): the next line must not open with a closing mark and
    // this one must not end with an opening mark — the cut moves one unit
    // earlier so the mark travels with its neighbour.
    while (cut > start + 1 && cut < N && NO_LINE_START.has(units[cut] as string)) cut -= 1;
    while (cut > start + 1 && NO_LINE_END.has(units[cut - 1] as string)) cut -= 1;
    if (cut === start + 1 && NO_LINE_END.has(units[cut - 1] as string)) {
      // An opening mark followed by a run of closing ones in a line too
      // narrow for the pair: the two rules cannot both hold. Keep the plain
      // greedy cut — a closing mark may open the next line here (a browser
      // would overflow the line instead); never leave an opener dangling.
      cut = greedy;
    }
    const line = units.slice(start, cut).join('').replace(/\s+$/u, '');
    if (line.length > 0) lines.push(line);
    start = cut;
  }
  return avoidOrphanLastLine(lines, style, maxWidth, context);
}

/** A CJK ideograph (Han / Hangul syllable / compatibility ideograph): a character, never a mark. */
function isIdeograph(char: string): boolean {
  const code = char.codePointAt(0) ?? 0;
  return (code >= 0x2E80 && code <= 0x9FFF)
    || (code >= 0xAC00 && code <= 0xD7AF)
    || (code >= 0xF900 && code <= 0xFAFF);
}

/**
 * 孤字不成行 (no lone last line): CJK typesetting does not leave one character
 * — with nothing but its closing punctuation — alone on the last line. When
 * greedy wrapping ends that way, one more character travels down from the
 * previous line ("…的口 / 号" becomes "…的 / 口号").
 *
 * CJK ideographs only: a Latin last line is a word, and moving one character
 * would split one. Skipped when the previous line would be left with fewer
 * than two characters, when the character to move is a mark or a bracket
 * (it must be legal at both a line end and a line start), or when the pair
 * does not fit the line. (Type-scale review 2026-12-05: at the 1080p type
 * scale a hero title ended "…的口 / 号" and a card's example line "… 组 / 合".)
 */
function avoidOrphanLastLine(
  lines: string[],
  style: TextStyleForMeasurement,
  maxWidth: number,
  context: MeasurementFontContext,
): string[] {
  if (lines.length < 2) return lines;
  const last = lines[lines.length - 1] as string;
  const previous = lines[lines.length - 2] as string;
  const lastChars = [...last];
  // Closing marks ride with their character; the lone-character test is on what precedes them.
  while (lastChars.length > 1 && NO_LINE_START.has(lastChars[lastChars.length - 1] as string)) {
    lastChars.pop();
  }
  if (lastChars.length !== 1 || !isIdeograph(lastChars[0] as string)) return lines;
  const previousChars = [...previous];
  if (previousChars.length < 2) return lines;
  const moved = previousChars[previousChars.length - 1] as string;
  if (!isIdeograph(moved) || NO_LINE_START.has(moved) || NO_LINE_END.has(moved)) return lines;
  const rebalanced = moved + last;
  if ((measureStringsWithContext([rebalanced], style, context).get(rebalanced) ?? Number.POSITIVE_INFINITY) > maxWidth) {
    return lines;
  }
  return [
    ...lines.slice(0, -2),
    previousChars.slice(0, -1).join('').replace(/\s+$/u, ''),
    rebalanced,
  ];
}

export interface ResvgMeasurementProviderOptions {
  /**
   * Absolute TTF/OTF/TTC paths. Non-empty switches measurement to a closed
   * font set: system fonts are not loaded, so measurement is reproducible from
   * the exact bytes passed here.
   *
   * Missing, unreadable, relative or non-file paths throw at factory
   * construction instead of silently falling back to system fonts.
   */
  fontFiles?: string[];
  /** Override the identity for tests / alternate font sets. */
  identity?: Partial<MeasurementProviderIdentity>;
}

export interface ResvgMeasurementProvider {
  measure(request: MeasurementRequest): Promise<Outcome<MeasurementSnapshot>>;
  identity(): MeasurementProviderIdentity;
  readonly calls: number;
}

/**
 * Upper bound for the per-text slack search. `wrapSlack` is NOT a constant:
 * unit-advance arithmetic (side bearings/kerning) is slightly wider than exact
 * ink, so different glyph pairs need different minimal frame widths. The
 * provider finds the smallest `maxWidth` that yields one line and publishes
 * `slack = singleLineWidth - naturalWidth`.
 */
const MAX_WRAP_SLACK_SEARCH = 64;

export function createResvgMeasurementProvider(
  options: ResvgMeasurementProviderOptions = {},
): ResvgMeasurementProvider {
  // Resolve once at construction: validates every path, hashes the bytes and
  // fixes the cache namespace for the lifetime of this provider.
  const context = fontContext(options.fontFiles);
  const declaredIdentity: MeasurementProviderIdentity = Object.freeze({
    ...identityFor(context),
    ...options.identity,
  });
  let calls = 0;
  return {
    get calls() {
      return calls;
    },
    identity(): MeasurementProviderIdentity {
      return declaredIdentity;
    },
    async measure(request: MeasurementRequest): Promise<Outcome<MeasurementSnapshot>> {
      calls += 1;
      const texts: Record<string, MeasuredText> = {};
      for (const [index, item] of request.texts.entries()) {
        const style: TextStyleForMeasurement = {
          fontSize: item.fontSize,
          fontFamily: item.fontFamily,
          lineHeight: item.lineHeight,
        };
        const maxWidth = Number.isFinite(item.maxWidth) && item.maxWidth > 0
          ? item.maxWidth
          : Number.MAX_SAFE_INTEGER;
        const lines = wrapTextWithContext(item.text, style, maxWidth, context);
        const trimmed = item.text.replace(/\s+$/u, '');
        const codePoints = Array.from(trimmed);
        // Measure final lines, the unwrapped text and the widest code point in
        // ONE batched rasterization: three separate calls would each reload
        // the font set.
        const exact = measureStringsWithContext([...lines, trimmed, ...codePoints], style, context);
        const measuredLines = lines.map((line) => ({ text: line, width: exact.get(line) ?? 0 }));
        // Natural width is the ink extent of the unwrapped text: this is what
        // lets a definition template size a fixed frame to a single line
        // instead of guessing. The wrap slack is per text: advance widths can
        // exceed exact ink by a few pixels, and the amount depends on glyph
        // pairs/kerning (e.g. "中等" needs 5px, "分数" 4px).
        const naturalWidth = exact.get(trimmed) ?? 0;
        let singleLineWidth = Math.max(1, Math.ceil(naturalWidth));
        if (trimmed.length > 0) {
          const limit = singleLineWidth + MAX_WRAP_SLACK_SEARCH;
          while (singleLineWidth <= limit
            && wrapTextWithContext(trimmed, style, singleLineWidth, context).length > 1) {
            singleLineWidth += 1;
          }
        }
        const wrapSlack = Math.max(0, singleLineWidth - naturalWidth);
        // Widest single code point: the per-character upper bound a template
        // needs to truncate a long line to a prefix that cannot overflow.
        const widestCharWidth = codePoints.length === 0
          ? 0
          : Math.max(...codePoints.map((codePoint) => exact.get(codePoint) ?? 0));
        texts[item.elementId] = {
          text: item.text,
          width: measuredLines.length === 0 ? 0 : Math.max(...measuredLines.map((line) => line.width)),
          height: measuredLines.length * item.fontSize * item.lineHeight,
          lines: measuredLines,
          fontSize: item.fontSize,
          fontFamily: item.fontFamily,
          lineHeight: item.lineHeight,
          naturalWidth,
          wrapSlack,
          widestCharWidth,
        };
        // The measurement path is synchronous inside one text; yield between
        // texts so a large batch cannot starve timers / the event loop.
        if (index < request.texts.length - 1) {
          await new Promise<void>((resolve) => setImmediate(resolve));
        }
      }
      const contextHash = measurementContextKey(request);
      const hash = createHash('sha256')
        .update(`${contextHash}\n${declaredIdentity.fontFingerprint}\n${JSON.stringify(texts)}`, 'utf8')
        .digest('hex');
      return {
        ok: true,
        value: {
          hash,
          contextHash,
          viewport: { ...request.viewport },
          texts,
          provider: declaredIdentity,
        },
        diagnostics: [],
      };
    },
  };
}
