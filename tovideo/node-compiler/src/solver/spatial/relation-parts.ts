import type { RelationSolveValue, LegacyRelationSolveValue } from '../../registry/contracts.js';
import type { RelationPart } from '../../contract/node.js';
import type { ResolvedAnchorName, SpatialFrame, SpatialPoint } from '../../contract/spatial.js';

export interface NormalizedRelationResult extends RelationSolveValue {
  parts: RelationPart[];
  length: number;
  /** Standard side, or `auto` for a named public point anchor. */
  fromAnchor?: ResolvedAnchorName | 'auto';
  toAnchor?: ResolvedAnchorName | 'auto';
}

function isRelationSolveValue(value: RelationSolveValue | LegacyRelationSolveValue): value is RelationSolveValue {
  return Array.isArray((value as RelationSolveValue).parts);
}

function polylineLength(points: readonly SpatialPoint[]): number {
  let total = 0;
  for (let index = 1; index < points.length; index += 1) {
    const previous = points[index - 1];
    const current = points[index];
    if (previous === undefined || current === undefined) continue;
    total += Math.hypot(current.x - previous.x, current.y - previous.y);
  }
  return total;
}

function centerOf(frame: SpatialFrame): SpatialPoint {
  return { x: frame.x + frame.width / 2, y: frame.y + frame.height / 2 };
}

/** One canonical relation result; legacy path output becomes a single part. */
export function normalizeRelationResult(
  value: RelationSolveValue | LegacyRelationSolveValue,
  relationId = 'relation',
): NormalizedRelationResult {
  if (isRelationSolveValue(value)) {
    const firstPath = value.parts.find((part) => part.type === 'path');
    const length = value.length
      ?? (firstPath !== undefined ? polylineLength(firstPath.path.points) : 0);
    return {
      parts: value.parts,
      ...(value.anchors !== undefined ? { anchors: value.anchors } : {}),
      length,
      bbox: value.bbox,
      capabilities: value.capabilities,
    };
  }
  const part: RelationPart = {
    type: 'path',
    id: `${relationId}.path`,
    path: { points: value.path.points.map((point: SpatialPoint) => ({ x: point.x, y: point.y })) },
    role: 'connector',
  };
  return {
    parts: [part],
    length: value.length,
    bbox: value.bbox,
    capabilities: value.capabilities,
    fromAnchor: value.fromAnchor,
    toAnchor: value.toAnchor,
  };
}

/**
 * The path legacy backends draw. A relation without a path part still gets a
 * degenerate center point so older adapters cannot crash on an empty path;
 * newer adapters read `parts` and ignore this fallback.
 */
export function primaryRelationPath(
  result: NormalizedRelationResult,
): { points: SpatialPoint[] } {
  const pathPart = result.parts.find((part) => part.type === 'path');
  if (pathPart !== undefined) {
    return { points: pathPart.path.points.map((point) => ({ x: point.x, y: point.y })) };
  }
  const center = centerOf(result.bbox);
  return { points: [{ ...center }, { ...center }] };
}
