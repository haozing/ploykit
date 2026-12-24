// Make the four corner marks of the viewfinder, each its own drawing.
//
//   node make-corners.mjs
//
// The viewfinder used to be one drawing of a fixed size. To CLOSE IN, its
// corners have to travel, each on its own path — so each corner is a drawing
// of its own (an L: two arms of 80 px, 10 px thick, with a glow), put up with
// the stage's image() and moved by the host.
//
// Each is drawn in a 112x112 box. The corner of the L — where its two arms
// meet — is 16 px in from the box's edges that the corner points at:
//
//   tl  corner at (16, 16)    arms go right and down
//   tr  corner at (96, 16)    arms go left  and down
//   br  corner at (96, 96)    arms go left  and up
//   bl  corner at (16, 96)    arms go right and up
//
// so on the stage a corner mark whose box is at (x, y) has the corner of its
// L at (x + 16, y + 16) for tl, at (x + 96, y + 16) for tr, and so on: that
// is the point the film aims at the part's corner.
//
// Only the tool's two checks are needed (no package: the drawings go up as
// images): measure_scene must find the ink and inspect_scene must accept it.
import { mkdirSync, writeFileSync } from 'node:fs';
import { spawn } from 'node:child_process';

import { DRAWINGS, REPO } from './paths.mjs';

const ROOT = REPO;
const OUT = DRAWINGS;
const ARM = 80, INSET = 16, SIZE = 112;

// [dx, dy]: the direction each arm runs from the corner
const CORNERS = { tl: [1, 1], tr: [-1, 1], br: [-1, -1], bl: [1, -1] };
const cornerOf = (name) => {
  const [dx, dy] = CORNERS[name];
  return [dx > 0 ? INSET : SIZE - INSET, dy > 0 ? INSET : SIZE - INSET];
};

const svgOf = (name) => {
  const [cx, cy] = cornerOf(name);
  const [dx, dy] = CORNERS[name];
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${SIZE} ${SIZE}" width="${SIZE}" height="${SIZE}">
  <title>viewfinder corner ${name}</title>
  <defs>
    <filter id="glow" x="-60%" y="-60%" width="220%" height="220%">
      <feGaussianBlur in="SourceAlpha" stdDeviation="6" result="b"/>
      <feFlood flood-color="#ffd98a" flood-opacity="0.9"/>
      <feComposite in2="b" operator="in" result="halo"/>
      <feMerge><feMergeNode in="halo"/><feMergeNode in="SourceGraphic"/></feMerge>
    </filter>
  </defs>
  <path d="M${cx + dx * ARM} ${cy} L${cx} ${cy} L${cx} ${cy + dy * ARM}" fill="none" stroke="#ffe7b0" stroke-width="10" stroke-linecap="round" filter="url(#glow)"/>
</svg>
`;
};

mkdirSync(OUT, { recursive: true });
const child = spawn(process.execPath, [`${ROOT}/node-compiler/agent-surface/mcp/server.mjs`], { env: { ...process.env, TOVIDEO_PACK_MANIFEST: ROOT }, stdio: ['pipe', 'pipe', 'inherit'] });
const pending = new Map();
let buffer = '';
child.stdout.on('data', (chunk) => {
  buffer += String(chunk);
  let nl;
  while ((nl = buffer.indexOf('\n')) >= 0) {
    const line = buffer.slice(0, nl);
    buffer = buffer.slice(nl + 1);
    if (!line.trim()) continue;
    let m;
    try { m = JSON.parse(line); } catch { continue; }
    if (m.id !== undefined && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
  }
});
let id = 0;
const send = (method, params) => new Promise((res) => { const i = ++id; pending.set(i, res); child.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: i, method, params }) + '\n'); });
const call = async (tool, args) => JSON.parse((await send('tools/call', { name: tool, arguments: args })).result.content[0].text);
send('initialize', { protocolVersion: '2024-11-05', capabilities: {}, clientInfo: { name: 'make-corners', version: '0' } });
await new Promise((r) => setTimeout(r, 900));

for (const name of Object.keys(CORNERS)) {
  const svg = svgOf(name);
  const seen = await call('measure_scene', { svg });
  if (!seen.ok) { console.log(`FAIL ${name}: ${JSON.stringify(seen.errors).slice(0, 300)}`); child.kill(); process.exit(1); }
  const checked = await call('inspect_scene', { svg });
  if (!checked.ok) { console.log(`FAIL ${name} (inspect): ${JSON.stringify(checked.errors).slice(0, 300)}`); child.kill(); process.exit(1); }
  writeFileSync(`${OUT}/corner-${name}.svg`, svg);
  const [cx, cy] = cornerOf(name);
  console.log(`ok ${name}: corner of the L at (${cx}, ${cy})   ink ${JSON.stringify(seen.ink)}   reliable=${seen.reliable}`);
}
child.kill();
