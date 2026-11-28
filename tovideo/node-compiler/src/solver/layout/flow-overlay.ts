import { LAYOUT_ALGORITHM } from '../../contract/vocabulary.js';
import type { LayoutResolver } from '../../registry/contracts.js';
import { solveLayoutWithGroups } from './group.js';
import { solveLayout } from './solve.js';

/**
 * `flow-overlay@v1`: the semantic layout solver introduced with intent v2/v3.
 * It owns flow distribution, overlay placement, the free escape hatch and the
 * ordinal size scales. It never sees nested containers.
 */
export { LAYOUT_ALGORITHM };

export function createFlowOverlayLayoutResolver(): LayoutResolver {
  return (input) => solveLayout(input);
}

/**
 * `flow-overlay@v2`: v1 extended recursively. Groups participate in their
 * parent's flow/placement like elements, then lay their children out in their
 * own content box. Also resolves `place.between` against allocated frames.
 */
export function createFlowOverlayLayoutResolverV2(): LayoutResolver {
  return (input) => solveLayoutWithGroups(input);
}
