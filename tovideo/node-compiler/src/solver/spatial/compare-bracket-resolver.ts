import type { RelationPart } from '../../contract/node.js';
import type { RelationSolveInput, RelationResolver } from '../../registry/contracts.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import { clampFrameToBounds, expandFrame, intersectFrame } from '../geometry/frames.js';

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
    const viewport: SpatialFrame = {
      x: 0,
      y: 0,
      width: input.scene.viewport.width,
      height: input.scene.viewport.height,
    };
    const expanded = expandFrame(union(from.frame, to.frame), 10);
    const region = intersectFrame(expanded, viewport) ?? clampFrameToBounds(union(from.frame, to.frame), viewport);
    const text = relation.text ?? relation.label?.text;
    const hasText = text !== undefined && text.trim().length > 0;
    const parts: RelationPart[] = [{
      type: 'region',
      id: `${relation.id}.bracket`,
      frame: region,
      shape: 'rect',
      role: 'bracket',
    }];
    if (hasText && text !== undefined) {
      const maxWidth = Math.max(1, Math.min(region.width, viewport.width));
      const naturalWidth = 24 + Array.from(text).length * 14;
      const width = Math.max(Math.min(100, maxWidth), Math.min(maxWidth, naturalWidth));
      const height = Math.max(1, Math.min(32, viewport.height));
      // Prefer above the bracket; when that would clip against the top edge,
      // place it below instead of overlapping the bracket itself.
      const aboveY = region.y - 44;
      const candidateY = aboveY >= viewport.y ? aboveY : region.y + region.height + 12;
      const textFrame = clampFrameToBounds({
        x: region.x + (region.width - width) / 2,
        y: candidateY,
        width,
        height,
      }, viewport);
      parts.push({
        type: 'text',
        id: `${relation.id}.text`,
        frame: textFrame,
        text,
        textStyle: 'label',
      });
    }
    return {
      ok: true,
      value: {
        parts,
        anchors: { from: from.frame, to: to.frame, bracket: region },
        length: 0,
        bbox: region,
        capabilities: ['rect', ...(hasText ? ['text', 'text-metrics'] as const : [])],
      },
      diagnostics: [],
    };
  };
}
