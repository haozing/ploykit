import { mkdir, writeFile } from 'node:fs/promises';
import { join, sep } from 'node:path';

import type {
  ArtifactBundle,
  Diagnostic,
  NodeContext,
  NodeIntent,
} from 'semantic-node-compiler';

import { aggregateStatus, compileFailureCheck, imageFailureCheck, runCoarseChecks } from './checks.js';
import { compileNodeIntent } from './compiler.js';
import { resolveContext } from './context.js';
import { selectKeyframes, selectMotionStripFrames } from './plan.js';
import { svgToPng } from './png.js';
import { buildSheetSvg, renderFrameContent } from './svg.js';
import type {
  ArtifactSummary,
  ReviewDiagnostic,
  ReviewImages,
  ReviewInput,
  ReviewResult,
  SafeZone,
} from './types.js';

const DEFAULT_CONTACT_COLUMNS = 3;
const CONTACT_PANEL_WIDTH = 720;
const MOTION_PANEL_WIDTH = 400;

/**
 * Graded text-overflow codes (stage 0.1/0.2). Both carry exact pixel shortfalls
 * in their message/detail, which Mode A must not echo.
 */
const TEXT_OVERFLOW_CODES: ReadonlySet<string> = new Set([
  'TEXT_TRUNCATED',
  'TEXT_OVERFLOW_RECORDED',
]);

function sanitizeDiagnostics(diagnostics: readonly Diagnostic[]): ReviewDiagnostic[] {
  return diagnostics.map((item) => ({
    code: item.code,
    phase: item.phase,
    severity: item.severity,
    // The compiler's human detail can carry exact pixel shortfalls. Mode A
    // reports the fact of an overflow, never a precise measurement.
    message: TEXT_OVERFLOW_CODES.has(item.code)
      ? 'Text content exceeds the frame allocated to a text element.'
      : item.message,
  }));
}

function diagnosticCounts(diagnostics: readonly ReviewDiagnostic[]): ArtifactSummary['diagnostics'] {
  const counts = { errors: 0, warnings: 0, info: 0 };
  for (const item of diagnostics) {
    if (item.severity === 'error') counts.errors += 1;
    else if (item.severity === 'warning') counts.warnings += 1;
    else counts.info += 1;
  }
  return counts;
}

function bundleCounts(bundle: ArtifactBundle): {
  artifactCount: number;
  elementCount: number;
  relationCount: number;
  instanceCount: number;
} {
  const counts = { artifactCount: 0, elementCount: 0, relationCount: 0, instanceCount: 0 };
  const visit = (node: ArtifactBundle): void => {
    counts.artifactCount += 1;
    counts.elementCount += node.artifact.scene.elements.length;
    counts.relationCount += node.artifact.scene.relations.length;
    counts.instanceCount += node.artifact.scene.instances.length;
    for (const child of node.children) visit(child);
  };
  visit(bundle);
  return counts;
}

function artifactSummary(
  bundle: ArtifactBundle,
  context: NodeContext,
  diagnostics: readonly ReviewDiagnostic[],
): ArtifactSummary {
  const artifact = bundle.artifact;
  const counts = bundleCounts(bundle);
  return {
    nodeId: artifact.nodeId,
    viewport: `${artifact.scene.viewport.width}x${artifact.scene.viewport.height}`,
    frameRate: `${artifact.temporal.frameRate.numerator}/${artifact.temporal.frameRate.denominator}`,
    frameCount: artifact.temporal.frameCount,
    artifactCount: counts.artifactCount,
    elementCount: counts.elementCount,
    rootElementCount: artifact.scene.elements.length,
    relationCount: counts.relationCount,
    instanceCount: counts.instanceCount,
    measurement: {
      id: artifact.provenance.measurement.id,
      version: artifact.provenance.measurement.version,
    },
    events: Object.keys(artifact.boundary.events).sort(),
    style: {
      name: context.styleRef.name,
      version: artifact.provenance.styleVersion,
      background: artifact.scene.style.background,
    },
    diagnostics: diagnosticCounts(diagnostics),
  };
}

function failedArtifactSummary(
  intent: NodeIntent,
  context: NodeContext,
  diagnostics: readonly ReviewDiagnostic[],
): ArtifactSummary {
  const nodeId = typeof intent?.nodeId === 'string' ? intent.nodeId : '(invalid)';
  return {
    nodeId,
    viewport: `${context.viewport.width}x${context.viewport.height}`,
    frameRate: `${context.frameRate.numerator}/${context.frameRate.denominator}`,
    frameCount: 0,
    artifactCount: 0,
    elementCount: 0,
    rootElementCount: 0,
    relationCount: 0,
    instanceCount: 0,
    measurement: null,
    events: [],
    style: { name: context.styleRef.name, version: context.styleRef.version, background: null },
    diagnostics: diagnosticCounts(diagnostics),
  };
}

function displayPath(outDir: string, file: string): string {
  return join(outDir, file).split(sep).join('/');
}

async function persistReview(outDir: string | undefined, review: ReviewResult): Promise<boolean> {
  if (outDir === undefined) return true;
  try {
    await mkdir(outDir, { recursive: true });
    await writeFile(join(outDir, 'review.json'), `${JSON.stringify(review, null, 2)}\n`, 'utf8');
    return true;
  } catch {
    return false;
  }
}

interface RenderInput {
  bundle: ArtifactBundle;
  keyframes: readonly { label: string; frame: number }[];
  motionFrames: readonly { label: string; frame: number }[];
  columns: number;
  resolveAsset?: (assetId: string) => string | undefined;
}

/** 3 columns by default; fewer only when the sheet has fewer frames. */
export function resolveContactColumns(requested: number | undefined, frameCount: number): number {
  const available = Math.max(1, Number.isFinite(frameCount) ? Math.floor(frameCount) : 1);
  if (requested !== undefined && Number.isFinite(requested) && requested >= 1) {
    return Math.max(1, Math.min(Math.floor(requested), available));
  }
  return Math.max(1, Math.min(DEFAULT_CONTACT_COLUMNS, available));
}

interface RenderedImages {
  contactSheet: Buffer;
  motionStrip: Buffer;
}

function renderImages(input: RenderInput): RenderedImages {
  const artifact = input.bundle.artifact;
  const viewport = artifact.scene.viewport;
  const background = artifact.scene.style.background;

  const contactCells = input.keyframes.map((frame) => ({
    label: frame.label,
    frame: frame.frame,
    content: renderFrameContent(input.bundle, frame.frame, input.resolveAsset),
  }));
  const motionCells = input.motionFrames.map((frame) => ({
    label: frame.label,
    frame: frame.frame,
    content: renderFrameContent(input.bundle, frame.frame, input.resolveAsset),
  }));

  const contactSvg = buildSheetSvg({
    title: `${artifact.nodeId} · contact sheet`,
    subtitle: `${viewport.width}x${viewport.height} · ${contactCells.length} key frames`,
    cells: contactCells,
    viewport,
    background,
    columns: input.columns,
    panelWidth: CONTACT_PANEL_WIDTH,
  });
  const motionSvg = buildSheetSvg({
    title: `${artifact.nodeId} · motion strip`,
    subtitle: `${viewport.width}x${viewport.height} · ${motionCells.length} frames through the entrance`,
    cells: motionCells,
    viewport,
    background,
    columns: Math.max(1, motionCells.length),
    panelWidth: MOTION_PANEL_WIDTH,
  });

  return { contactSheet: svgToPng(contactSvg), motionStrip: svgToPng(motionSvg) };
}

/**
 * Mode A observation: compile one intent, render one contact sheet and one
 * motion strip, then answer only whether the whole piece holds together.
 */
export async function reviewIntent(input: ReviewInput): Promise<ReviewResult> {
  const context = resolveContext(input.context);
  const safeZone: SafeZone = input.safeZone ?? 'none';
  const measurement = input.measurement ?? 'resvg';
  const compiled = await compileNodeIntent(input.intent, context, input.compiler, measurement);

  if (!compiled.ok) {
    const diagnostics = sanitizeDiagnostics(
      compiled.diagnostics.length > 0 ? compiled.diagnostics : compiled.errors,
    );
    const review: ReviewResult = {
      summary: 'FAIL',
      diagnostics,
      checks: [compileFailureCheck(diagnostics.length)],
      frames: [],
      images: {},
      artifactSummary: failedArtifactSummary(input.intent, context, diagnostics),
    };
    await persistReview(input.outDir, review);
    return review;
  }

  const artifact = compiled.artifact;
  const bundle: ArtifactBundle = { artifact, children: compiled.children };
  const diagnostics = sanitizeDiagnostics(compiled.diagnostics);
  const checks = runCoarseChecks({ intent: input.intent, artifact, children: compiled.children, safeZone });
  const frames = selectKeyframes(artifact);
  const motionFrames = selectMotionStripFrames(artifact);

  let images: ReviewImages = {};
  if (input.outDir !== undefined) {
    try {
      const outDir = input.outDir;
      await mkdir(outDir, { recursive: true });
      const rendered = renderImages({
        bundle,
        keyframes: frames,
        motionFrames,
        columns: resolveContactColumns(input.columns, frames.length),
        ...(input.resolveAsset !== undefined ? { resolveAsset: input.resolveAsset } : {}),
      });
      await writeFile(join(outDir, 'contact-sheet.png'), rendered.contactSheet);
      await writeFile(join(outDir, 'motion-strip.png'), rendered.motionStrip);
      images = {
        contactSheet: displayPath(outDir, 'contact-sheet.png'),
        motionStrip: displayPath(outDir, 'motion-strip.png'),
      };
    } catch {
      checks.push(imageFailureCheck());
    }
  }

  const review: ReviewResult = {
    summary: aggregateStatus(checks),
    diagnostics,
    checks,
    frames,
    images,
    artifactSummary: artifactSummary(bundle, context, diagnostics),
  };
  if (!(await persistReview(input.outDir, review))) {
    checks.push(imageFailureCheck());
    return { ...review, summary: aggregateStatus(checks), checks };
  }
  return review;
}
