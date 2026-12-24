import type { Diagnostic } from '../../contract/diagnostics.js';
import type { RelationSolveInput, RelationResolver } from '../../registry/contracts.js';
import { collectObstacles } from './obstacles.js';
import { solveConnect } from './connect.js';

function missingAnchor(
  relationId: string,
  side: 'from' | 'to',
  targetId: string,
  anchor: string,
  available: readonly string[],
): Diagnostic {
  return {
    code: 'BOUNDARY_ANCHOR_MISSING',
    phase: 'boundary',
    severity: 'error',
    path: `$.relations.${relationId}.${side}`,
    ref: targetId,
    message: `Target "${targetId}" does not expose the anchor "${anchor}".`,
    detail: `Public anchors: ${available.join(', ') || '(none)'}.`,
  };
}

/**
 * `connect@v1` as a registry-shaped resolver. Anchors come from the unified
 * target list: element frames or compiled instance boundaries. The resolver
 * never measures and never reads child internals.
 */
export function createConnectResolver(): RelationResolver {
  return (input: RelationSolveInput) => {
    const fromTarget = input.targets.find((target) => target.id === input.relation.from.ref);
    const toTarget = input.targets.find((target) => target.id === input.relation.to.ref);
    if (!fromTarget || !toTarget) {
      const missing = fromTarget ? input.relation.to.ref : input.relation.from.ref;
      return {
        ok: false,
        errors: [{
          code: 'SPATIAL_ENDPOINT_MISSING',
          phase: 'spatial',
          severity: 'error',
          path: `$.relations.${input.relation.id}`,
          ref: missing,
          message: `Relation endpoint "${missing}" has no resolved target.`,
        }],
        diagnostics: [],
      };
    }

    for (const [side, target, anchor] of [
      ['from', fromTarget, input.relation.from.anchor],
      ['to', toTarget, input.relation.to.anchor],
    ] as const) {
      if (anchor !== 'auto' && target.anchors !== undefined && target.anchors[anchor] === undefined) {
        const error = missingAnchor(input.relation.id, side, target.id, anchor, Object.keys(target.anchors));
        return { ok: false, errors: [error], diagnostics: [error] };
      }
    }

    const obstacles = collectObstacles(
      input.elements,
      input.relation,
      input.policy.obstaclePadding,
      input.scene.instances,
    );
    const outcome = solveConnect({
      relationId: input.relation.id,
      fromId: fromTarget.id,
      toId: toTarget.id,
      fromFrame: fromTarget.frame,
      toFrame: toTarget.frame,
      viewport: { x: 0, y: 0, width: input.scene.viewport.width, height: input.scene.viewport.height },
      obstacles,
      policy: input.policy,
      requestedFromAnchor: input.relation.from.anchor,
      requestedToAnchor: input.relation.to.anchor,
      ...(input.avoidPaths !== undefined
        ? { avoidPaths: input.avoidPaths.map((path) => path.points) }
        : {}),
      ...(fromTarget.anchors !== undefined ? { fromAnchors: fromTarget.anchors } : {}),
      ...(toTarget.anchors !== undefined ? { toAnchors: toTarget.anchors } : {}),
    });
    if (!outcome.ok) return outcome;
    const { points, fromAnchor, toAnchor, length, bbox, capabilities } = outcome.value;
    return {
      ok: true,
      value: {
        path: { points },
        fromAnchor,
        toAnchor,
        length,
        bbox,
        capabilities: [...capabilities],
      },
      diagnostics: outcome.diagnostics,
    };
  };
}
