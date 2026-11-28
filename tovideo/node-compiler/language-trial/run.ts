/**
 * Semantic-language trial: compile three realistic scenes written without
 * `free`, `frame`, `path` or numeric sizes, render three frames each, and
 * report where the current vocabulary forces an escape hatch or produces an
 * unintended layout.
 */

import { mkdir, writeFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { createNodeCompiler } from '../dist/index.js';
import { createFakeAssetProvider } from '../dist/testing.js';
import { createResvgMeasurementProvider } from '../renderer/measurement.js';
import { rasterizeSvg } from '../renderer/raster.js';
import { renderBundleToSvg } from '../renderer/svg.js';
import { TRIAL_SCENES, type TrialScene } from './scenes.js';

const here = dirname(fileURLToPath(import.meta.url));

const CONTEXT = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: 'default', version: '1' },
  algorithmSetVersion: 'studio-default@4',
  seed: 42,
};

interface EscapeUsage {
  freeLayouts: number;
  frames: number;
  paths: number;
  numericSizes: number;
  numericSpacing: number;
  numericStyle: number;
  placements: number;
  withinPlacements: number;
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function analyze(value: unknown, key = ''): EscapeUsage {
  const usage: EscapeUsage = {
    freeLayouts: 0,
    frames: 0,
    paths: 0,
    numericSizes: 0,
    numericSpacing: 0,
    numericStyle: 0,
    placements: 0,
    withinPlacements: 0,
  };
  const visit = (node: unknown, parentKey: string): void => {
    if (Array.isArray(node)) {
      for (const item of node) visit(item, parentKey);
      return;
    }
    if (!isObject(node)) return;

    if (parentKey === 'layout' && node.mode === 'free') usage.freeLayouts += 1;
    if (node.type === 'path') usage.paths += 1;
    if ('frame' in node) usage.frames += 1;
    if ('place' in node) {
      usage.placements += 1;
      if (isObject(node.place) && 'within' in node.place) usage.withinPlacements += 1;
    }

    for (const [childKey, child] of Object.entries(node)) {
      if (childKey === 'size') {
        if (typeof child === 'number') usage.numericSizes += 1;
        if (isObject(child)) {
          for (const axis of ['width', 'height'] as const) {
            if (typeof child[axis] === 'number') usage.numericSizes += 1;
          }
        }
      }
      if ((childKey === 'gap' || childKey === 'padding' || childKey === 'inset') && typeof child === 'number') {
        usage.numericSpacing += 1;
      }
      if ((childKey === 'radius' || childKey === 'strokeWidth') && typeof child === 'number') {
        usage.numericStyle += 1;
      }
      visit(child, childKey);
    }
  };
  visit(value, key);
  return usage;
}

interface RenderedFrame {
  frame: number;
  file: string;
  bytes: number;
}

interface SceneResult {
  id: string;
  title: string;
  intendedLayout: string;
  expectedGaps: string[];
  ok: boolean;
  compileMs: number;
  errors: Array<{ code: string; path: string; message: string }>;
  warnings: Array<{ code: string; path: string; message: string }>;
  info: Array<{ code: string; path: string; message: string; detail?: string }>;
  /** MeasurementProvider calls this scene needed (1 = no layout refinement). */
  measurementCalls: number;
  usage: EscapeUsage;
  artifact?: {
    protocolVersion: string;
    frameCount: number;
    elements: number;
    relations: number;
    instances: number;
    requirements: string[];
    background: string;
    measurement: { id: string; version: string; fontFingerprint: string };
  };
  textLayoutIssues: Array<{ id: string; lineWidth: number; frameWidth: number; lines: number; frameHeight: number; textHeight: number }>;
  renders: RenderedFrame[];
}

async function main(): Promise<void> {
  const outRoot = resolve(here, 'out');
  await mkdir(outRoot, { recursive: true });

  const provider = createResvgMeasurementProvider();
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: provider,
    },
  });

  const results: SceneResult[] = [];

  for (const scene of TRIAL_SCENES as TrialScene[]) {
    const usage = analyze(scene.intent);
    const callsBefore = provider.calls;
    const started = Date.now();
    const result = await compiler.compile(scene.intent, CONTEXT);
    const compileMs = Date.now() - started;

    const record: SceneResult = {
      id: scene.id,
      title: scene.title,
      intendedLayout: scene.intendedLayout,
      expectedGaps: scene.expectedGaps,
      ok: result.ok,
      compileMs,
      errors: result.ok ? [] : result.errors.map((item) => ({ code: item.code, path: item.path, message: item.message })),
      warnings: result.diagnostics
        .filter((item) => item.severity === 'warning')
        .map((item) => ({ code: item.code, path: item.path, message: item.message })),
      info: result.diagnostics
        .filter((item) => item.severity === 'info')
        .map((item) => ({
          code: item.code,
          path: item.path,
          message: item.message,
          ...(item.detail !== undefined ? { detail: item.detail } : {}),
        })),
      measurementCalls: provider.calls - callsBefore,
      usage,
      textLayoutIssues: [],
      renders: [],
    };

    if (result.ok) {
      const artifact = result.artifact;
      record.artifact = {
        protocolVersion: artifact.protocolVersion,
        frameCount: artifact.temporal.frameCount,
        elements: artifact.scene.elements.length,
        relations: artifact.scene.relations.length,
        instances: artifact.scene.instances.length,
        requirements: [...artifact.requirements],
        background: artifact.scene.style.background,
        measurement: { ...artifact.provenance.measurement },
      };

      for (const element of artifact.scene.elements) {
        if (element.content?.type !== 'text') continue;
        const lineWidth = Math.max(0, ...element.content.lines.map((line) => line.width));
        const textHeight = element.content.lines.length * element.content.fontSize * element.content.lineHeight;
        if (lineWidth > element.frame.width + 1 || textHeight > element.frame.height + 1) {
          record.textLayoutIssues.push({
            id: element.id,
            lineWidth,
            frameWidth: element.frame.width,
            lines: element.content.lines.length,
            frameHeight: element.frame.height,
            textHeight,
          });
        }
      }

      const bundle = { artifact, children: result.children };
      const frames = [0, Math.floor((artifact.temporal.frameCount - 1) / 2), artifact.temporal.frameCount - 1];
      const sceneDir = resolve(outRoot, scene.id);
      await mkdir(sceneDir, { recursive: true });
      for (const frame of frames) {
        const svg = renderBundleToSvg(bundle, frame);
        const raster = rasterizeSvg(svg);
        const file = resolve(sceneDir, `frame-${String(frame).padStart(4, '0')}.png`);
        await writeFile(file, raster.png);
        record.renders.push({ frame, file, bytes: raster.png.length });
      }
    }

    results.push(record);
  }

  const report = {
    generatedAt: new Date().toISOString(),
    identity: provider.identity(),
    context: CONTEXT,
    scenes: results,
  };
  await writeFile(resolve(outRoot, 'report.json'), `${JSON.stringify(report, null, 2)}\n`, 'utf8');

  console.log(`measurement: ${provider.identity().id}@${provider.identity().version}`);
  console.log('');
  for (const scene of results) {
    console.log(`[${scene.id}] ok=${scene.ok} compile=${scene.compileMs}ms`);
    console.log(`  ${scene.title}`);
    console.log(`  intended: ${scene.intendedLayout}`);
    if (scene.artifact !== undefined) {
      console.log(`  artifact: ${scene.artifact.elements} elements, ${scene.artifact.relations} relations, ${scene.artifact.frameCount} frames`);
    }
    console.log(`  escapes: free=${scene.usage.freeLayouts} frame=${scene.usage.frames} path=${scene.usage.paths} numericSize=${scene.usage.numericSizes} numericSpacing=${scene.usage.numericSpacing} numericStyle=${scene.usage.numericStyle} place=${scene.usage.placements} within=${scene.usage.withinPlacements}`);
    if (scene.errors.length > 0) {
      for (const error of scene.errors) console.log(`  ERROR ${error.code} ${error.path}: ${error.message}`);
    }
    if (scene.warnings.length > 0) {
      for (const warning of scene.warnings) console.log(`  WARN ${warning.code} ${warning.path}: ${warning.message}`);
    }
    if (scene.info.length > 0) {
      for (const info of scene.info) console.log(`  INFO ${info.code} ${info.path}: ${info.message}${info.detail !== undefined ? ` (${info.detail})` : ''}`);
    }
    console.log(`  measurement calls: ${scene.measurementCalls}`);
    for (const issue of scene.textLayoutIssues) {
      console.log(`  TEXT-LAYOUT ${issue.id}: line=${issue.lineWidth} frameW=${issue.frameWidth} textH=${issue.textHeight} frameH=${issue.frameHeight}`);
    }
    for (const render of scene.renders) console.log(`  render frame ${render.frame}: ${render.file}`);
    console.log('');
  }
  console.log(`report: ${resolve(outRoot, 'report.json')}`);
}

await main();
