import type { Diagnostic } from '../../contract/diagnostics.js';
import { diagnostic } from '../../contract/diagnostics.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import { frameInside } from '../geometry/frames.js';

function overlaps(left: SpatialFrame, right: SpatialFrame): number {
  const width = Math.min(left.x + left.width, right.x + right.width) - Math.max(left.x, right.x);
  const height = Math.min(left.y + left.height, right.y + right.height) - Math.max(left.y, right.y);
  return width > 0 && height > 0 ? width * height : 0;
}

export interface NearPlacementInput {
  itemId: string;
  nearTargetId: string;
  nearTarget: SpatialFrame | undefined;
  side: 'above' | 'below' | 'left' | 'right' | 'auto';
  gap: number;
  /** Item frame sized against the container content box. */
  probe: SpatialFrame;
  /** Content box the candidate must stay inside. */
  content: SpatialFrame;
  occupied: readonly SpatialFrame[];
  diagnostics: Diagnostic[];
}

/**
 * Shared `place.near` candidate solver used by the v1 grid/flow/overlay
 * solver and the v2 group-aware solver: preferred side first, then the other
 * three; any overlap-free candidate inside `content` wins, otherwise the
 * least-overlapping candidate is clamped into the content box with a degraded
 * warning.
 */
export function resolveNearFrame(input: NearPlacementInput): SpatialFrame | undefined {
  const { itemId, nearTargetId, nearTarget, side, gap, probe, content, occupied, diagnostics } = input;
  if (nearTarget === undefined) {
    diagnostics.push(diagnostic({
      code: 'PLACEMENT_REF_UNKNOWN',
      phase: 'layout',
      path: `$.children.${itemId}.place.near`,
      message: `Near target "${nearTargetId}" has no resolved frame.`,
      ref: itemId,
    }));
    return undefined;
  }
  const candidates: Array<{ side: 'above' | 'below' | 'left' | 'right'; frame: SpatialFrame }> = [
    { side: 'above', frame: { x: nearTarget.x + (nearTarget.width - probe.width) / 2, y: nearTarget.y - probe.height - gap, width: probe.width, height: probe.height } },
    { side: 'below', frame: { x: nearTarget.x + (nearTarget.width - probe.width) / 2, y: nearTarget.y + nearTarget.height + gap, width: probe.width, height: probe.height } },
    { side: 'left', frame: { x: nearTarget.x - probe.width - gap, y: nearTarget.y + (nearTarget.height - probe.height) / 2, width: probe.width, height: probe.height } },
    { side: 'right', frame: { x: nearTarget.x + nearTarget.width + gap, y: nearTarget.y + (nearTarget.height - probe.height) / 2, width: probe.width, height: probe.height } },
  ];
  const order = side === 'auto'
    ? candidates
    : [...candidates.filter((candidate) => candidate.side === side), ...candidates.filter((candidate) => candidate.side !== side)];
  const fitting = order.find((candidate) => frameInside(candidate.frame, content)
    && occupied.every((frame) => overlaps(candidate.frame, frame) === 0));
  if (fitting !== undefined) return fitting.frame;
  const best = [...order].sort((left, right) => {
    const leftOverlap = occupied.reduce((sum, frame) => sum + overlaps(left.frame, frame), 0);
    const rightOverlap = occupied.reduce((sum, frame) => sum + overlaps(right.frame, frame), 0);
    return leftOverlap - rightOverlap;
  })[0];
  if (best === undefined) return undefined;
  diagnostics.push(diagnostic({
    code: 'PLACEMENT_DEGRADED',
    phase: 'layout',
    path: `$.children.${itemId}.place.near`,
    message: `No overlap-free ${side} candidate for "${itemId}"; used the least-overlapping candidate.`,
    severity: 'warning',
    degraded: true,
    ref: itemId,
  }));
  return {
    x: Math.min(Math.max(best.frame.x, content.x), content.x + content.width - best.frame.width),
    y: Math.min(Math.max(best.frame.y, content.y), content.y + content.height - best.frame.height),
    width: best.frame.width,
    height: best.frame.height,
  };
}
