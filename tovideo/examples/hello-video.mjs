// Hello video: the whole pipeline in one file, with NO external engine.
//
//   node examples/hello-video.mjs [outDir]
//
// What it proves: this repository can author, compile, adapt and RENDER a real
// video by itself — the compiler and the reference host here are enough; no
// other repository is involved. (film-01 renders through an external Go host;
// this example is the one that runs with nothing but `npm install`.)
//
// The chain:
//   VideoIntent ──(video-composer)──> VideoArtifact
//               ──(hyperframes-adapter)──> HyperFrames HTML project
//               ──(hyperframes render)──> out/hello.mp4
import { mkdirSync, rmSync, existsSync, statSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { createTestVideoCompiler } from 'video-composer/testing';
import { writeHyperFramesProject } from 'hyperframes-adapter';

const HERE = dirname(fileURLToPath(import.meta.url));
const outDir = resolve(process.argv[2] ?? joinTemp(), 'hello-video');
function joinTemp() {
  return resolve(HERE, 'out');
}

const viewport = { width: 960, height: 540 };
const fps = { numerator: 30, denominator: 1 };

// ---- 1. author + compile: one scene, one handwritten title -----------------
const compiler = createTestVideoCompiler();
const result = await compiler.compile(
  {
    specVersion: '1',
    videoId: 'hello',
    scenes: [
      {
        id: 'intro',
        node: {
          specVersion: '5',
          nodeId: 'intro',
          children: [{ id: 'title', type: 'text', text: 'Hello, tovideo', textStyle: 'title' }],
          timeline: { end: 30 },
        },
      },
    ],
  },
  { viewport, frameRate: fps, styleRef: { name: 'default', version: '1' }, algorithmSetVersion: 'studio-default@4', seed: 42 },
);
if (!result.ok) {
  console.error(`compile failed: ${JSON.stringify(result.errors)}`);
  process.exit(1);
}
console.log(`compiled: ${result.artifact.scenes.length} scene(s), ${result.artifact.frameCount} frames`);

// ---- 2. adapt: VideoArtifact -> a HyperFrames HTML project -----------------
rmSync(outDir, { recursive: true, force: true });
mkdirSync(outDir, { recursive: true });
const project = await writeHyperFramesProject({
  video: result.artifact,
  outDir,
  // No assets in this video, so nothing is ever asked of the resolver.
  assets: { materialize: async () => ({ relativePath: 'assets/none' }) },
});
console.log(`project: ${project.projectDir} (${project.frameCount} frames)`);

// ---- 3. render: the HTML project -> a real mp4 ------------------------------
const render = spawnSync('npx', ['hyperframes', 'render', project.projectDir, '--output', resolve(outDir, 'hello.mp4'), '--fps', '30'], {
  shell: process.platform === 'win32',
  encoding: 'utf8',
  maxBuffer: 1 << 26,
});
const tail = (render.stdout + render.stderr).trim().split('\n').slice(-6).join('\n');
if (render.status !== 0) {
  console.error(`hyperframes render failed (exit ${render.status}):\n${tail}`);
  process.exit(1);
}
const mp4 = resolve(outDir, 'hello.mp4');
if (!existsSync(mp4) || statSync(mp4).size === 0) {
  console.error(`render reported success but ${mp4} is missing or empty\n${tail}`);
  process.exit(1);
}
console.log(`rendered: ${mp4} (${statSync(mp4).size} bytes)`);
console.log('standalone pipeline: author -> compile -> adapt -> render, all inside this repository.');
