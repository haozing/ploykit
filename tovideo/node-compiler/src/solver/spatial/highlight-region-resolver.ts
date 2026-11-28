import type { RelationSolveInput, RelationResolver } from '../../registry/contracts.js';
import { expandFrame } from '../geometry/frames.js';

/**
 * `highlight-region@v1`: one rectangular/elliptical region around a public
 * target frame. The region is a spatial answer only; timing stays external.
 */
export function createHighlightRegionResolver(): RelationResolver {
  return (input: RelationSolveInput) => {
    const relation = input.relation;
    const targetRef = relation.target?.ref ?? relation.from.ref;
    const target = input.targets.find((candidate) => candidate.id === targetRef);
    if (target === undefined) {
      return {
        ok: false,
        errors: [{
          code: 'SPATIAL_ENDPOINT_MISSING',
          phase: 'spatial',
          severity: 'error',
          path: `$.relations.${relation.id}`,
          ref: targetRef,
          message: `Highlight target "${targetRef}" has no resolved frame.`,
        }],
        diagnostics: [],
      };
    }
    const padding = 8;
    const frame = expandFrame(target.frame, padding);
    const shape = relation.shape ?? 'rect';
    return {
      ok: true,
      value: {
        parts: [{
          type: 'region',
          id: `${relation.id}.region`,
          frame,
          shape,
          role: 'highlight',
        }],
        anchors: { target: target.frame, region: frame },
        bbox: frame,
        capabilities: [shape === 'ellipse' ? 'ellipse' : 'rect'],
      },
      diagnostics: [],
    };
  };
}
