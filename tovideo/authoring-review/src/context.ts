import {
  DEFAULT_ALGORITHM_SET_VERSION,
  DEFAULT_STYLE_NAME,
  DEFAULT_STYLE_VERSION,
} from 'semantic-node-compiler';
import type { NodeContext } from 'semantic-node-compiler';

/**
 * Review defaults are intentionally the compiler's own defaults so a design
 * agent can observe an intent without inventing a second set of constants.
 */
export const DEFAULT_CONTEXT: NodeContext = {
  viewport: { width: 960, height: 540 },
  frameRate: { numerator: 30, denominator: 1 },
  styleRef: { name: DEFAULT_STYLE_NAME, version: DEFAULT_STYLE_VERSION },
  algorithmSetVersion: DEFAULT_ALGORITHM_SET_VERSION,
  seed: 42,
};

/** Shallow merge of a partial Node Context against the review defaults. */
export function resolveContext(partial: Partial<NodeContext> | undefined): NodeContext {
  const context = partial ?? {};
  const resolved: NodeContext = {
    viewport: context.viewport !== undefined ? { ...context.viewport } : { ...DEFAULT_CONTEXT.viewport },
    frameRate: context.frameRate !== undefined ? { ...context.frameRate } : { ...DEFAULT_CONTEXT.frameRate },
    styleRef: context.styleRef !== undefined ? { ...context.styleRef } : { ...DEFAULT_CONTEXT.styleRef },
    algorithmSetVersion: context.algorithmSetVersion ?? DEFAULT_CONTEXT.algorithmSetVersion,
    seed: context.seed ?? DEFAULT_CONTEXT.seed,
  };
  if (context.assetSnapshotRef !== undefined) {
    return { ...resolved, assetSnapshotRef: context.assetSnapshotRef };
  }
  return resolved;
}
