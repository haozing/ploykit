/**
 * Author-time component compiler CLI (remediation plan Task 5).
 *
 *   npx tsx scripts/compile-component.mts \
 *     --source <component-source.json> --style <style-profile.json> \
 *     --viewport 1080x1920 --fps 30 --asset-dir <dir> --out <dir>
 *
 * This is the process the Go adapter runs (TOVIDEO_COMPILER_PATH ×
 * TOVIDEO_COMPILER_SCRIPT, exec.CommandContext — never a shell string).
 * Compilation happens ONLY at author/variant time; renders consume stored
 * artifacts and never invoke this process (plan Global Constraints).
 *
 * Success writes five files into --out and exits 0:
 *
 *   source.json   the RAW ComponentSource (byte copy of the input file) —
 *                 the variant stays recompilable from its source
 *   manifest.json the NodePackage v9 manifest (consumer reference-svg-v9@1)
 *   bundle.json   the semantic bundle (ArtifactBundle, canonical bytes)
 *   assets.json   the compiled asset inventory (ids/mimes/hashes + fonts)
 *   review.json   the compile verdict: identity hashes, keys, events,
 *                 degraded list — the Task 15 review gate consumes this
 *
 * Failures print ONE structured JSON line to stderr and exit non-zero:
 *   2 USAGE_INVALID / SOURCE_INVALID / STYLE_* / DEFINITION_NOT_REGISTERED /
 *     ALGORITHM_SET_UNKNOWN / LANE_UNSUPPORTED (native → Task 10)
 *   3 CAPABILITY_UNSUPPORTED (video-frame-sampling / video-playback)
 *   1 COMPILE_FAILED / FREE_SCENE_REJECTED
 * On a compile verdict failure (anything after the inputs parsed) review.json
 * (status=rejected, with reasons) is still written — durable rejection
 * evidence for the Task 15 gate — but NEVER a package: manifest/bundle/
 * assets are removed so a failed compile cannot leave a half artifact set.
 */
import { copyFile, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import { parseArgs } from 'node:util';

import {
  ComponentSourceError,
  compileComponent,
  type ComponentReview,
} from './lib/component-source.js';

const USAGE = 'usage: compile-component.mts --source <file> --style <file> --viewport <WxH> --fps <n> --asset-dir <dir> --out <dir>';

const PACKAGE_FILES = ['manifest.json', 'bundle.json', 'assets.json'] as const;

interface Failure {
  code: string;
  message: string;
  exitCode: number;
  detail?: Record<string, unknown>;
}

function failureOf(error: unknown): Failure {
  if (error instanceof ComponentSourceError) {
    switch (error.code) {
      case 'CAPABILITY_UNSUPPORTED':
        return { code: error.code, message: error.message, exitCode: 3, detail: error.detail };
      case 'LANE_UNSUPPORTED':
      case 'DEFINITION_NOT_REGISTERED':
      case 'ALGORITHM_SET_UNKNOWN':
      case 'USAGE_INVALID':
      case 'SOURCE_INVALID':
      case 'STYLE_INVALID':
      case 'STYLE_UNHASHABLE':
        return { code: error.code, message: error.message, exitCode: 2, detail: error.detail };
      default:
        return { code: error.code, message: error.message, exitCode: 1, detail: error.detail };
    }
  }
  return {
    code: 'COMPILE_FAILED',
    message: error instanceof Error ? error.message : String(error),
    exitCode: 1,
  };
}

function parseViewport(raw: string): { width: number; height: number } {
  const match = /^(?<width>\d+(?:\.\d+)?)x(?<height>\d+(?:\.\d+)?)$/u.exec(raw);
  const width = Number(match?.groups?.width);
  const height = Number(match?.groups?.height);
  if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) {
    throw new ComponentSourceError(
      'USAGE_INVALID',
      `--viewport must be <WxH> of positive numbers, received ${JSON.stringify(raw)}`,
    );
  }
  return { width, height };
}

function rejectedReview(sourcePath: string, failure: Failure): ComponentReview & { reasons: Array<Record<string, unknown>>; failure: Record<string, unknown> } {
  return {
    reviewVersion: '1',
    status: 'rejected',
    artifactKind: 'node-bundle',
    consumerProfile: '',
    sourceHash: '',
    variantHash: '',
    styleHash: '',
    definitionRef: '',
    nodeId: '',
    viewport: { width: 0, height: 0 },
    fps: 0,
    degraded: [],
    failure: { code: failure.code, message: failure.message, ...(failure.detail ?? {}) },
    reasons: [{ code: failure.code, message: failure.message, ...(failure.detail ?? {}) }],
    // sourcePath is diagnostics-only context for the authoring layer.
    sourcePath,
  } as ComponentReview & { reasons: Array<Record<string, unknown>>; failure: Record<string, unknown>; sourcePath: string };
}

async function main(): Promise<void> {
  const { values } = parseArgs({
    options: {
      source: { type: 'string' },
      style: { type: 'string' },
      viewport: { type: 'string' },
      fps: { type: 'string' },
      'asset-dir': { type: 'string' },
      out: { type: 'string' },
      background: { type: 'string' },
    },
  });
  if (values.source === undefined || values.style === undefined || values.viewport === undefined
    || values.fps === undefined || values.out === undefined) {
    throw new ComponentSourceError('USAGE_INVALID', USAGE);
  }
  const fps = Number(values.fps);
  if (!Number.isInteger(fps) || fps <= 0) {
    throw new ComponentSourceError('USAGE_INVALID', `--fps must be a positive integer, received ${JSON.stringify(values.fps)}`);
  }
  if (values.background !== undefined && values.background !== 'page' && values.background !== 'transparent') {
    throw new ComponentSourceError('USAGE_INVALID', `--background must be page or transparent, received ${JSON.stringify(values.background)}`);
  }
  const viewport = parseViewport(values.viewport);

  const sourcePath = resolve(values.source);
  const sourceBytes = await readFile(sourcePath, 'utf8');
  const styleBytes = await readFile(resolve(values.style), 'utf8');
  let source: unknown;
  let style: unknown;
  try {
    source = JSON.parse(sourceBytes);
  } catch (error) {
    throw new ComponentSourceError('SOURCE_INVALID', `--source is not valid JSON: ${error instanceof Error ? error.message : String(error)}`);
  }
  try {
    style = JSON.parse(styleBytes);
  } catch (error) {
    throw new ComponentSourceError('STYLE_INVALID', `--style is not valid JSON: ${error instanceof Error ? error.message : String(error)}`);
  }

  const outDir = resolve(values.out);
  await mkdir(outDir, { recursive: true });
  // The RAW source is copied before anything else: whatever the verdict is,
  // the authoring layer keeps the recompilable source bytes.
  await copyFile(sourcePath, join(outDir, 'source.json'));

  try {
    const compiled = await compileComponent(source, style, viewport, fps, {
      ...(values['asset-dir'] !== undefined ? { assetDir: values['asset-dir'] } : {}),
      ...(values.background !== undefined ? { background: values.background as 'page' | 'transparent' } : {}),
    });
    await writeFile(join(outDir, 'manifest.json'), compiled.manifestText, 'utf8');
    await writeFile(join(outDir, 'bundle.json'), compiled.bundleText, 'utf8');
    await writeFile(join(outDir, 'assets.json'), compiled.assetsText, 'utf8');
    // Task 15: the compile verdict is the IDENTITY/KEYS half of the review.
    // Visual evidence (contact-sheet / motion-strip) is collected by the Go
    // host's snapshot lane (adapters/review) — the compile-time CLI has no
    // browser; review.json names the deferral explicitly so no consumer
    // mistakes this file for the full visual verdict.
    const reviewWithEvidenceLane = JSON.stringify({
      ...JSON.parse(compiled.reviewText),
      visualEvidence: 'deferred-to-host',
    }, null, 2) + '\n';
    await writeFile(join(outDir, 'review.json'), reviewWithEvidenceLane, 'utf8');
    process.stdout.write(`${JSON.stringify({
      sourceHash: compiled.sourceHash,
      variantHash: compiled.variantHash,
      bundleHash: compiled.bundleHash,
      bundleBytesSha256: compiled.bundleBytesSha256,
      nodeId: compiled.manifest.nodeId,
      frameCount: compiled.manifest.frameCount,
      events: Object.keys(compiled.events),
      degraded: compiled.degraded,
      manifestKey: compiled.manifest.manifestKey,
      bundleKey: compiled.manifest.bundleKey,
    }, null, 2)}\n`);
  } catch (error) {
    const failure = failureOf(error);
    // Durable rejection evidence for the review gate; never a package.
    for (const name of PACKAGE_FILES) {
      await rm(join(outDir, name), { force: true });
    }
    await writeFile(join(outDir, 'review.json'), `${JSON.stringify(rejectedReview(sourcePath, failure), null, 2)}\n`, 'utf8');
    process.stderr.write(`${JSON.stringify({ error: { code: failure.code, message: failure.message, ...(failure.detail ?? {}) } }, null, 2)}\n`);
    process.exitCode = failure.exitCode;
  }
}

main().catch((error: unknown) => {
  const failure = failureOf(error);
  process.stderr.write(`${JSON.stringify({ error: { code: failure.code, message: failure.message } }, null, 2)}\n`);
  process.exitCode = failure.exitCode;
});
