import type { ResolvedElement, SceneInstance, SceneRelation } from '../../contract/node.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import { expandFrame } from '../geometry/frames.js';

const IMPORTANT_ROLES = new Set(['title', 'label', 'data']);

/**
 * Semantic obstacle set: every important sibling except the two endpoints,
 * every other black-box instance, plus caller-supplied extra restricted frames.
 * The caller does not have to enumerate every important element itself.
 */
export function collectObstacles(
  elements: readonly ResolvedElement[],
  relation: SceneRelation,
  padding: number,
  instances: readonly SceneInstance[] = [],
): SpatialFrame[] {
  const endpoints = new Set([relation.from.ref, relation.to.ref]);
  const frames: SpatialFrame[] = [];
  if (relation.avoid.includeImportant) {
    for (const element of elements) {
      if (endpoints.has(element.id)) continue;
      if (!IMPORTANT_ROLES.has(element.role)) continue;
      frames.push(expandFrame(element.frame, padding));
    }
    for (const instance of instances) {
      if (endpoints.has(instance.id)) continue;
      frames.push(expandFrame(instance.frame, padding));
    }
  }
  for (const frame of relation.avoid.extra) frames.push({ ...frame });
  return frames;
}
