// Freeze a still part for the film (a backdrop, a prop) through the real tools.
//   node make-still.mjs <name> <width> <height> [frames] [drawing]
// <name> is the part; <drawing> is the SVG it is made from (default: the part's
// own name) — one drawing can be frozen into several parts of different lengths.
// The drawing is already the size of its viewport: nothing is measured or
// cropped, only sanitized and frozen, motion none.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { spawn } from 'node:child_process';
import { resolve } from 'node:path';

import { DRAWINGS, HOST_PARTS, REPO } from './paths.mjs';

const ROOT = REPO;
const OUT = process.env.FILM01_PARTS_OUT ?? HOST_PARTS;
const [name, wArg, hArg, framesArg, drawingArg] = process.argv.slice(2);
// How long the part is up. It is the package's own length, and the host refuses a
// node whose window runs past the end of the film — so a backdrop is frozen for
// the length of the film it is used in (default: the whole of film 01, 900 frames).
const frames = Number(framesArg ?? 900);
const drawing = drawingArg ?? name;
const viewport = { width: Number(wArg), height: Number(hArg) };
const child = spawn(process.execPath, [`${ROOT}/node-compiler/agent-surface/mcp/server.mjs`], { env: { ...process.env, TOVIDEO_PACK_MANIFEST: ROOT }, stdio: ['pipe', 'pipe', 'pipe'] });
const pending = new Map(); let buffer = '';
child.stdout.on('data', (chunk) => { buffer += String(chunk); let nl; while ((nl = buffer.indexOf('\n')) >= 0) { const line = buffer.slice(0, nl); buffer = buffer.slice(nl + 1); if (!line.trim()) continue; let m; try { m = JSON.parse(line); } catch { continue; } if (m.id !== undefined && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); } } });
let id = 0; const send = (method, params) => new Promise((res) => { const i = ++id; pending.set(i, res); child.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: i, method, params }) + '\n'); });
const call = async (tool, args) => JSON.parse((await send('tools/call', { name: tool, arguments: args })).result.content[0].text);
send('initialize', { protocolVersion: '2024-11-05', capabilities: {}, clientInfo: { name: 'make-still', version: '0' } });
await new Promise((r) => setTimeout(r, 900));
const svg = readFileSync(resolve(DRAWINGS, `${drawing}.svg`), 'utf8');
const frozen = await call('freeze_scene', { svg, name: `film01-${name}`, viewport, frameCount: frames, frameRate: { numerator: 30, denominator: 1 }, motion: 'none' });
child.kill();
if (!frozen.ok) { console.log(`FAIL ${name}: ${JSON.stringify(frozen.errors).slice(0, 400)}`); process.exit(1); }
const dir = `${OUT}/${name}`;
mkdirSync(dir, { recursive: true });
writeFileSync(`${dir}/node.manifest.json`, frozen.scene.package.manifestText);
writeFileSync(`${dir}/node.bundle.json`, frozen.scene.package.bundleText);
writeFileSync(`${dir}/scene.svg`, frozen.scene.svg);
writeFileSync(`${dir}/part.json`, JSON.stringify({ name, motion: 'none', viewport, frameCount: frames, assetHash: frozen.scene.assetHash, pad: 0, warnings: frozen.warnings.map((w) => w.code) }, null, 1) + '\n');
console.log(`OK ${name}: ${viewport.width}x${viewport.height}, ${frames} frames, asset ${frozen.scene.assetHash.slice(0, 12)}, warnings: ${frozen.warnings.map((w) => w.code.replace('FREE_SCENE_', '')).join(',') || '-'}`);
