// Make one part of the film, the agent's way: measure_scene -> crop -> freeze_scene.
//
//   node make-part.mjs <name> <motion> <targetHeightPx> [targetWidthPx] [beats] [partName]
//
// A part on the portrait stage is the drawing cropped to the tool's suggested
// viewBox (the ink + 6 px) plus the loop's travel, frozen at a viewport that
// fits both `targetHeightPx` tall and `targetWidthPx` wide (the smaller fit).
// freeze_scene scales the drawing into the viewport (fit: contain), so the part
// comes out at the size the stage needs. The viewport's shape follows the
// viewBox's, never a number of this script's.
//
// `beats` is how long the part is up — its package's own length (the host
// refuses a node whose window runs past the end of the film, and a node's
// length must equal its package's). `partName` lets one drawing be frozen
// into several parts (a looping one, an entering one, of different lengths).
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { spawn } from 'node:child_process';

import { DRAWINGS, HOST_PARTS, REPO } from './paths.mjs';

const ROOT = REPO;
// the drawings stay with the film's working files; the packages go where the host's fixtures live
// (FILM01_PARTS_OUT sends them elsewhere: make-all.mjs makes a copy to compare)
const OUT = process.env.FILM01_PARTS_OUT ?? HOST_PARTS;
const [name, motion, heightArg, widthArg, beatsArg, partNameArg] = process.argv.slice(2);
const targetHeight = Number(heightArg);
const partName = partNameArg ?? name;
const FPS = 30;
const BEATS = Number(beatsArg ?? 8); // default: one solo of act III
const FRAMES = BEATS * 12;

// An entrance (push-in, fade-in) plays once over the part's first 12 frames and
// then holds; it moves the picture, so it needs room like a loop does. push-in
// scales to 1.12 (12% of the drawing's height, half of it on each side);
// fade-in does not move the drawing at all.
const LOOP_MOTIONS = ['bounce-soft', 'bounce-strong', 'pulse', 'flash'];
const travel = (m, h) => ({ 'bounce-soft': 12, 'bounce-strong': 24, pulse: h * 0.03, 'push-in': h * 0.06 }[m] ?? 0);

const child = spawn(process.execPath, [`${ROOT}/node-compiler/agent-surface/mcp/server.mjs`], { env: { ...process.env, TOVIDEO_PACK_MANIFEST: ROOT }, stdio: ['pipe', 'pipe', 'pipe'] });
const pending = new Map(); let buffer = ''; const stderr = [];
child.stderr.on('data', (c) => stderr.push(String(c)));
child.stdout.on('data', (chunk) => { buffer += String(chunk); let nl; while ((nl = buffer.indexOf('\n')) >= 0) { const line = buffer.slice(0, nl); buffer = buffer.slice(nl + 1); if (!line.trim()) continue; let m; try { m = JSON.parse(line); } catch { continue; } if (m.id !== undefined && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); } } });
let id = 0; const send = (method, params) => new Promise((res) => { const i = ++id; pending.set(i, res); child.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: i, method, params }) + '\n'); });
const call = async (tool, args) => JSON.parse((await send('tools/call', { name: tool, arguments: args })).result.content[0].text);
send('initialize', { protocolVersion: '2024-11-05', capabilities: {}, clientInfo: { name: 'make-part', version: '0' } });
await new Promise((r) => setTimeout(r, 900));

const svg = readFileSync(`${DRAWINGS}/${name}.svg`, 'utf8');
const measured = await call('measure_scene', { svg });
if (!measured.ok) { console.log(`FAIL ${name}: measure_scene refused: ${JSON.stringify(measured.errors).slice(0, 300)}`); child.kill(); process.exit(1); }
const [bx, by, bw, bh] = measured.suggestedViewBox;
const pad = travel(motion, targetHeight);
// in the drawing's own units: the travel is stated in px of the FROZEN part, so
// it is scaled back into the drawing's units here
const scale = bh / targetHeight;
const drawingPad = pad * scale;
const crop = { x: bx - drawingPad, y: by - drawingPad, w: bw + 2 * drawingPad, h: bh + 2 * drawingPad };
const cropped = svg.replace(/<svg\b[^>]*>/u, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${crop.x} ${crop.y} ${crop.w} ${crop.h}" width="${crop.w}" height="${crop.h}">`);
// The viewport has the crop's shape. Its size is the smaller of two fits, so a
// part can neither stand taller than the band nor run off the sides of a
// portrait stage: fit the height (targetHeight + travel), then the width (at
// most targetWidth), and take whichever is smaller. (The terminal is wide and
// flat — 384x270 — and fitted to the height alone it came out 1325 px wide on
// a 1080 px stage.)
const targetWidth = Number(widthArg ?? 960);
const fitHeight = (targetHeight + 2 * pad) / (crop.h / 1);
const fitWidth = targetWidth / crop.w;
const scaleToStage = Math.min(fitHeight, fitWidth);
// The viewport must have EXACTLY the viewBox's proportions: freeze_scene
// refuses a relative difference over 0.001. Rounding both sides independently
// broke that for small parts (330x400 against 234x284 was 0.0013 off), so the
// height is rounded and the width is derived from it — one rounding, no drift.
// The host places a node at its package's viewport, and an element box is a
// float, so a fractional width is fine downstream.
const viewportHeight = Math.round(crop.h * scaleToStage);
const viewport = { width: Number((crop.w * viewportHeight / crop.h).toFixed(3)), height: viewportHeight };
// Only a LOOP needs the tempo: it repeats for the whole duration. An entrance
// (push-in, fade-in) plays once and takes no beat.
const loop = LOOP_MOTIONS.includes(motion);
const frozen = await call('freeze_scene', { svg: cropped, name: `film01-${partName}`, viewport, frameCount: FRAMES, frameRate: { numerator: FPS, denominator: 1 }, motion, ...(loop ? { beat: { bpm: 150 } } : {}) });
child.kill();
if (!frozen.ok) { console.log(`FAIL ${partName}: freeze_scene refused: ${JSON.stringify(frozen.errors).slice(0, 300)}`); process.exit(1); }
const dir = `${OUT}/${partName}`;
mkdirSync(dir, { recursive: true });
writeFileSync(`${dir}/node.manifest.json`, frozen.scene.package.manifestText);
writeFileSync(`${dir}/node.bundle.json`, frozen.scene.package.bundleText);
writeFileSync(`${dir}/scene.svg`, frozen.scene.svg);
const manifest = JSON.parse(frozen.scene.package.manifestText);
const tracks = JSON.parse(frozen.scene.package.bundleText).artifact.motion.tracks;
writeFileSync(`${dir}/part.json`, JSON.stringify({ name: partName, motion, viewport, frameCount: FRAMES, assetHash: frozen.scene.assetHash, inkAtFullSize: measured.ink, reliable: measured.reliable, pad, crop }, null, 1) + '\n');
console.log(`OK ${partName} (<-${name}): motion=${motion} ${FRAMES} frames  viewBox ${crop.x.toFixed(0)} ${crop.y.toFixed(0)} ${crop.w.toFixed(0)}x${crop.h.toFixed(0)}  -> viewport ${viewport.width}x${viewport.height}  (drawing ~${targetHeight} px tall + ${pad.toFixed(0)} px travel per side)  tracks=${tracks.length} ${tracks[0]?.target ?? '-'} keys=${tracks[0]?.keys.length ?? 0}  reliable=${measured.reliable}`);
