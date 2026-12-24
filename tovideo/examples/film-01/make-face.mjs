// Make a drawing of the face's features alone (the two eyes, the nose and
// the two cheeks of char-z), cut and placed EXACTLY as the part the film
// measures is — so that a pixel of it is a pixel of the part's face, and "is
// this pixel a feature?" is answered by rendering.
//
//   node make-face.mjs
//
// Why not a box round the features: a box holds the blank bar between them
// too (measured: with the stamp beside the face, 1782 px inside the face's
// box were under the stamp's ring — and none of them a feature).
//
// The part (char-z-act2) is the drawing cut to its suggested viewBox and
// shown in a viewport of the part's own; the cut is read from the part's
// part.json, so that the two cannot drift apart.
//
// It is a measurement aid for the test, not something the film puts up.
import { readFileSync, writeFileSync } from 'node:fs';

import { DRAWINGS, HOST_PARTS } from './paths.mjs';

const SVG = DRAWINGS;
const PARTS = HOST_PARTS;
const part = JSON.parse(readFileSync(`${PARTS}/char-z-act2/part.json`, 'utf8'));
const src = readFileSync(`${SVG}/char-z.svg`, 'utf8');

// the features, exactly as the drawing has them
const eyes = src.match(/<path [^>]*stroke="#5a6fd8"[^>]*\/>/gu) ?? [];
const cheeks = src.match(/<ellipse [^>]*fill="url\(#cheek\)"[^>]*\/>/gu) ?? [];
const nose = src.match(/<path [^>]*fill="#1b2430"[^>]*\/>/gu) ?? [];
const defs = src.match(/<defs>[\s\S]*<\/defs>/u)[0];
const group = src.match(/<g transform="translate\([^)]*\)">/u)[0];

// the part's cut: part.json has {x, y, w, h} of the viewBox the drawing was
// frozen with (or "crop" for a part made with make-part.mjs)
const c = part.crop;
const cut = `viewBox="${c.x} ${c.y} ${c.w} ${c.h}" width="${c.w}" height="${c.h}"`;

const out = `<svg xmlns="http://www.w3.org/2000/svg" ${cut}>
${defs}
<g id="char-z-face">
  ${group}
    ${[...eyes, ...cheeks, ...nose].join('\n    ')}
  </g>
</g>
</svg>
`;
writeFileSync(`${SVG}/char-z-face.svg`, out);
console.log(`ok char-z-face.svg: ${eyes.length} eyes, ${cheeks.length} cheeks, ${nose.length} nose; viewBox ${c.x} ${c.y} ${c.w}x${c.h} (the part's own cut)`);
