// Look at a character's strokes: render each moment (stroke 1; strokes 1+2;
// strokes 1+2+3; the coloured drawing) with the project's own rasterizer,
// the same cut and size as the character's part, and write the four side by
// side to be LOOKED at.
//
//   node look-strokes.mjs
//
// A measurement aid (it renders with resvg, not with Chrome): it says
// whether the strokes are the right shapes in the right places. The film is
// rendered by the host; what the host makes of them is checked by the test.
import { createRequire } from 'node:module';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';

import { DRAWINGS, HOST_PARTS, REPO } from './paths.mjs';

const ROOT = REPO;
const require = createRequire(resolve(ROOT, 'measurement-resvg/package.json'));
const { Resvg } = require('@resvg/resvg-js');

const SVG = DRAWINGS;
const PARTS = HOST_PARTS;
const OUT = `${process.env.TEMP}/film01-look/strokes`;
const BACKDROP = '#2a2140';

const CHARACTERS = [
  ['char-z', 'char-z-act2'],
  ['char-k', 'char-k-enter'],
  ['char-c', 'char-c-enter'],
];

// a drawing's body, its ids and references given a prefix so several
// drawings can share a page
const body = (svg, p) => svg
  .replace(/<\/?svg[^>]*>/g, '')
  .replace(/id="/g, `id="${p}`)
  .replace(/url\(#/g, `url(#${p}`)
  .replace(/href="#/g, `href="#${p}`);

mkdirSync(OUT, { recursive: true });
for (const [char, part] of CHARACTERS) {
  const manifest = JSON.parse(readFileSync(`${PARTS}/${part}/node.manifest.json`, 'utf8'));
  const strokes = [1, 2, 3].map((i) => readFileSync(`${SVG}/${char}-stroke-${i}.svg`, 'utf8'));
  const viewBox = strokes[0].match(/viewBox="([^"]+)"/)[1];
  const coloured = readFileSync(`${PARTS}/${part}/scene.svg`, 'utf8');
  const W = Math.round(manifest.viewport.width / 2), H = Math.round(manifest.viewport.height / 2), gap = 20;
  const moments = [strokes.slice(0, 1), strokes.slice(0, 2), strokes, [coloured]];
  // each moment in its own cell: a nested <svg> with the drawing's viewBox
  // scales the drawing to the cell (a viewBox on a <g> does nothing — the
  // first version of this script drew every cell too big and cut it off)
  const cell = (svgs, i) => `<svg x="${i * (W + gap)}" y="0" width="${W}" height="${H}" viewBox="${viewBox}">${svgs.map((s, j) => body(s, `${i}_${j}_`)).join('')}</svg>`;
  const page = `<svg xmlns="http://www.w3.org/2000/svg" width="${(W + gap) * 4}" height="${H}">
<rect width="100%" height="100%" fill="${BACKDROP}"/>
${moments.map(cell).join('\n')}
</svg>`;
  writeFileSync(`${OUT}/${char}.png`, new Resvg(page, { fitTo: { mode: 'width', value: (W + gap) * 4 } }).render().asPng());
  console.log(`rendered ${char}: ${(W + gap) * 4}x${H}  (stroke 1 | +2 | +3 | coloured)`);
}
console.log(`written to ${OUT}`);
