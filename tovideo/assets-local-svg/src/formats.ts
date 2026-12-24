import type { AssetIntrinsicSize } from 'semantic-node-compiler/spi';

/**
 * Byte-level format detection and intrinsic-size parsing for the local asset
 * provider.
 *
 * Detection deliberately ignores file extensions: a screenshot saved as
 * `.png` is a PNG because its signature says so, and a mislabeled file is
 * reported instead of being handed to a renderer with the wrong MIME type.
 * The parsers only read the header bytes needed for width/height; they do not
 * decode pixels and they never execute or interpret file content.
 */

export type LocalAssetKind = 'svg' | 'png' | 'jpeg' | 'webp';

export type LocalAssetMimeType =
  | 'image/svg+xml'
  | 'image/png'
  | 'image/jpeg'
  | 'image/webp';

export interface DetectedAssetFormat {
  kind: LocalAssetKind;
  mimeType: LocalAssetMimeType;
}

export type IntrinsicSizeResult =
  | { ok: true; intrinsicSize: AssetIntrinsicSize }
  | { ok: false; reason: string };

const MIME_BY_KIND: Readonly<Record<LocalAssetKind, LocalAssetMimeType>> = Object.freeze({
  svg: 'image/svg+xml',
  png: 'image/png',
  jpeg: 'image/jpeg',
  webp: 'image/webp',
});

const PNG_SIGNATURE = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);

/** How many leading bytes are inspected when sniffing an SVG/XML document. */
const SVG_SNIFF_LIMIT = 4096;

function hasPrefix(bytes: Buffer, prefix: Buffer): boolean {
  if (bytes.length < prefix.length) return false;
  for (let index = 0; index < prefix.length; index += 1) {
    if (bytes[index] !== prefix[index]) return false;
  }
  return true;
}

function isJpeg(bytes: Buffer): boolean {
  return bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff;
}

function isWebp(bytes: Buffer): boolean {
  return bytes.length >= 12
    && bytes.toString('ascii', 0, 4) === 'RIFF'
    && bytes.toString('ascii', 8, 12) === 'WEBP';
}

/**
 * Skips XML declarations, comments and a DOCTYPE (quote/bracket aware) and
 * returns the first real element opening tag, truncated to its first `>`.
 */
function firstElementTag(head: string): string | undefined {
  let index = 0;
  const skipUntil = (terminator: string): boolean => {
    const end = head.indexOf(terminator, index);
    if (end < 0) return false;
    index = end + terminator.length;
    return true;
  };
  for (;;) {
    while (index < head.length && /\s/u.test(head[index] as string)) index += 1;
    if (index >= head.length) return undefined;
    if (head.startsWith('<?', index)) {
      if (!skipUntil('?>')) return undefined;
      continue;
    }
    if (head.startsWith('<!--', index)) {
      if (!skipUntil('-->')) return undefined;
      continue;
    }
    if (/^<!doctype/iu.test(head.slice(index, index + 9))) {
      let bracketDepth = 0;
      let quote: string | undefined;
      index += 9;
      while (index < head.length) {
        const char = head[index] as string;
        if (quote !== undefined) {
          if (char === quote) quote = undefined;
        } else if (char === '"' || char === "'") {
          quote = char;
        } else if (char === '[') {
          bracketDepth += 1;
        } else if (char === ']') {
          bracketDepth = Math.max(0, bracketDepth - 1);
        } else if (char === '>' && bracketDepth === 0) {
          index += 1;
          break;
        }
        index += 1;
      }
      continue;
    }
    if (head[index] !== '<') return undefined;
    let quote: string | undefined;
    const start = index;
    index += 1;
    while (index < head.length) {
      const char = head[index] as string;
      if (quote !== undefined) {
        if (char === quote) quote = undefined;
      } else if (char === '"' || char === "'") {
        quote = char;
      } else if (char === '>') {
        return head.slice(start, index + 1);
      }
      index += 1;
    }
    return undefined;
  }
}

/**
 * True when the first real element in the document is `<svg>`. A sniff only:
 * declarations, comments and DOCTYPE are skipped, and the root tag must be a
 * complete `<svg` element name, not a prefix like `<svgfoo>`.
 */
export function isSvgDocument(bytes: Buffer): boolean {
  const head = bytes
    .subarray(0, Math.min(bytes.length, SVG_SNIFF_LIMIT))
    .toString('utf8')
    .replace(/^\uFEFF/u, '');
  const tag = firstElementTag(head);
  if (tag === undefined) return false;
  return /^<\s*(?:[A-Za-z_][\w.-]*:)?svg(?=[\s/>])/u.test(tag);
}

/** Detects a supported format from magic bytes; extension plays no part. */
export function detectAssetFormat(bytes: Buffer): DetectedAssetFormat | undefined {
  if (hasPrefix(bytes, PNG_SIGNATURE)) return { kind: 'png', mimeType: MIME_BY_KIND.png };
  if (isJpeg(bytes)) return { kind: 'jpeg', mimeType: MIME_BY_KIND.jpeg };
  if (isWebp(bytes)) return { kind: 'webp', mimeType: MIME_BY_KIND.webp };
  if (isSvgDocument(bytes)) return { kind: 'svg', mimeType: MIME_BY_KIND.svg };
  return undefined;
}

function parseDimension(value: string | undefined): number | undefined {
  if (value === undefined) return undefined;
  const trimmed = value.trim();
  // Only unitless coordinates or explicit px; percentages and physical units
  // cannot be resolved to intrinsic pixels without layout context.
  const match = /^([+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?)\s*(?:px)?$/iu.exec(trimmed);
  if (match === null) return undefined;
  const parsed = Number.parseFloat(match[1] as string);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined;
}

/** Reads width/height or viewBox; falls back to 24x24 for icon-sized SVGs. */
export function svgIntrinsicSize(source: string): AssetIntrinsicSize {
  const tagMatch = /<svg\b/iu.exec(source);
  let opening = '';
  if (tagMatch !== null) {
    let index = tagMatch.index;
    let quote: string | undefined;
    while (index < source.length) {
      const char = source[index] as string;
      if (quote !== undefined) {
        if (char === quote) quote = undefined;
      } else if (char === '"' || char === "'") {
        quote = char;
      } else if (char === '>') {
        opening = source.slice(tagMatch.index, index + 1);
        break;
      }
      index += 1;
    }
  }
  const attributes = new Map<string, string>();
  const attributePattern = /([A-Za-z_:][\w:.-]*)\s*=\s*(?:"([^"]*)"|'([^']*)')/gu;
  for (const match of opening.matchAll(attributePattern)) {
    const name = match[1] as string;
    if (!attributes.has(name)) attributes.set(name, match[2] ?? match[3] ?? '');
  }
  const width = parseDimension(attributes.get('width'));
  const height = parseDimension(attributes.get('height'));
  const viewBox = attributes.get('viewBox');
  let boxWidth: number | undefined;
  let boxHeight: number | undefined;
  if (viewBox !== undefined) {
    const parts = viewBox.trim().split(/[\s,]+/u).map(Number);
    const candidateWidth = parts[2];
    const candidateHeight = parts[3];
    if (candidateWidth !== undefined && candidateHeight !== undefined
      && Number.isFinite(candidateWidth) && Number.isFinite(candidateHeight)
      && candidateWidth > 0 && candidateHeight > 0) {
      boxWidth = candidateWidth;
      boxHeight = candidateHeight;
    }
  }
  if (width !== undefined && height !== undefined) return { width, height };
  if (boxWidth !== undefined && boxHeight !== undefined) {
    if (width !== undefined) return { width, height: (width * boxHeight) / boxWidth };
    if (height !== undefined) return { width: (height * boxWidth) / boxHeight, height };
    return { width: boxWidth, height: boxHeight };
  }
  return { width: 24, height: 24 };
}

function validSize(width: number, height: number): IntrinsicSizeResult | undefined {
  if (width > 0 && height > 0) return { ok: true, intrinsicSize: { width, height } };
  return undefined;
}

/**
 * PNG: signature + IHDR. Width/height are big-endian uint32 at byte offsets
 * 16 and 20. The IHDR length is fixed at 13 by the specification.
 */
export function pngIntrinsicSize(bytes: Buffer): IntrinsicSizeResult {
  if (!hasPrefix(bytes, PNG_SIGNATURE)) {
    return { ok: false, reason: 'missing PNG signature' };
  }
  if (bytes.length < 24) {
    return { ok: false, reason: 'truncated before the IHDR chunk' };
  }
  if (bytes.toString('ascii', 12, 16) !== 'IHDR') {
    return { ok: false, reason: 'first chunk is not IHDR' };
  }
  if (bytes.readUInt32BE(8) !== 13) {
    return { ok: false, reason: 'IHDR chunk has an invalid length' };
  }
  const width = bytes.readUInt32BE(16);
  const height = bytes.readUInt32BE(20);
  const size = validSize(width, height);
  if (size === undefined) return { ok: false, reason: 'IHDR reports a zero dimension' };
  return size;
}

function isStartOfFrame(marker: number): boolean {
  return (marker >= 0xc0 && marker <= 0xc3)
    || (marker >= 0xc5 && marker <= 0xc7)
    || (marker >= 0xc9 && marker <= 0xcb)
    || (marker >= 0xcd && marker <= 0xcf);
}

/**
 * JPEG: walks the marker segments between SOI and SOS looking for a start of
 * frame (baseline SOF0, progressive SOF2, and the other SOF variants). Frame
 * dimensions are big-endian uint16 at `segment + 3` (height) and
 * `segment + 5` (width), after the 2-byte segment length and 1-byte precision.
 */
export function jpegIntrinsicSize(bytes: Buffer): IntrinsicSizeResult {
  if (bytes.length < 4 || bytes[0] !== 0xff || bytes[1] !== 0xd8) {
    return { ok: false, reason: 'missing JPEG SOI marker' };
  }
  let offset = 2;
  while (offset < bytes.length) {
    if (bytes[offset] !== 0xff) {
      return { ok: false, reason: `expected a marker at offset ${offset}` };
    }
    let markerOffset = offset + 1;
    while (markerOffset < bytes.length && bytes[markerOffset] === 0xff) markerOffset += 1;
    if (markerOffset >= bytes.length) {
      return { ok: false, reason: 'truncated before a marker code' };
    }
    const marker = bytes[markerOffset] as number;
    offset = markerOffset + 1;

    if (marker === 0x01 || marker === 0xd8 || (marker >= 0xd0 && marker <= 0xd7)) continue;
    if (marker === 0xd9) return { ok: false, reason: 'no SOF marker before EOI' };
    if (marker === 0xda) return { ok: false, reason: 'no SOF marker before scan data' };

    if (offset + 2 > bytes.length) {
      return { ok: false, reason: 'truncated before a segment length' };
    }
    const segmentLength = bytes.readUInt16BE(offset);
    if (segmentLength < 2) {
      return { ok: false, reason: 'segment has an invalid length' };
    }

    if (isStartOfFrame(marker)) {
      if (offset + 7 > bytes.length) {
        return { ok: false, reason: 'truncated inside the SOF segment' };
      }
      const height = bytes.readUInt16BE(offset + 3);
      const width = bytes.readUInt16BE(offset + 5);
      const size = validSize(width, height);
      if (size === undefined) return { ok: false, reason: 'SOF segment reports a zero dimension' };
      return size;
    }

    const next = offset + segmentLength;
    if (next <= offset || next > bytes.length) {
      return { ok: false, reason: 'segment extends past the end of the file' };
    }
    offset = next;
  }
  return { ok: false, reason: 'truncated before a SOF segment' };
}

/**
 * WebP: RIFF/WEBP container. Dimensions come from the first bitstream chunk:
 * - VP8X extended format: 24-bit canvas width/height minus one at payload +4/+7.
 * - VP8L lossless: 14-bit width/height minus one packed after the 0x2F signature.
 * - VP8 lossy: 14-bit width/height after the 0x9D 0x01 0x2A start code.
 * Other first-chunk variants are rejected explicitly rather than guessed.
 */
export function webpIntrinsicSize(bytes: Buffer): IntrinsicSizeResult {
  if (!isWebp(bytes)) {
    return { ok: false, reason: 'missing RIFF/WEBP container header' };
  }
  if (bytes.length < 20) {
    return { ok: false, reason: 'truncated before the first chunk header' };
  }
  const chunkType = bytes.toString('ascii', 12, 16);
  const chunkSize = bytes.readUInt32LE(16);
  const payload = 20;
  if (chunkSize > bytes.length - payload) {
    return { ok: false, reason: `truncated "${chunkType}" chunk` };
  }

  switch (chunkType) {
    case 'VP8X': {
      if (chunkSize < 10) return { ok: false, reason: 'VP8X chunk is too short' };
      const width = bytes.readUIntLE(payload + 4, 3) + 1;
      const height = bytes.readUIntLE(payload + 7, 3) + 1;
      const size = validSize(width, height);
      if (size === undefined) return { ok: false, reason: 'VP8X canvas has a zero dimension' };
      return size;
    }
    case 'VP8L': {
      if (chunkSize < 5) return { ok: false, reason: 'VP8L chunk is too short' };
      if (bytes[payload] !== 0x2f) return { ok: false, reason: 'VP8L signature byte is missing' };
      const b0 = bytes[payload + 1] as number;
      const b1 = bytes[payload + 2] as number;
      const b2 = bytes[payload + 3] as number;
      const b3 = bytes[payload + 4] as number;
      const width = 1 + (((b1 & 0x3f) << 8) | b0);
      const height = 1 + (((b3 & 0x0f) << 10) | (b2 << 2) | ((b1 & 0xc0) >> 6));
      const size = validSize(width, height);
      if (size === undefined) return { ok: false, reason: 'VP8L header has a zero dimension' };
      return size;
    }
    case 'VP8 ': {
      if (chunkSize < 10) return { ok: false, reason: 'VP8 chunk is too short' };
      const startCode = bytes.toString('hex', payload + 3, payload + 6);
      if (startCode !== '9d012a') return { ok: false, reason: 'VP8 start code is missing' };
      const width = bytes.readUInt16LE(payload + 6) & 0x3fff;
      const height = bytes.readUInt16LE(payload + 8) & 0x3fff;
      const size = validSize(width, height);
      if (size === undefined) return { ok: false, reason: 'VP8 frame header has a zero dimension' };
      return size;
    }
    default:
      return {
        ok: false,
        reason: `unsupported WebP variant "${chunkType}"; expected VP8X, VP8L, or VP8 as the first chunk`,
      };
  }
}

/** Parses the intrinsic size of an already-detected raster format. */
export function rasterIntrinsicSize(
  kind: Exclude<LocalAssetKind, 'svg'>,
  bytes: Buffer,
): IntrinsicSizeResult {
  switch (kind) {
    case 'png':
      return pngIntrinsicSize(bytes);
    case 'jpeg':
      return jpegIntrinsicSize(bytes);
    case 'webp':
      return webpIntrinsicSize(bytes);
  }
}
