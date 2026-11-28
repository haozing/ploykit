// A SKETCH of the end of act II (beats 44..47) — what the frame looks like
// when the three identity cards are up. Not the film: a drawing to LOOK at
// before the cards are built, so that the layout is judged with the eyes and
// not in the head (the storyboard says "the card shrinks, flies to the left,
// the others fly in and line up in a row"; on a portrait stage a row of three
// is 330 px each, so here they are a column).
//
//   node sketch-cards.mjs        -> writes a PNG into the TEMP look folder
//
// Drawn to the film's stage, 1080 x 1920, at half size. The numbers on the
// cards are read off the packages (their manifests), not typed in.
import { createRequire } from 'node:module';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';

import { HOST_PARTS, REPO } from './paths.mjs';

const ROOT = REPO;
const require = createRequire(resolve(ROOT, 'measurement-resvg/package.json'));
const { Resvg } = require('@resvg/resvg-js');
const PARTS = HOST_PARTS;
const OUT = `${process.env.TEMP}/film01-look`;
mkdirSync(OUT, { recursive: true });

const manifest = (p) => JSON.parse(readFileSync(`${PARTS}/${p}/node.manifest.json`, 'utf8'));
// a package's drawing, its viewBox (the cut the part was frozen with), and
// its ids prefixed so that several can share a page
const drawing = (p) => {
  const svg = readFileSync(`${PARTS}/${p}/scene.svg`, 'utf8');
  const viewBox = svg.match(/viewBox="([^"]+)"/)[1];
  const body = svg.replace(/<\/?svg[^>]*>/g, '').replace(/id="/g, `id="${p}_`).replace(/url\(#/g, `url(#${p}_`).replace(/href="#/g, `href="#${p}_`);
  return { viewBox, body };
};

// one card: the part's drawing on the left, three lines on the right
const card = (p, y) => {
  const m = manifest(p);
  const d = drawing(p);
  const x = 90, w = 900, h = 170;
  const vh = 130, vw = Math.round(m.viewport.width * vh / m.viewport.height);
  const tx = x + vw + 56;
  return `
<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="18" fill="#1d1633" fill-opacity="0.94" stroke="#ffd98a" stroke-opacity="0.55" stroke-width="2"/>
<svg x="${x + 28}" y="${y + (h - vh) / 2}" width="${vw}" height="${vh}" viewBox="${d.viewBox}">${d.body}</svg>
<text x="${tx}" y="${y + 58}" font-size="34" font-weight="700" fill="#fff3d6" font-family="sans-serif">${p}</text>
<text x="${tx}" y="${y + 105}" font-size="28" fill="#ffd98a" font-family="sans-serif" letter-spacing="2">${m.bundleHash.slice(0, 12)}</text>
<text x="${tx}" y="${y + 145}" font-size="24" fill="#c9c1dd" font-family="sans-serif">${Math.round(m.viewport.width)} × ${Math.round(m.viewport.height)} px · ${m.frameCount} 帧</text>`;
};

const page = `<svg xmlns="http://www.w3.org/2000/svg" width="1080" height="1920" viewBox="0 0 1080 1920">
<rect width="1080" height="1920" fill="#1a1030"/>
${drawing('stage').body}
<text x="540" y="300" font-size="96" font-weight="700" fill="#fff3d6" text-anchor="middle" font-family="sans-serif">量一量，冻起来</text>
${card('char-z-act2', 520)}
${card('char-k', 720)}
${card('char-c', 920)}
<text x="540" y="1590" font-size="52" fill="#efeaf8" text-anchor="middle" font-family="sans-serif">每个零件都是一个包</text>
</svg>`;
writeFileSync(`${OUT}/sketch-cards.svg`, page);
writeFileSync(`${OUT}/sketch-cards.png`, new Resvg(page, { fitTo: { mode: 'width', value: 540 } }).render().asPng());
console.log(`written: ${OUT}/sketch-cards.png  (half size)`);
