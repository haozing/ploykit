// Split each character into STROKES: line drawings the film can show one
// beat at a time, so that a character is seen being drawn.
//
//   node make-strokes.mjs
//
// A stroke is a group of the drawing's own elements. Which elements make a
// stroke is said HERE, per character, by the comment the drawing puts above
// them (the drawings were written with one comment per part: legs, arms,
// face...) — the comment is the drawing's own word for the part, so nothing
// is picked by guessing what a path looks like.
//
// Strokes 1..3 are LINE drawings: the same shapes, filled with nothing and
// drawn in one line colour. The 4th stroke is the drawing itself, coloured —
// the part's own scene.svg, which is not written here. So the strokes of a
// character go to parts/svg/<char>-stroke-1..3.svg.
//
// Each stroke is cut exactly as the part it belongs to (that part's own crop
// from part.json), so that a pixel of a stroke is a pixel of the character.
//
// All three characters are split, so that the choice of who is seen being
// drawn can change; in the film as it stands only char-z is (the others are
// too small on the portrait stage for their strokes to read).
//
// What each stroke holds is printed, to be READ: a stroke that comes out
// empty or with the wrong things in it is wrong here, before any frame.
import { readFileSync, writeFileSync } from 'node:fs';

import { DRAWINGS, HOST_PARTS } from './paths.mjs';

const SVG = DRAWINGS;
const PARTS = HOST_PARTS;

// char -> { part: the frozen part it is cut like, strokes: [[comment, ...], ...] }
// The comments are matched from the start of the comment's text.
const CHARACTERS = {
  'char-z': {
    part: 'char-z-act2',
    strokes: [['legs'], ['3D thickness', 'top bar', 'slanted bar', 'bottom bar'], ['back arm', 'face', 'front arm']],
  },
  'char-k': {
    part: 'char-k-enter',
    strokes: [['legs'], ['body'], ['arms', 'terminal prompt', 'face']],
  },
  'char-c': {
    part: 'char-c-enter',
    strokes: [['back leg'], ['sprout', 'body'], ['face', 'front leg']],
  },
};
const LINE = '#e9e4f4'; // the line colour of an uncoloured stroke

// split the group's body into (comment, elements) runs: each comment opens a
// run that holds every element up to the next comment
function runs(body) {
  const out = [];
  let current = { comment: '', items: [] };
  out.push(current);
  const re = /<!--\s*(.*?)\s*-->|(<(?:path|ellipse|circle|rect|line|polyline|polygon)\b[\s\S]*?\/?>)|(<g\b[^>]*>)|(<\/g>)/g;
  let m;
  while ((m = re.exec(body))) {
    if (m[1] !== undefined) {
      current = { comment: m[1], items: [] };
      out.push(current);
    } else if (m[2] !== undefined) current.items.push(m[2]);
    else if (m[3] !== undefined) current.items.push({ open: m[3] });
    else if (m[4] !== undefined) current.items.push({ close: true });
  }
  return out;
}

// a shape as a line drawing: no fill, drawn in the LINE colour whatever it
// was drawn in (the drawings outline themselves in near-black, which on the
// film's dark backdrop is not a line at all — seen on the first strokes: legs
// that were not there), with a stroke of its own thickness or a default one
function asLine(el) {
  const tag = el.match(/^<(\w+)/)[1];
  const width = el.match(/\bstroke-width="([^"]+)"/)?.[1];
  const attrs = el.replace(/^<\w+\s*/, '').replace(/\/?\s*>$/, '');
  // drop every paint attribute; what is left is the geometry
  const geometry = attrs.replace(/\s(?:fill|stroke|stroke-width|stroke-opacity|stroke-linecap|stroke-linejoin|stroke-dasharray|opacity|filter)="[^"]*"/g, '');
  return `<${tag} ${geometry} fill="none" stroke="${LINE}" stroke-width="${width ?? '4'}" stroke-linecap="round" stroke-linejoin="round"/>`;
}

let problems = 0;
for (const [char, spec] of Object.entries(CHARACTERS)) {
  const src = readFileSync(`${SVG}/${char}.svg`, 'utf8');
  const part = JSON.parse(readFileSync(`${PARTS}/${spec.part}/part.json`, 'utf8'));
  const c = part.crop;
  const defs = src.match(/<defs>[\s\S]*<\/defs>/u)[0];
  const outer = src.match(/<g id="[^"]+">/u)[0];
  const inner = src.match(/<g transform="[^"]+">/u)?.[0];
  const body = src.slice(src.indexOf(inner) + inner.length);
  const found = runs(body);
  console.log(`\n${char} (${spec.part}: viewBox ${c.x} ${c.y} ${c.w}x${c.h}) — the drawing's parts:`);
  for (const r of found) console.log(`   "${r.comment}": ${r.items.length} items`);
  spec.strokes.forEach((comments, i) => {
    const chosen = found.filter((r) => comments.some((cm) => r.comment.toLowerCase().startsWith(cm.toLowerCase())));
    const missing = comments.filter((cm) => !found.some((r) => r.comment.toLowerCase().startsWith(cm.toLowerCase())));
    const shapes = chosen.flatMap((r) => r.items.filter((it) => typeof it === 'string'));
    if (missing.length || shapes.length === 0) {
      problems++;
      console.log(`   stroke ${i + 1} ${JSON.stringify(comments)}: MISSING ${JSON.stringify(missing)} — fix the names in this script`);
      return;
    }
    console.log(`   stroke ${i + 1}: ${shapes.length} shapes from ${JSON.stringify(chosen.map((r) => r.comment))}`);
    if (i < 3) {
      // a line drawing: no filter (the glow is colour), the shapes as lines
      const out = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${c.x} ${c.y} ${c.w} ${c.h}" width="${c.w}" height="${c.h}">
${defs}
${outer}
  ${inner}
    ${shapes.map(asLine).join('\n    ')}
  </g>
</g>
</svg>
`;
      writeFileSync(`${SVG}/${char}-stroke-${i + 1}.svg`, out);
    }
  });
  // Stroke 4 — the coloured drawing — is not written here: it is the part's
  // own scene.svg (the sanitized drawing, with its hash for an identity),
  // which the stage puts up with image(); the strokes above were cut to that
  // same part's crop, so the four line up pixel for pixel.
}
console.log(problems ? `\n${problems} stroke(s) could not be made` : '\nall strokes made');
process.exit(problems ? 1 : 0);
