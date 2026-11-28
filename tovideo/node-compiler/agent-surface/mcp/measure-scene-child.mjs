// Measure where a drawing actually PAINTS: rasterize it and scan for ink.
//
//   node measure-scene-child.mjs <svg-file> <width> <height>
//
// This is the child-process half of the measure_scene tool. It runs ALONE on
// purpose: resvg panics on some inputs and takes its whole process with it,
// and the MCP server it serves is a long-lived stdio process — a panic there
// would end the session. The parent (measure-scene.mjs) spawns this file and
// reads one JSON line from it.
//
// The question answered is the one an author needs to crop a drawing to a
// part: of the whole canvas, which rectangle has paint on it? It is answered
// by rasterizing at the canvas's own size and scanning alpha — not by
// resvg's getBBox(), which ignores filter effects: on the title drawing used
// to calibrate this tool getBBox was 89 px smaller than the painted area.
//
// ANY alpha counts as paint (> 0), including the last haze of a shadow: a
// crop that is meant to lose nothing must be measured at exactly that
// standard (a threshold of alpha > 8 cut 12872 px off the title's shadow).
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

// resvg is resolved from the sibling `measurement-resvg` package, by path:
// `semantic-node-compiler` must stay self-contained and must not depend on a
// non-declared sibling (the same reason measurement-profile.mjs imports that
// package dynamically). The path is built with fileURLToPath + resolve — a
// URL's .pathname is not a Windows path (it keeps a leading slash and is not
// decoded), and createRequire then looks somewhere else entirely.
const require = createRequire(resolve(fileURLToPath(new URL('../../../measurement-resvg/package.json', import.meta.url))));

const [file, widthText, heightText] = process.argv.slice(2);
const width = Number(widthText);
const height = Number(heightText);

function emit(value) {
  process.stdout.write(`${JSON.stringify(value)}\n`);
}

try {
  const { Resvg } = require('@resvg/resvg-js');
  const svg = readFileSync(file, 'utf8');
  const rendered = new Resvg(svg, {
    fitTo: { mode: 'width', value: width },
    background: 'rgba(0,0,0,0)',
  }).render();
  const { pixels, width: w, height: h } = rendered;
  if (w !== width || h !== height) {
    emit({ ok: false, code: 'MEASURE_SIZE_MISMATCH', message: `rendered ${w}x${h}, asked ${width}x${height}` });
    process.exit(0);
  }
  let minX = w, minY = h, maxX = -1, maxY = -1, painted = 0;
  for (let y = 0; y < h; y += 1) {
    const row = y * w * 4;
    for (let x = 0; x < w; x += 1) {
      if (pixels[row + x * 4 + 3] > 0) {
        painted += 1;
        if (x < minX) minX = x;
        if (x > maxX) maxX = x;
        if (y < minY) minY = y;
        if (y > maxY) maxY = y;
      }
    }
  }
  emit(painted === 0
    ? { ok: true, empty: true, painted: 0, width: w, height: h }
    : { ok: true, empty: false, painted, width: w, height: h, ink: { x: minX, y: minY, width: maxX - minX + 1, height: maxY - minY + 1 } });
} catch (error) {
  emit({ ok: false, code: 'MEASURE_FAILED', message: error instanceof Error ? error.message : String(error) });
}
