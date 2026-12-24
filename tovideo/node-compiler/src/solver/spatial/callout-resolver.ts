import type { Diagnostic } from '../../contract/diagnostics.js';
import { diagnostic } from '../../contract/diagnostics.js';
import type { SpatialFrame, SpatialPoint } from '../../contract/spatial.js';
import type { RelationSolveInput, RelationResolver } from '../../registry/contracts.js';
import { clampFrameToBounds } from '../geometry/frames.js';

function targetFrame(input: RelationSolveInput, ref: string): SpatialFrame | undefined {
  return input.targets.find((target) => target.id === ref)?.frame;
}

function union(left: SpatialFrame, right: SpatialFrame): SpatialFrame {
  const x = Math.min(left.x, right.x);
  const y = Math.min(left.y, right.y);
  const x2 = Math.max(left.x + left.width, right.x + right.width);
  const y2 = Math.max(left.y + left.height, right.y + right.height);
  return { x, y, width: x2 - x, height: y2 - y };
}

function intersects(left: SpatialFrame, right: SpatialFrame): boolean {
  return left.x < right.x + right.width
    && right.x < left.x + left.width
    && left.y < right.y + right.height
    && right.y < left.y + left.height;
}

/**
 * `callout@v1`: a leader path plus a measured text box. Candidate positions are
 * bounded (preferred side first, then the other three); the resolver never
 * invents arbitrary geometry or reads a child's internals.
 */
export function createCalloutResolver(): RelationResolver {
  return (input: RelationSolveInput) => {
    const relation = input.relation;
    const targetRef = relation.target?.ref ?? relation.from.ref;
    const frame = targetFrame(input, targetRef);
    if (frame === undefined) {
      return {
        ok: false,
        errors: [{
          code: 'SPATIAL_ENDPOINT_MISSING',
          phase: 'spatial',
          severity: 'error',
          path: `$.relations.${relation.id}`,
          ref: targetRef,
          message: `Callout target "${targetRef}" has no resolved frame.`,
        }],
        diagnostics: [],
      };
    }
    const text = relation.text ?? relation.label?.text ?? '';
    if (text.trim().length === 0) {
      const error: Diagnostic = {
        code: 'CALLOUT_TEXT_MISSING',
        phase: 'spatial',
        severity: 'error',
        path: `$.relations.${relation.id}.text`,
        ref: relation.id,
        message: 'A callout requires non-empty text.',
      };
      return { ok: false, errors: [error], diagnostics: [error] };
    }
    const viewport = { x: 0, y: 0, width: input.scene.viewport.width, height: input.scene.viewport.height };
    const width = Math.max(1, Math.min(viewport.width, Math.max(120, Math.min(280, 28 + Array.from(text).length * 14))));
    const height = Math.max(1, Math.min(viewport.height, 40));
    const gap = 16;
    const candidates: Array<[string, SpatialFrame]> = [
      ['right', { x: frame.x + frame.width + gap, y: frame.y + (frame.height - height) / 2, width, height }],
      ['left', { x: frame.x - width - gap, y: frame.y + (frame.height - height) / 2, width, height }],
      ['below', { x: frame.x + (frame.width - width) / 2, y: frame.y + frame.height + gap, width, height }],
      ['above', { x: frame.x + (frame.width - width) / 2, y: frame.y - height - gap, width, height }],
    ];
    const preferred = relation.preferred ?? 'right';
    const ordered = [
      ...candidates.filter(([side]) => side === preferred),
      ...candidates.filter(([side]) => side !== preferred),
    ];
    const obstacles = [
      ...input.elements.filter((element) => element.id !== targetRef).map((element) => element.frame),
      ...input.scene.instances.map((instance) => instance.frame),
    ];
    const fits = ([, box]: [string, SpatialFrame]): boolean => {
      const inside = box.x >= viewport.x && box.y >= viewport.y
        && box.x + box.width <= viewport.width && box.y + box.height <= viewport.height;
      return inside && obstacles.every((obstacle) => !intersects(box, obstacle));
    };
    const matched = ordered.find(fits);
    const degraded = matched === undefined;
    const selected = matched ?? ordered[0];
    if (selected === undefined) {
      const failure = diagnostic({
        code: 'CALLOUT_PLACEMENT_FAILED',
        phase: 'spatial',
        path: `$.relations.${relation.id}`,
        ref: relation.id,
        message: `Callout "${relation.id}" has no candidate placement.`,
      });
      return { ok: false, errors: [failure], diagnostics: [failure] };
    }
    // Every candidate can be outside the viewport (e.g. a full-frame target);
    // clamp the chosen box so the artifact never ships illegal geometry.
    const box = clampFrameToBounds(selected[1], viewport);
    const anchor = selected[0];
    const targetPoint: SpatialPoint = anchor === 'right'
      ? { x: frame.x + frame.width, y: frame.y + frame.height / 2 }
      : anchor === 'left'
        ? { x: frame.x, y: frame.y + frame.height / 2 }
        : anchor === 'below'
          ? { x: frame.x + frame.width / 2, y: frame.y + frame.height }
          : { x: frame.x + frame.width / 2, y: frame.y };
    const labelPoint: SpatialPoint = anchor === 'right'
      ? { x: box.x, y: box.y + box.height / 2 }
      : anchor === 'left'
        ? { x: box.x + box.width, y: box.y + box.height / 2 }
        : anchor === 'below'
          ? { x: box.x + box.width / 2, y: box.y }
          : { x: box.x + box.width / 2, y: box.y + box.height };
    const elbow: SpatialPoint = anchor === 'right' || anchor === 'left'
      ? { x: labelPoint.x, y: targetPoint.y }
      : { x: targetPoint.x, y: labelPoint.y };
    // Drop a collinear/duplicate elbow so the leader never ships a zero-length
    // segment (e.g. horizontally/logically centred callouts).
    const rawPoints = [targetPoint, elbow, labelPoint];
    const points = rawPoints.filter((point, index) => index === 0
      || Math.hypot(point.x - (rawPoints[index - 1] as SpatialPoint).x, point.y - (rawPoints[index - 1] as SpatialPoint).y) > 1e-6);
    const length = Math.hypot(elbow.x - targetPoint.x, elbow.y - targetPoint.y)
      + Math.hypot(labelPoint.x - elbow.x, labelPoint.y - elbow.y);
    const diagnostics = degraded
      ? [diagnostic({
        code: 'PLACEMENT_DEGRADED',
        phase: 'spatial',
        path: `$.relations.${relation.id}`,
        ref: relation.id,
        message: `Callout "${relation.id}" has no overlap-free candidate; placed at a clamped fallback.`,
        severity: 'warning',
        degraded: true,
      })]
      : [];
    return {
      ok: true,
      value: {
        parts: [
          {
            type: 'path',
            id: `${relation.id}.leader`,
            path: { points },
            role: 'leader',
          },
          {
            type: 'text',
            id: `${relation.id}.text`,
            frame: box,
            text,
            textStyle: 'label',
          },
        ],
        anchors: {
          target: targetPoint,
          label: labelPoint,
        },
        length,
        bbox: union(frame, box),
        capabilities: ['svg-path', 'text', 'text-metrics'],
      },
      diagnostics,
    };
  };
}
