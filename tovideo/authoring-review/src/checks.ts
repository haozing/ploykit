import { parseMotionTarget } from 'semantic-node-compiler';
import type {
  ArtifactBundle,
  ChildIntent,
  NodeArtifact,
  NodeIntent,
  ResolvedElement,
  SpatialFrame,
  TemporalWindow,
} from 'semantic-node-compiler';

import { contrastRatio, minimumContrast, parseColor } from './color.js';
import type { ReviewCheck, ReviewStatus, SafeZone } from './types.js';

export interface CoarseCheckInput {
  intent: NodeIntent;
  artifact: NodeArtifact;
  /** Recursive child bundles; checks must cover them, not only the root. */
  children?: readonly ArtifactBundle[];
  safeZone: SafeZone;
}

const OVERFLOW_TOLERANCE = 1;
const OVERLAP_TOLERANCE = 1;
const IMPORTANT_TEXT_ROLES = new Set(['title', 'label', 'data']);

/**
 * Text overflow grading (node-compiler stage 0.1/0.2). `TEXT_TRUNCATED` is
 * fatal — the compiler withholds the artifact, so Mode A normally sees it as a
 * compile failure. `TEXT_OVERFLOW_RECORDED` is the ledger entry for spill that
 * does not cut glyphs (an unfoldable character, or trimming line leading
 * only): Mode A reports the count but never fails on it.
 */
const TEXT_TRUNCATED_CODE = 'TEXT_TRUNCATED';
const RECORDED_OVERFLOW_CODE = 'TEXT_OVERFLOW_RECORDED';

function flattenArtifacts(
  root: NodeArtifact,
  children: readonly ArtifactBundle[] = [],
): NodeArtifact[] {
  const artifacts = [root];
  for (const child of children) artifacts.push(...flattenArtifacts(child.artifact, child.children));
  return artifacts;
}

function qualified(artifact: NodeArtifact, id: string): string {
  return `${artifact.nodeId}/${id}`;
}

function textElements(artifact: NodeArtifact): ResolvedElement[] {
  return artifact.scene.elements.filter((element) => element.content?.type === 'text');
}

function formatIds(ids: readonly string[], limit = 3): string {
  const unique = [...new Set(ids)];
  const shown = unique.slice(0, limit).join(', ');
  return unique.length > limit ? `${shown} (+${unique.length - limit} more)` : shown;
}

function overflowCheck(artifacts: readonly NodeArtifact[]): ReviewCheck {
  const offenders: string[] = [];
  const truncated: string[] = [];
  const recorded: string[] = [];
  let severe = false;

  for (const artifact of artifacts) {
    for (const item of artifact.diagnostics) {
      if (item.code !== TEXT_TRUNCATED_CODE && item.code !== RECORDED_OVERFLOW_CODE) continue;
      const label = qualified(artifact, typeof item.ref === 'string' ? item.ref : 'a text element');
      if (item.code === TEXT_TRUNCATED_CODE) truncated.push(label);
      else recorded.push(label);
    }
    for (const element of textElements(artifact)) {
      const content = element.content;
      if (content?.type !== 'text') continue;
      const contentWidth = content.lines.reduce((widest, line) => Math.max(widest, line.width), 0);
      const blockHeight = content.lines.length * content.fontSize * content.lineHeight;
      const widthOverflow = contentWidth - element.frame.width;
      const heightOverflow = blockHeight - element.frame.height;
      if (widthOverflow <= OVERFLOW_TOLERANCE && heightOverflow <= OVERFLOW_TOLERANCE) continue;
      offenders.push(qualified(artifact, element.id));
      const widthRatio = widthOverflow / Math.max(1, element.frame.width);
      const heightRatio = heightOverflow / Math.max(1, element.frame.height);
      if (Math.max(widthRatio, heightRatio) >= 0.2) severe = true;
    }
  }

  if (truncated.length > 0) {
    return {
      id: 'overflow',
      status: 'FAIL',
      message: `Compile refused truncated text (TEXT_TRUNCATED) affecting ${formatIds(truncated)}.`,
    };
  }
  if (offenders.length === 0) {
    return {
      id: 'overflow',
      status: 'PASS',
      message: recorded.length === 0
        ? 'Preview text metrics fit inside their frames.'
        : `Preview text metrics fit inside their frames; ${recorded.length} harmless overflow(s) `
          + `are recorded (TEXT_OVERFLOW_RECORDED) in ${formatIds(recorded)}.`,
    };
  }
  return {
    id: 'overflow',
    status: severe ? 'FAIL' : 'WARN',
    message: `Preview text metrics exceed the frame in ${formatIds(offenders)}.`
      + (recorded.length > 0 ? ` ${recorded.length} overflow(s) are recorded as harmless.` : ''),
  };
}

function overlapArea(a: SpatialFrame, b: SpatialFrame): number {
  const width = Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x);
  const height = Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y);
  return width > 0 && height > 0 ? width * height : 0;
}

function overlapCheck(artifacts: readonly NodeArtifact[]): ReviewCheck {
  const overlapping: string[] = [];
  let severe = false;

  for (const artifact of artifacts) {
    const blocks = textElements(artifact).filter((element) => IMPORTANT_TEXT_ROLES.has(element.role));
    for (let left = 0; left < blocks.length; left += 1) {
      for (let right = left + 1; right < blocks.length; right += 1) {
        const a = blocks[left];
        const b = blocks[right];
        if (a === undefined || b === undefined) continue;
        const area = overlapArea(a.frame, b.frame);
        if (area <= OVERLAP_TOLERANCE) continue;
        overlapping.push(qualified(artifact, a.id), qualified(artifact, b.id));
        if (area / Math.max(1, Math.min(a.frame.width * a.frame.height, b.frame.width * b.frame.height)) >= 0.5) {
          severe = true;
        }
      }
    }
  }

  if (overlapping.length === 0) {
    return { id: 'text-overlap', status: 'PASS', message: 'No title, label or data text blocks overlap.' };
  }
  return {
    id: 'text-overlap',
    status: severe ? 'FAIL' : 'WARN',
    message: `Text blocks overlap noticeably (${formatIds(overlapping)}).`,
  };
}

function safeZoneCheck(artifact: NodeArtifact, safeZone: SafeZone): ReviewCheck {
  if (safeZone === 'none') {
    return { id: 'safe-zone', status: 'PASS', message: 'Safe-zone check is disabled.' };
  }
  const viewport = artifact.scene.viewport;
  const texts = textElements(artifact);
  const bandTop = viewport.height * 0.88;
  const outOfCanvas: string[] = [];
  const intruding: string[] = [];

  for (const element of texts) {
    const bottom = element.frame.y + element.frame.height;
    if (bottom > viewport.height + 0.5) outOfCanvas.push(element.id);
    else if (bottom > bandTop + 0.5) intruding.push(element.id);
  }

  if (outOfCanvas.length > 0) {
    return {
      id: 'safe-zone',
      status: 'FAIL',
      message: `Text extends beyond the bottom edge (${formatIds(outOfCanvas)}).`,
    };
  }
  if (intruding.length > 0) {
    return {
      id: 'safe-zone',
      status: 'WARN',
      message: `Text enters the bottom 12% TikTok UI band (${formatIds(intruding)}).`,
    };
  }
  return { id: 'safe-zone', status: 'PASS', message: 'No text enters the bottom 12% TikTok UI band.' };
}

function contrastCheck(artifacts: readonly NodeArtifact[]): ReviewCheck {
  const violations: string[] = [];
  let worst = Number.POSITIVE_INFINITY;
  let evaluated = 0;
  let skippedBackground = false;

  for (const artifact of artifacts) {
    const background = parseColor(artifact.scene.style.background);
    if (background === null) {
      skippedBackground = true;
      continue;
    }
    for (const element of textElements(artifact)) {
      const content = element.content;
      if (content?.type !== 'text') continue;
      const foreground = parseColor(element.style.fill);
      if (foreground === null) continue;
      evaluated += 1;
      const ratio = contrastRatio(foreground, background);
      worst = Math.min(worst, ratio);
      if (ratio < minimumContrast(content.fontSize)) violations.push(qualified(artifact, element.id));
    }
  }

  if (evaluated === 0) {
    return {
      id: 'contrast',
      status: skippedBackground ? 'WARN' : 'PASS',
      message: skippedBackground
        ? 'A scene background could not be evaluated for contrast.'
        : 'No measurable text color needed a contrast verdict.',
    };
  }
  if (violations.length === 0) {
    return { id: 'contrast', status: 'PASS', message: 'Text contrast meets WCAG AA against the scene background.' };
  }
  return {
    id: 'contrast',
    status: 'FAIL',
    message: `Text contrast is below WCAG AA (${formatIds(violations)}, lowest about ${worst.toFixed(1)}:1).`,
  };
}

function walkChildren(children: readonly ChildIntent[] | undefined, visit: (id: string) => void): void {
  if (children === undefined) return;
  for (const child of children) {
    if (child.type === 'group') {
      // Containers are never scene objects; observe their drawable descendants.
      walkChildren(child.children, visit);
      continue;
    }
    visit(child.id);
  }
}

function intentCoverageCheck(intent: NodeIntent, artifact: NodeArtifact): ReviewCheck {
  const elementIds = new Set(artifact.scene.elements.map((element) => element.id));
  const instanceIds = new Set(artifact.scene.instances.map((instance) => instance.id));
  const relationIds = new Set(artifact.scene.relations.map((relation) => relation.id));
  const missingChildren: string[] = [];
  const missingRelations: string[] = [];
  const missingMotions: string[] = [];

  walkChildren(intent.children, (id) => {
    if (!elementIds.has(id) && !instanceIds.has(id)) missingChildren.push(id);
  });

  for (const relation of intent.relations ?? []) {
    if (!relationIds.has(relation.id)) missingRelations.push(relation.id);
  }

  const windows: Record<string, TemporalWindow> = artifact.temporal.windows;
  const trackBases = new Set<string>();
  for (const track of artifact.motion.tracks) {
    const parsed = parseMotionTarget(track.target);
    if (parsed !== undefined) trackBases.add(parsed.base);
  }
  for (const [index, motion] of (intent.motions ?? []).entries()) {
    const id = motion.id ?? `motion-${index + 1}`;
    const targets = typeof motion.target === 'string' ? [motion.target] : motion.target;
    const hasSyntheticWindow = windows[`motion.${id}`] !== undefined;
    const hasExplicitWindow = motion.window !== undefined && windows[motion.window] !== undefined;
    const hasTargetTrack = targets.some((target) => trackBases.has(target));
    if (!hasSyntheticWindow && !hasExplicitWindow && !hasTargetTrack) missingMotions.push(id);
  }

  const missing = [...missingChildren, ...missingRelations, ...missingMotions];
  if (missing.length === 0) {
    return {
      id: 'intent-coverage',
      status: 'PASS',
      message: 'Every intent child, relation and motion is represented in the artifact.'
    };
  }
  return {
    id: 'intent-coverage',
    status: 'WARN',
    message: `Some intent declarations are absent from the artifact (${formatIds(missing, 5)}).`,
  };
}

/** Immutable coarse checks; deterministic for a given artifact and policy. */
export function runCoarseChecks(input: CoarseCheckInput): ReviewCheck[] {
  const artifacts = flattenArtifacts(input.artifact, input.children);
  return [
    overflowCheck(artifacts),
    overlapCheck(artifacts),
    safeZoneCheck(input.artifact, input.safeZone),
    contrastCheck(artifacts),
    intentCoverageCheck(input.intent, input.artifact),
  ];
}

export function compileFailureCheck(diagnosticCount: number): ReviewCheck {
  return {
    id: 'compile',
    status: 'FAIL',
    message: `Compilation failed with ${diagnosticCount} diagnostic${diagnosticCount === 1 ? '' : 's'}.`,
  };
}

export function imageFailureCheck(): ReviewCheck {
  return {
    id: 'render',
    status: 'FAIL',
    message: 'Review images could not be rendered.',
  };
}

export function aggregateStatus(checks: readonly ReviewCheck[]): ReviewStatus {
  if (checks.some((check) => check.status === 'FAIL')) return 'FAIL';
  if (checks.some((check) => check.status === 'WARN')) return 'WARN';
  return 'PASS';
}
