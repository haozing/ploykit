// Make the identity cards of act II. A card on the stage is SEVERAL elements
// the host places: the card's ground (its background and border — this
// drawing), the part's own drawing put beside it as an image (the stage
// does that, it is not baked in here), and the lines of type — this drawing
// too, since they are what the card says and must not be typed in again.
//
//   node make-cards.mjs
//
// For each of three parts: the FRONT of its card (name, hash, size) and its
// BACK (what a package is: its size and its length), on a ground that is
// plainly the other side — light where the front is dark, so that a viewer
// sees the card turned over without being told.
//
// Everything a card says is READ off the part's package (node.manifest.json).
// Nothing is typed in: a card that quoted a hash by hand would be a second
// copy of the package's identity, and would drift from it.
//
// Also the hash of the measured part as it is shown on the part before the
// cards come: four groups of three, each its own drawing, so that the film
// brings them in one beat at a time.
//
// A card is 900 x 170. Its left 180 px are left empty here for the part's
// drawing, which the stage puts there.
import { readFileSync, writeFileSync } from 'node:fs';

import { DRAWINGS, HOST_PARTS } from './paths.mjs';

// (FILM01_PARTS_OUT says where the packages are: make-all.mjs sets it when it
// makes them into another directory, and the cards then say what THOSE
// packages are)
const PARTS = process.env.FILM01_PARTS_OUT ?? HOST_PARTS;
const SVG = DRAWINGS;

export const CARD = { w: 900, h: 170, drawingW: 180, textX: 232 };
const FONT = "'Noto Sans SC', 'Microsoft YaHei', sans-serif";
const FRONT = { ground: '#1d1633', groundOpacity: 0.94, border: '#ffd98a', name: '#fff3d6', hash: '#ffd98a', line: '#c9c1dd' };
const BACK = { ground: '#f4ecd8', groundOpacity: 0.97, border: '#8a6a2a', label: '#6b5a3a', value: '#241a3d' };

const manifest = (p) => JSON.parse(readFileSync(`${PARTS}/${p}/node.manifest.json`, 'utf8'));
const rounded = (w, h, c) => `<rect x="0" y="0" width="${w}" height="${h}" rx="18" fill="${c.ground}" fill-opacity="${c.groundOpacity}" stroke="${c.border}" stroke-width="2"/>`;
const text = (x, y, size, fill, what, extra = '') => `<text x="${x}" y="${y}" font-size="${size}" fill="${fill}" font-family="${FONT}" ${extra}>${what}</text>`;

export function cardFront(part) {
  const m = manifest(part);
  const tx = CARD.textX;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${CARD.w} ${CARD.h}" width="${CARD.w}" height="${CARD.h}">
${rounded(CARD.w, CARD.h, FRONT)}
${text(tx, 58, 34, FRONT.name, part, 'font-weight="700"')}
${text(tx, 105, 28, FRONT.hash, m.bundleHash.slice(0, 12), 'letter-spacing="2"')}
${text(tx, 145, 24, FRONT.line, `${Math.round(m.viewport.width)} × ${Math.round(m.viewport.height)} px · ${m.frameCount} 帧`)}
</svg>
`;
}

export function cardBack(part) {
  const m = manifest(part);
  const vw = Math.round(m.viewport.width), vh = Math.round(m.viewport.height);
  const line = (y, label, value) => `${text(CARD.textX, y, 24, BACK.label, label)}${text(CARD.w - 28, y, 30, BACK.value, value, 'text-anchor="end" font-weight="700"')}`;
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${CARD.w} ${CARD.h}" width="${CARD.w}" height="${CARD.h}">
${rounded(CARD.w, CARD.h, BACK)}
${text(CARD.textX, 46, 24, BACK.label, '翻过来：一个包是什么')}
${line(90, '尺寸', `${vw} × ${vh} px`)}
${line(134, '长度', `${m.frameCount} 帧 = ${(m.frameCount / 30).toFixed(1)} 秒`)}
</svg>
`;
}

// The hash on the stage: the FIRST twelve characters of the part's bundle
// hash (a bundle hash is 64 hex characters; twelve is what a card can carry),
// in four groups of three — each its own drawing, so that the film brings
// them in one beat at a time.
export function hashGroups(part) {
  return [0, 3, 6, 9].map((i) => manifest(part).bundleHash.slice(i, i + 3));
}

if (process.argv[1] && process.argv[1].endsWith('make-cards.mjs')) {
  // the first card is the part the act measures, frozen for as long as it
  // stands there; the other two are the parts that loop in act III
  const parts = ['char-z-measured', 'char-k', 'char-c'];
  let n = 0;
  for (const p of parts) {
    writeFileSync(`${SVG}/card-${p}-front.svg`, cardFront(p));
    writeFileSync(`${SVG}/card-${p}-back.svg`, cardBack(p));
    n += 2;
    const m = manifest(p);
    console.log(`ok ${p}: hash ${m.bundleHash.slice(0, 12)}, ${Math.round(m.viewport.width)} x ${Math.round(m.viewport.height)}, ${m.frameCount} frames`);
  }
  hashGroups(parts[0]).forEach((g, i) => {
    const w = 110, h = 46;
    writeFileSync(`${SVG}/hash-${i}.svg`, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}">${text(w / 2, 36, 34, '#ffd98a', g, 'text-anchor="middle" letter-spacing="3"')}</svg>`);
    n += 1;
  });
  console.log(`made ${n} drawings (6 card faces + 4 hash groups) into ${SVG}`);
}
