import { copyFile, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join, parse, resolve } from 'node:path';

import type { Diagnostic } from 'semantic-node-compiler';
import type { VideoArtifact } from 'video-composer';
import { validateVideoArtifact } from 'video-composer';

import type { ProjectAssetResolver } from './assets.js';
import { ensureProjectDirs, materializeAssets } from './assets.js';
import { captionsHtml, captionDomId, type CaptionBand } from './captions-html.js';
import { renderRootHtml } from './root-html.js';
import { sceneCompositionFile, sceneCompositionPath } from './scene-file.js';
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

const MANIFEST_FORMAT = 'hyperframes-project-manifest@1';

interface PreviousManifest {
  scenes?: Array<{ file?: unknown }>;
  assets?: Array<{ path?: unknown }>;
}

async function prepareOutputDirectory(outDir: string, rawOutDir: string): Promise<void> {
  if (typeof rawOutDir !== 'string' || rawOutDir.trim().length === 0) {
    throw new Error('outDir must be a non-empty directory path.');
  }
  if (outDir === parse(outDir).root || outDir === resolve(process.cwd())) {
    throw new Error(`Refusing to use "${outDir}" as a generated project directory.`);
  }
  await mkdir(outDir, { recursive: true });
  const entries = await readdir(outDir);
  if (entries.length === 0) return;

  const manifestText = await readFile(join(outDir, 'project-manifest.json'), 'utf8').catch(() => undefined);
  if (manifestText === undefined) {
    throw new Error(
      `Refusing to overwrite non-empty directory "${outDir}" without a project-manifest.json written by this adapter.`,
    );
  }
  let previous: PreviousManifest;
  try {
    previous = JSON.parse(manifestText) as PreviousManifest;
  } catch {
    throw new Error(`Refusing to overwrite "${outDir}": project-manifest.json is not valid JSON.`);
  }
  // Remove only files recorded in the previous manifest, plus the fixed
  // generated entry points; user-authored files stay untouched.
  for (const scene of previous.scenes ?? []) {
    if (typeof scene.file === 'string' && scene.file.startsWith('compositions/') && !scene.file.includes('..')) {
      await rm(join(outDir, scene.file), { force: true });
    }
  }
  for (const asset of previous.assets ?? []) {
    if (typeof asset.path === 'string' && asset.path.startsWith('assets/') && !asset.path.includes('..')) {
      await rm(join(outDir, asset.path), { force: true });
    }
  }
  for (const fixed of ['assets/gsap.js', 'index.html', 'project-manifest.json', 'violation-map.json']) {
    await rm(join(outDir, fixed), { force: true });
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
  // Resolve every scene id to its composition file before touching the output
  // directory. Distinct ids must never share a name, including on
  // case-insensitive filesystems where "Scene" and "scene" are the same file.
  const sceneFiles = new Map<string, { file: string; path: string }>();
  const claimedFileNames = new Map<string, string>();
  for (const scene of input.video.scenes) {
    const file = sceneCompositionFile(scene.id);
    const claimKey = file.toLowerCase();
    const claimedBy = claimedFileNames.get(claimKey);
    if (claimedBy !== undefined) {
      throw new Error(
        `Scene ids "${claimedBy}" and "${scene.id}" both map to composition file "${file}".`,
      );
    }
    claimedFileNames.set(claimKey, scene.id);
    sceneFiles.set(scene.id, { file, path: sceneCompositionPath(scene.id) });
  }
  const outDir = resolve(input.outDir);
  await prepareOutputDirectory(outDir, input.outDir);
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
    const sceneFile = sceneFiles.get(scene.id);
    if (sceneFile === undefined) throw new Error(`Scene "${scene.id}" has no composition file.`);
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
    await writeFile(join(outDir, 'compositions', sceneFile.file), html, 'utf8');
    manifestScenes.push({ id: scene.id, file: sceneFile.path, window: scene.window, frames });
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
    sceneFiles: new Map(
      [...sceneFiles].map(([id, entry]) => [id, entry.path] as const),
    ),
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
      {
        composition: sceneFiles.get(scene.id)?.path ?? sceneCompositionPath(scene.id),
        domId: scene.id,
      },
    ])),
    entries: Object.fromEntries(violationEntries.map((entry) => [
      entry.domId,
      { kind: entry.kind, ref: entry.ref, sceneId: entry.sceneId },
    ])),
    transitionOverlap: overlap.annotations,
    holds: holdEntries,
  }, null, 2), 'utf8');

  await writeFile(join(outDir, 'project-manifest.json'), JSON.stringify({
    formatVersion: MANIFEST_FORMAT,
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
