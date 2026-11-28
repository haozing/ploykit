// Cut the stamp's drawing down to its ring, so that on the stage the side of
// its box IS the diameter of its ring.
//
//   node make-stamp.mjs
//
// The stamp was drawn on the film's whole canvas (1080x1920) because it went
// up as a full-canvas package. Put up as an image in a square box it is
// fitted inside that box by its TALLER side (contain), so the ring came out
// at 216 px in a 520 px box — 0.27 of the canvas width, not 1: the 1920 of
// empty canvas above and below the ring was what was scaled.
//
// So the drawing the stage puts up is the ring and nothing else: measure_scene
// says where the ink is, the cut is its suggested box (ink + 6 px), and the
// box is made square about the ring's centre so the fitted drawing fills it
// both ways. (The glow is wide, so measure_scene marks the ink "not
// reliable" — here that only makes the margin a little larger.)
import { writeFileSync } from 'node:fs';
import { spawn } from 'node:child_process';

import { DRAWINGS, REPO } from './paths.mjs';

const ROOT = REPO;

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
send('initialize', { protocolVersion: '2024-11-05', capabilities: {}, clientInfo: { name: 'make-stamp', version: '0' } });
await new Promise((r) => setTimeout(r, 900));

const source = `${DRAWINGS}/stamp.svg`;
const svg = (await import('node:fs')).readFileSync(source, 'utf8');
const measured = await call('measure_scene', { svg });
if (!measured.ok) { console.log(`FAIL: measure_scene refused the stamp: ${JSON.stringify(measured.errors).slice(0, 300)}`); child.kill(); process.exit(1); }
const { x, y, width, height } = measured.ink;
// the suggested box (ink + the tool's 6 px), made square about the ring's centre
const cx = x + width / 2, cy = y + height / 2;
const side = Math.ceil(Math.max(width, height) + 12);
const cut = { x: Math.round(cx - side / 2), y: Math.round(cy - side / 2), w: side, h: side };
const cropped = svg.replace(/<svg\b[^>]*>/u, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${cut.x} ${cut.y} ${cut.w} ${cut.h}" width="${cut.w}" height="${cut.h}">`);
const checked = await call('inspect_scene', { svg: cropped });
if (!checked.ok) { console.log(`FAIL: inspect_scene refused the cut stamp: ${JSON.stringify(checked.errors).slice(0, 300)}`); child.kill(); process.exit(1); }
child.kill();
writeFileSync(`${DRAWINGS}/stamp-ring.svg`, cropped);
console.log(`ok stamp-ring.svg: viewBox ${cut.x} ${cut.y} ${cut.w}x${cut.h} (ink ${width}x${height} at ${x},${y}; reliable=${measured.reliable}, maxBlur=${measured.maxBlur})`);
