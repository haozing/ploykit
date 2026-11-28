// What size was each frozen part made for? Reads it back off the packages
// themselves — no session record, no memory: the crop the drawing was cut
// to and the viewport it was frozen at are both in the package's files.
//
//   node src/parts-report.mjs
//
// For every part under the host's film-01/parts: what it is, how long it is
// up, how big it is on the stage, and — for a part that moves — how much
// room the package leaves around the drawing's ink.
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';

import { HOST_PARTS } from '../paths.mjs';

const PARTS = HOST_PARTS;
const json = (file) => JSON.parse(readFileSync(file, 'utf8'));
// A character part sits centred in the main band of the portrait stage
// (bottom on y 1400); a full-canvas backdrop or prop sits at 0,0.
const fullCanvas = (p) => p.viewport.width === 1080 && p.viewport.height === 1920;
const seat = (p) => (fullCanvas(p)
  ? 'x    0  y    0'
  : `x ${((1080 - p.viewport.width) / 2).toFixed(0).padStart(4)}  y ${(1400 - p.viewport.height).toFixed(0).padStart(4)}`);

const rows = [];
for (const name of readdirSync(PARTS).sort()) {
  const dir = join(PARTS, name);
  if (!statSync(dir).isDirectory()) continue;
  const part = json(join(dir, 'part.json'));
  const manifest = json(join(dir, 'node.manifest.json'));
  const bundle = json(join(dir, 'node.bundle.json'));
  const tracks = bundle.artifact.motion.tracks;
  const viewportsAgree = manifest.viewport.width === part.viewport.width && manifest.viewport.height === part.viewport.height;
  // pad is stated in pixels of the FROZEN part (make-part.mjs: "the travel is
  // stated in px of the frozen part"), so it is already on the stage's scale.
  // It is the room left around the drawing's ink, on every side.
  const room = part.crop ? `ink + ${part.pad.toFixed(1)} px on every side` + (part.reliable ? '' : '  (not reliable: wide blur)') : '';
  rows.push([
    name.padEnd(19),
    (part.motion ?? 'none').padEnd(13),
    `${String(manifest.frameCount).padStart(3)}f ${(manifest.frameCount / 30).toFixed(1).padStart(4)}s`,
    `${manifest.viewport.width}x${manifest.viewport.height}`.padEnd(14),
    viewportsAgree ? '    ' : '!! ',
    seat(part).padEnd(16),
    `tracks ${String(tracks.length).padStart(2)} ${tracks[0]?.target ?? '-'}`.padEnd(34),
    room,
  ].join('  '));
}
console.log(['part', 'motion', 'up for', 'viewport', '', 'seat on the stage', 'motion inside the package', 'room left around the ink'].join('  '));
for (const row of rows) console.log(row);
