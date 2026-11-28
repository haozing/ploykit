import type { Diagnostic } from '../../contract/diagnostics.js';
import { diagnostic } from '../../contract/diagnostics.js';
import type { MeasuredText } from '../../contract/measurements.js';
import type { RelationLabelSpec, ResolvedRelationLabel } from '../../contract/node.js';
import type { SpatialFrame, SpatialPoint } from '../../contract/spatial.js';
import type { SpatialPolicy } from '../../contract/style.js';
import type { TextAlign } from '../../contract/vocabulary.js';
import { distance, normalize, subtract } from '../geometry/points.js';
import { pathIntersectsFrame } from '../geometry/segments.js';

/** Gap between the connector line and the nearest edge of the label box. */
export const LABEL_GAP = 8;
/** Weight applied to overlapping area when ranking candidates. */
const OVERLAP_WEIGHT = 10;
/** Fractions of the path length each alignment anchors at. */
const ALIGN_FRACTION = { start: 0.2, center: 0.5, end: 0.8 } as const;
const TEXT_ALIGN: Record<RelationLabelSpec['align'], TextAlign> = {
  start: 'left',
  center: 'center',
  end: 'right',
};

type ConcreteSide = Exclude<RelationLabelSpec['side'], 'auto'>;
const AUTO_SIDE_ORDER: readonly ConcreteSide[] = ['above', 'below'];

export interface RelationLabelPlacementInput {
  relationId: string;
  label: RelationLabelSpec;
  /** Measurement snapshot entry for `@label:<relationId>`. */
  measured: MeasuredText;
  /** Final relation path (rough paths already baked in). */
  points: readonly SpatialPoint[];
  /** Arc length of `points`, i.e. the resolved relation length. */
  length: number;
  viewport: SpatialFrame;
  /** The same obstacle set the connector avoided. */
  obstacles: readonly SpatialFrame[];
  policy: SpatialPolicy;
  /** Resolved `#rrggbb` text color; the solver never guesses it. */
  fill: string;
}

export interface RelationLabelPlacement {
  /** Omitted when no candidate frame fits inside the viewport. */
  label?: ResolvedRelationLabel;
  diagnostics: Diagnostic[];
  /** True when the label had to overlap content (or was dropped). */
  degraded: boolean;
}

interface AnchorPoint {
  point: SpatialPoint;
  tangent: SpatialPoint;
}

interface Candidate {
  frame: SpatialFrame;
  overlap: number;
  offset: number;
  order: number;
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

/** Non-zero direction of the nearest usable segment at `index`. */
function directionAt(points: readonly SpatialPoint[], index: number): SpatialPoint {
  for (let cursor = index; cursor < points.length; cursor += 1) {
    const previous = points[cursor - 1];
    const current = points[cursor];
    if (previous === undefined || current === undefined) continue;
    const direction = normalize(subtract(current, previous));
    if (direction.x !== 0 || direction.y !== 0) return direction;
  }
  for (let cursor = Math.min(index, points.length - 1); cursor >= 1; cursor -= 1) {
    const previous = points[cursor - 1];
    const current = points[cursor];
    if (previous === undefined || current === undefined) continue;
    const direction = normalize(subtract(current, previous));
    if (direction.x !== 0 || direction.y !== 0) return direction;
  }
  return { x: 1, y: 0 };
}

/**
 * Walks the polyline to an arc length. At a vertex the segment that reaches the
 * target first wins, so the walk is deterministic for both directions.
 */
export function pointAtLength(
  points: readonly SpatialPoint[],
  target: number,
): AnchorPoint | undefined {
  const first = points[0];
  if (first === undefined) return undefined;
  if (points.length === 1) {
    return { point: { x: first.x, y: first.y }, tangent: { x: 1, y: 0 } };
  }
  let remaining = Math.max(0, target);
  for (let index = 1; index < points.length; index += 1) {
    const start = points[index - 1];
    const end = points[index];
    if (start === undefined || end === undefined) continue;
    const segment = distance(start, end);
    if (remaining <= segment || index === points.length - 1) {
      const ratio = segment === 0 ? 0 : clamp(remaining / segment, 0, 1);
      return {
        point: { x: start.x + (end.x - start.x) * ratio, y: start.y + (end.y - start.y) * ratio },
        tangent: directionAt(points, index),
      };
    }
    remaining -= segment;
  }
  const last = points[points.length - 1] ?? first;
  return { point: { x: last.x, y: last.y }, tangent: directionAt(points, points.length - 1) };
}

/**
 * Side normal in screen coordinates (y grows downward). Rotating a left-to-right
 * tangent by -90° gives (0, -1), so `above` is the visually upper side.
 */
function sideNormal(tangent: SpatialPoint, side: ConcreteSide): SpatialPoint {
  return side === 'above'
    ? { x: tangent.y, y: -tangent.x }
    : { x: -tangent.y, y: tangent.x };
}

/**
 * Where along the path the label anchors, clamped so the whole box can fit
 * between the endpoints plus the safe margin. A line too short for the box
 * falls back to its midpoint instead of being pushed outside itself.
 */
function resolveAnchorLength(
  align: RelationLabelSpec['align'],
  length: number,
  boxWidth: number,
  safeMargin: number,
): number {
  const preferred = ALIGN_FRACTION[align] * length;
  const minimum = boxWidth / 2 + safeMargin;
  const maximum = length - boxWidth / 2 - safeMargin;
  if (minimum > maximum) return length / 2;
  return clamp(preferred, minimum, maximum);
}

function clampToViewport(
  frame: SpatialFrame,
  viewport: SpatialFrame,
  margin: number,
): SpatialFrame | undefined {
  const minimumX = viewport.x + margin;
  const maximumX = viewport.x + viewport.width - margin - frame.width;
  if (maximumX < minimumX) return undefined;
  const minimumY = viewport.y + margin;
  const maximumY = viewport.y + viewport.height - margin - frame.height;
  if (maximumY < minimumY) return undefined;
  return {
    x: clamp(frame.x, minimumX, maximumX),
    y: clamp(frame.y, minimumY, maximumY),
    width: frame.width,
    height: frame.height,
  };
}

function intersectionArea(left: SpatialFrame, right: SpatialFrame): number {
  const width = Math.min(left.x + left.width, right.x + right.width) - Math.max(left.x, right.x);
  const height = Math.min(left.y + left.height, right.y + right.height) - Math.max(left.y, right.y);
  return width > 0 && height > 0 ? width * height : 0;
}

function score(candidate: Candidate): number {
  return candidate.overlap * OVERLAP_WEIGHT + candidate.offset;
}

function labelDiagnostic(
  code: 'RELATION_LABEL_OVERLAP' | 'RELATION_LABEL_UNPLACED',
  relationId: string,
  message: string,
  detail?: string,
): Diagnostic {
  return diagnostic({
    code,
    phase: 'spatial',
    severity: 'warning',
    path: `$.relations.${relationId}.label`,
    ref: relationId,
    message,
    degraded: true,
    ...(detail !== undefined ? { detail } : {}),
  });
}

/**
 * Deterministic relation-label placement. The label is anchored at an arc
 * length along the resolved connector, offset to one side of the path, centered
 * on the anchor along the line, clamped into the viewport and ranked by
 * `overlap * 10 + offset`. Candidate order (side, then distance) is the final
 * tie-break, so equal scores never depend on iteration order.
 *
 * An overlapping candidate is only used when every candidate overlaps; a
 * candidate that crosses the connector itself is never used. If no box fits at
 * all the label is omitted and `RELATION_LABEL_UNPLACED` is reported.
 */
export function placeRelationLabel(input: RelationLabelPlacementInput): RelationLabelPlacement {
  const diagnostics: Diagnostic[] = [];
  const width = Math.max(1, input.measured.width);
  const height = Math.max(1, input.measured.height);
  const safeMargin = input.policy.pathScore.safeMargin;
  const anchorLength = resolveAnchorLength(input.label.align, input.length, width, safeMargin);
  const anchor = pointAtLength(input.points, anchorLength);
  if (anchor === undefined) {
    diagnostics.push(labelDiagnostic(
      'RELATION_LABEL_UNPLACED',
      input.relationId,
      'The relation has no path to anchor its label to.',
    ));
    return { diagnostics, degraded: true };
  }

  const sides = input.label.side === 'auto' ? AUTO_SIDE_ORDER : [input.label.side];
  const offsets = [LABEL_GAP, LABEL_GAP + height / 2, LABEL_GAP + height];
  const candidates: Candidate[] = [];
  let order = 0;
  for (const side of sides) {
    const normal = sideNormal(anchor.tangent, side);
    for (const offset of offsets) {
      order += 1;
      // The perpendicular offset must clear half of the label's extent along
      // the side normal. A horizontal normal (vertical connector) uses
      // width/2, not height/2; otherwise wide labels are centered on the line.
      const halfAlongNormal = normal.x !== 0 ? width / 2 : height / 2;
      const centerDistance = offset + halfAlongNormal;
      const raw: SpatialFrame = {
        x: anchor.point.x + normal.x * centerDistance - width / 2,
        y: anchor.point.y + normal.y * centerDistance - height / 2,
        width,
        height,
      };
      const frame = clampToViewport(raw, input.viewport, safeMargin);
      if (frame === undefined) continue;
      // A label drawn across its own connector is never acceptable.
      if (pathIntersectsFrame(input.points, frame)) continue;
      const overlap = input.obstacles.reduce((total, obstacle) => total + intersectionArea(frame, obstacle), 0);
      candidates.push({ frame, overlap, offset, order });
    }
  }

  if (candidates.length === 0) {
    diagnostics.push(labelDiagnostic(
      'RELATION_LABEL_UNPLACED',
      input.relationId,
      'No label frame fits inside the viewport without crossing the connector.',
    ));
    return { diagnostics, degraded: true };
  }

  // Prefer any clean candidate; only fall back to overlap when every option
  // overlaps important content.
  const clean = candidates.filter((candidate) => candidate.overlap === 0);
  const pool = clean.length > 0 ? clean : candidates;
  pool.sort((left, right) => score(left) - score(right) || left.order - right.order);
  const chosen = pool[0];
  if (chosen === undefined) {
    diagnostics.push(labelDiagnostic(
      'RELATION_LABEL_UNPLACED',
      input.relationId,
      'No label frame fits inside the viewport.',
    ));
    return { diagnostics, degraded: true };
  }

  if (chosen.overlap > 0) {
    diagnostics.push(labelDiagnostic(
      'RELATION_LABEL_OVERLAP',
      input.relationId,
      'The relation label overlaps important content.',
      `Overlap area ${chosen.overlap.toFixed(3)}px² at offset ${chosen.offset.toFixed(3)}.`,
    ));
  }

  return {
    label: {
      text: input.label.text,
      lines: input.measured.lines.map((line) => ({ text: line.text, width: line.width })),
      fontSize: input.measured.fontSize,
      fontFamily: input.measured.fontFamily,
      lineHeight: input.measured.lineHeight,
      align: TEXT_ALIGN[input.label.align],
      fill: input.fill,
      frame: chosen.frame,
      anchorLength,
    },
    diagnostics,
    degraded: chosen.overlap > 0,
  };
}
