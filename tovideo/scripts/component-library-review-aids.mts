/**
 * Review aids for the component library (delivery audit R-09).
 *
 * The acceptance matrix leaves an EVIDENCE SET per variant under
 * reports/component-library/<ref>/ (gitignored). A reviewer judges an entry
 * from two images per entry, both built here from that evidence:
 *
 *   _montage.png   every variant's mid keyframe, one tile per variant
 *   _strips.png    every variant's five-frame motion strip, one cell per
 *                  variant (portrait cells first, two per row) — the first
 *                  and last states of an animation are what a still misses
 *                  (the numbered-steps entry showed four orphan accent marks
 *                  on frame 0 in its strip while every keyframe looked fine)
 *
 * Usage:
 *   npx tsx scripts/component-library-review-aids.mts [--only <ref-substring>]...
 *
 * Reads the tracked artifact JSONs (artifacts/<ref>/<variant>.json) for the
 * evidence paths and hashes; an image that no longer hashes to what the
 * artifact recorded is refused, so an aid can never show pixels the verdict
 * is not bound to. The matrix script calls the same builders after a run.
 */
import { createHash } from 'node:crypto';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { readdir } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..'); // tovideo/
const LIB = join(ROOT, 'component-library');

/** One variant's evidence as the artifact JSON records it. */
export interface AidVariant {
  /** "<example> <viewportRef> <styleRef>" */
  label: string;
  evidence: Array<{ name: string; path: string; sha256: string; width: number; height: number }>;
}

const CELL_WIDTH = 960;
const PER_ROW = 2;
const LABEL_HEIGHT = 26;
const GAP = 10;

function sha256(buf: Buffer): string {
  return createHash('sha256').update(buf).digest('hex');
}

/** Reads one evidence image and refuses it unless it hashes to the artifact's record. */
function verifiedImage(ev: AidVariant['evidence'][number], ref: string): Buffer {
  const file = join(ROOT, ev.path);
  if (!existsSync(file)) {
    throw new Error(`${ref}: evidence ${ev.name} of "${ev.label}" is missing at ${ev.path} (run the acceptance matrix first)`);
  }
  const png = readFileSync(file);
  const got = sha256(png);
  if (got !== ev.sha256) {
    throw new Error(`${ref}: evidence ${ev.name} of "${ev.label}" hashes to ${got.slice(0, 12)}… but the artifact recorded ${ev.sha256.slice(0, 12)}… — the pixels are not the ones the verdict would bind to`);
  }
  return png;
}

function esc(s: string): string {
  return s.replace(/&/gu, '&amp;').replace(/</gu, '&lt;');
}

/**
 * Builds the per-entry strips sheet. `isPortrait` sorts cells: the tall
 * portrait strips come first so rows stay even.
 */
export async function buildStrips(ref: string, variants: AidVariant[], rasterize: (svg: string) => { png: Buffer } | Promise<{ png: Buffer }>): Promise<string | null> {
  const cells: Array<{ label: string; png: Buffer; w: number; h: number }> = [];
  for (const v of variants) {
    const strip = v.evidence.find((e) => e.name === 'motion-strip');
    if (!strip) continue;
    cells.push({ label: v.label, png: verifiedImage(strip, ref), w: strip.width, h: strip.height });
  }
  if (cells.length === 0) return null;
  cells.sort((a, b) => Number(b.h / b.w > a.h / a.w));
  const scaled = cells.map((c) => ({ ...c, sh: Math.round((CELL_WIDTH * c.h) / c.w) }));
  const rows: typeof scaled[] = [];
  for (let i = 0; i < scaled.length; i += PER_ROW) rows.push(scaled.slice(i, i + PER_ROW));
  const width = Math.min(PER_ROW, scaled.length) * CELL_WIDTH + (Math.min(PER_ROW, scaled.length) - 1) * GAP;
  const height = rows.reduce((sum, row) => sum + Math.max(...row.map((c) => c.sh)) + LABEL_HEIGHT + GAP, 0);
  const parts: string[] = [`<rect x="0" y="0" width="${width}" height="${height}" fill="#111111"/>`];
  let y = 0;
  for (const row of rows) {
    let x = 0;
    const rowH = Math.max(...row.map((c) => c.sh));
    for (const c of row) {
      parts.push(`<image x="${x}" y="${y}" width="${CELL_WIDTH}" height="${c.sh}" href="data:image/png;base64,${c.png.toString('base64')}"/>`);
      parts.push(`<text x="${x + 4}" y="${y + rowH + 19}" font-family="sans-serif" font-size="18" fill="#e5e7eb">${esc(c.label)} — motion strip (5 frames: first → last)</text>`);
      x += CELL_WIDTH + GAP;
    }
    y += rowH + LABEL_HEIGHT + GAP;
  }
  const png = (await rasterize(
    `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">${parts.join('')}</svg>`,
  )).png;
  const out = join(ROOT, 'reports', 'component-library', ref, '_strips.png');
  writeFileSync(out, png);
  return `reports/component-library/${ref}/_strips.png`;
}

async function main(argv: string[]): Promise<void> {
  const { values } = parseArgs({
    options: { only: { type: 'string', multiple: true } },
    args: argv,
  });
  const only = values.only ?? [];
  const { rasterizeSvg } = await import('../node-compiler/renderer/raster.js');
  const rasterize = (svg: string) => rasterizeSvg(svg);
  const artifactsDir = join(LIB, 'artifacts');
  const refs = (await readdir(artifactsDir, { withFileTypes: true }))
    .filter((d) => d.isDirectory())
    .map((d) => d.name)
    .filter((ref) => only.length === 0 || only.some((needle) => ref.includes(needle)))
    .sort();
  for (const ref of refs) {
    const variants: AidVariant[] = [];
    for (const file of (await readdir(join(artifactsDir, ref))).filter((f) => f.endsWith('.json')).sort()) {
      const doc = JSON.parse(readFileSync(join(artifactsDir, ref, file), 'utf8')) as {
        example?: string; viewportRef?: string; styleRef?: string;
        golden?: { evidence?: AidVariant['evidence'] };
      };
      if (doc.example && doc.golden?.evidence?.length) {
        variants.push({ label: `${doc.example} ${doc.viewportRef} ${doc.styleRef}`, evidence: doc.golden.evidence });
      }
    }
    const out = await buildStrips(ref, variants, rasterize);
    console.log(out ? `${ref}: ${out} (${variants.length} variants)` : `${ref}: no motion-strip evidence`);
  }
}

if (process.argv[1] && process.argv[1].endsWith('component-library-review-aids.mts')) {
  await main(process.argv.slice(2));
}
