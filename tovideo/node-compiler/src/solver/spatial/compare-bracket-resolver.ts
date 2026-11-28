import type { RelationPart } from '../../contract/node.js';
import type { RelationSolveInput, RelationResolver } from '../../registry/contracts.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import { expandFrame } from '../geometry/frames.js';

function union(left: SpatialFrame, right: SpatialFrame): SpatialFrame {
  const x = Math.min(left.x, right.x);
  const y = Math.min(left.y, right.y);
  const x2 = Math.max(left.x + left.width, right.x + right.width);
  const y2 = Math.max(left.y + left.height, right.y + right.height);
  return { x, y, width: x2 - x, height: y2 - y };
}

/**
 * `compare-bracket@v1`: a bracket region spanning two public targets, plus an
 * optional text annotation. It never measures labels itself; text is a part
 * with a semantic style token.
 */
export function createCompareBracketResolver(): RelationResolver {
  return (input: RelationSolveInput) => {
    const relation = input.relation;
    const from = input.targets.find((target) => target.id === relation.from.ref);
    const to = input.targets.find((target) => target.id === relation.to.ref);
    if (from === undefined || to === undefined) {
      const missing = from === undefined ? relation.from.ref : relation.to.ref;
      return {
        ok: false,
        errors: [{
          code: 'SPATIAL_ENDPOINT_MISSING',
          phase: 'spatial',
          severity: 'error',
          path: `$.relations.${relation.id}`,
          ref: missing,
          message: `Compare bracket endpoint "${missing}" has no resolved frame.`,
        }],
        diagnostics: [],
      };
    }
    const region = expandFrame(union(from.frame, to.frame), 10);
    const text = relation.text ?? relation.label?.text;
    const parts: RelationPart[] = [{
      type: 'region',
      id: `${relation.id}.bracket`,
      frame: region,
      shape: 'rect',
      role: 'bracket',
    }];
    if (text !== undefined && text.trim().length > 0) {
      const width = Math.max(100, Math.min(region.width, 24 + Array.from(text).length * 14));
      parts.push({
        type: 'text',
        id: `${relation.id}.text`,
        frame: {
          x: region.x + (region.width - width) / 2,
          y: Math.max(0, region.y - 44),
          width,
          height: 32,
        },
        text,
        textStyle: 'label',
      });
    }
    return {
      ok: true,
      value: {
        parts,
        anchors: { from: from.frame, to: to.frame, bracket: region },
        length: region.width,
        bbox: region,
        capabilities: ['rect', ...(text !== undefined ? ['text', 'text-metrics'] as const : [])],
      },
      diagnostics: [],
    };
  };
}
