/**
 * Phase-0 raster keyframes for a ploykit IR embed.
 *
 *   npx tsx scripts/export-raster-node.mts --artifact <bundle.json> --out <dir>
 *
 * Renders the bundle's first/mid/last frames with the reference SVG backend,
 * copies them to `first.png` / `mid.png` / `last.png` and writes
 * `keyframes.json`. This proves the storage/placement pipeline only: it does
 * NOT claim continuous animation or native node consumption.
 */
import { copyFile, mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { basename, join, resolve } from 'node:path';
import { parseArgs } from 'node:util';

import { parseBundle } from '../src/artifact/snapshot.js';
import { renderToDirectory } from '../renderer/render.ts';

function main(): void {
  const { values } = parseArgs({
    options: {
      artifact: { type: 'string' },
      out: { type: 'string' },
    },
  });
  if (values.artifact === undefined || values.out === undefined) {
    throw new Error('usage: export-raster-node.mts --artifact <bundle.json> --out <dir>');
  }
  void (async () => {
    const bundlePath = resolve(values.artifact);
    const outDir = resolve(values.out);
    const bundle = parseBundle(await readFile(bundlePath, 'utf8'));
    const framesDir = join(outDir, 'frames');
    await rm(framesDir, { recursive: true, force: true });
    await mkdir(framesDir, { recursive: true });
    await renderToDirectory({ artifactPath: bundlePath, outDir: framesDir });
    const files = (await readdir(framesDir)).filter((name) => name.endsWith('.png')).sort();
    if (files.length === 0) throw new Error('renderer produced no frames');
    const frameCount = bundle.artifact.temporal.frameCount;
    const last = frameCount - 1;
    const mid = Math.floor(last / 2);
    const frameFile = (frame: number): string => {
      const padded = `frame-${String(frame).padStart(4, '0')}.png`;
      return files.includes(padded) ? padded : (files[Math.min(frame, files.length - 1)] as string);
    };
    const keyframes = [
      { key: 'first', frame: 0, file: frameFile(0), out: 'first.png' },
      { key: 'mid', frame: mid, file: frameFile(mid), out: 'mid.png' },
      { key: 'last', frame: last, file: frameFile(last), out: 'last.png' },
    ];
    for (const keyframe of keyframes) {
      await copyFile(join(framesDir, keyframe.file), join(outDir, keyframe.out));
    }
    await writeFile(join(outDir, 'keyframes.json'), `${JSON.stringify({
      nodeId: bundle.artifact.nodeId,
      frameCount,
      fps: bundle.artifact.temporal.frameRate,
      keyframes: keyframes.map(({ key, frame, out }) => ({
        key,
        frame,
        src: `video/ws-demo/nodes/${basename(bundlePath).replace(/\.(?:bundle\.)?json$/u, '')}/${out}`,
      })),
      mode: 'raster-static-only',
    }, null, 2)}\n`, 'utf8');
    await rm(framesDir, { recursive: true, force: true });
    console.log(JSON.stringify({ outDir, frames: files.length, keyframes: keyframes.map((item) => item.frame) }, null, 2));
  })().catch((error: unknown) => {
    console.error(error instanceof Error ? error.message : String(error));
    process.exitCode = 1;
  });
}

main();
