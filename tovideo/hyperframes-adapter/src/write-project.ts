import { copyFile, mkdir, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join, resolve } from 'node:path';

import type { Diagnostic } from 'semantic-node-compiler';
import type { VideoArtifact } from 'video-composer';
import { validateVideoArtifact } from 'video-composer';

import type { ProjectAssetResolver } from './assets.js';
import { ensureProjectDirs, materializeAssets } from './assets.js';
import { captionsHtml, captionDomId, type CaptionBand } from './captions-html.js';
import { renderRootHtml } from './root-html.js';
import { renderSceneTemplate, violationMapEntries } from './scene-html.js';
import { buildSceneTimelineScript } from './scene-motion.js';
import { transitionOverlapAnnotations } from './transition-overlap.js';

export interface HoldDeclaration {
  /** Scene whose stillness (or one element's) is deliberate. */
  sceneId: string;
  /** Omit for a scene-level hold (the composition root carries `data-hold`). */
  elementId?: string;
}

export interface WriteHyperFramesProjectInput {
  video: VideoArtifact;
  outDir: string;
  assets: ProjectAssetResolver;
  /** Optional safe-band caption placement (plan Task 6); omit for the baseline. */
  captionBand?: CaptionBand;
  /** Explicit "this stillness is deliberate" declarations (plan Task 8). */
  holds?: ReadonlyArray<HoldDeclaration>;
}

export interface WriteHyperFramesProjectOutput {
  projectDir: string;
  frameCount: number;
  diagnostics: Diagnostic[];
}

function fileSafe(id: string): string {
  const safe = id.replace(/[^A-Za-z0-9._-]/gu, '_');
  if (safe.length === 0 || safe === '.' || safe === '..') {
    throw new Error(`Scene id "${id}" cannot be used as a file name.`);
  }
  return safe;
}

const SUPPORTED_CAPABILITIES = new Set([
  'rect',
  'ellipse',
  'text',
  'image',
  'svg-path',
  'text-metrics',
  'rough-path',
  'stroke-draw',
  'video-frame-sampling',
  'video-playback',
  'affine-transform',
]);

function assertSupportedCapabilities(video: VideoArtifact): void {
  const missing = new Set<string>();
  const visit = (bundle: VideoArtifact['scenes'][number]['bundle']): void => {
    for (const capability of bundle.artifact.requirements) {
      if (!SUPPORTED_CAPABILITIES.has(capability)) missing.add(capability);
    }
    for (const child of bundle.children) visit(child);
  };
  for (const scene of video.scenes) visit(scene.bundle);
  if (missing.size > 0) {
    throw new Error(
      `Video Artifact requires capabilities this adapter cannot render: ${[...missing].sort().join(', ')}.`,
    );
  }
}

async function writeGsapBundle(outDir: string): Promise<void> {
  // HyperFrames' lint recognises the official GSAP UMD banner and blanks the
  // library before scanning for non-deterministic code. A custom esbuild
  // bundle hides that banner, so copy the installed distribution instead.
  const require = createRequire(import.meta.url);
  const gsapDist = require.resolve('gsap/dist/gsap.min.js');
  await copyFile(gsapDist, join(outDir, 'assets', 'gsap.js'));
}

export async function writeHyperFramesProject(
  input: WriteHyperFramesProjectInput,
): Promise<WriteHyperFramesProjectOutput> {
  const errors = validateVideoArtifact(input.video).filter((item) => item.severity === 'error');
  if (errors.length > 0) {
    throw new Error(`VideoArtifact is invalid: ${errors.map((item) => `${item.code}@${item.path}`).join(', ')}`);
  }
  assertSupportedCapabilities(input.video);
  const outDir = resolve(input.outDir);
  await mkdir(outDir, { recursive: true });
  // Remove only generated project files; leave .hyperframes metadata and
  // user-authored files alone.
  await rm(join(outDir, 'compositions'), { recursive: true, force: true });
  await rm(join(outDir, 'assets'), { recursive: true, force: true });
  await rm(join(outDir, 'index.html'), { force: true });
  await rm(join(outDir, 'project-manifest.json'), { force: true });
  await rm(join(outDir, 'violation-map.json'), { force: true });
  await ensureProjectDirs(outDir);
  const assetPaths = await materializeAssets(input.video.assets, outDir, input.assets);
  await writeGsapBundle(outDir);

  const fps = input.video.frameRate.numerator / input.video.frameRate.denominator;
  // Transition co-location annotations (plan Task 7): same-position text in
  // two adjacent scenes legitimately overlaps during the crossfade.
  const overlap = transitionOverlapAnnotations(input.video);
  const holdEntries = input.holds ?? [];
  const manifestScenes: Array<{
    id: string;
    file: string;
    window: { start: number; end: number };
    frames: number;
  }> = [];
  for (const scene of input.video.scenes) {
    const safe = fileSafe(scene.id);
    const frames = scene.bundle.artifact.temporal.frameCount;
    const sceneMap = violationMapEntries(scene.bundle, scene.id);
    const sceneHold = holdEntries.some((hold) => hold.sceneId === scene.id && hold.elementId === undefined);
    const holdIds = new Set(
      holdEntries
        .filter((hold) => hold.sceneId === scene.id && hold.elementId !== undefined)
        .map((hold) => sceneMap.find((entry) => entry.kind === 'element' && entry.ref === hold.elementId)?.domId)
        .filter((domId): domId is string => domId !== undefined),
    );
    const script = buildSceneTimelineScript({
      sceneId: scene.id,
      bundle: scene.bundle,
      fps,
      frameCount: frames,
    });
    const allowOverlapIds = overlap.byScene.get(scene.id);
    const html = renderSceneTemplate({
      videoId: input.video.videoId,
      sceneId: scene.id,
      bundle: scene.bundle,
      frameCount: frames,
      fps,
      assets: assetPaths,
      ...(allowOverlapIds !== undefined ? { allowOverlapIds } : {}),
      ...(sceneHold ? { sceneHold: true } : {}),
      ...(holdIds.size > 0 ? { holdIds } : {}),
    }, script);
    await writeFile(join(outDir, 'compositions', `${safe}.html`), html, 'utf8');
    manifestScenes.push({ id: scene.id, file: `compositions/${safe}.html`, window: scene.window, frames });
  }

  const captions = captionsHtml({
    captions: input.video.captions,
    fps,
    viewport: input.video.viewport,
    ...(input.captionBand !== undefined ? { captionBand: input.captionBand } : {}),
  });
  const root = renderRootHtml({
    video: input.video,
    assets: assetPaths,
    captions,
    fps,
  });
  await writeFile(join(outDir, 'index.html'), root, 'utf8');

  // Violation map (plan Task 2): every DOM id a HyperFrames finding may
  // reference, joined back to its semantic reference. Scene-level findings
  // (e.g. dead stretches on `[data-composition-id]`) resolve through `scenes`.
  const violationEntries = [
    ...input.video.scenes.flatMap((scene) => violationMapEntries(scene.bundle, scene.id)),
    ...input.video.captions.map((cue) => ({
      domId: captionDomId(cue.id),
      kind: 'caption' as const,
      ref: cue.id,
      sceneId: null,
    })),
  ];
  await writeFile(join(outDir, 'violation-map.json'), JSON.stringify({
    formatVersion: 'hyperframes-violation-map@1',
    videoId: input.video.videoId,
    scenes: Object.fromEntries(input.video.scenes.map((scene) => [
      scene.id,
      { composition: `compositions/${fileSafe(scene.id)}.html`, domId: scene.id },
    ])),
    entries: Object.fromEntries(violationEntries.map((entry) => [
      entry.domId,
      { kind: entry.kind, ref: entry.ref, sceneId: entry.sceneId },
    ])),
    transitionOverlap: overlap.annotations,
    holds: holdEntries,
  }, null, 2), 'utf8');

  await writeFile(join(outDir, 'project-manifest.json'), JSON.stringify({
    videoId: input.video.videoId,
    protocolVersion: input.video.protocolVersion,
    viewport: input.video.viewport,
    frameRate: input.video.frameRate,
    frameCount: input.video.frameCount,
    fps,
    scenes: manifestScenes,
    captions: input.video.captions,
    transitions: input.video.transitions.map((transition) => ({
      id: transition.id,
      preset: transition.preset,
      version: transition.version,
      from: transition.from,
      to: transition.to,
      window: transition.window,
      tracks: transition.motion.tracks.length,
    })),
    audio: input.video.audio,
    assets: input.video.assets.map((asset) => ({
      ...asset,
      path: assetPaths[asset.assetId] ?? null,
    })),
    provenance: input.video.provenance,
    diagnostics: input.video.diagnostics,
  }, null, 2), 'utf8');

  return { projectDir: outDir, frameCount: input.video.frameCount, diagnostics: input.video.diagnostics };
}
