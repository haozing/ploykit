import type { AssetRef, PreparedAssetSnapshot } from '../contract/assets.js';
import type { Outcome } from '../contract/diagnostics.js';

export interface AssetPrepareInput {
  /** Logical asset ids referenced by the intent. */
  assetIds: string[];
  /** Optional pin: reuse a previously prepared snapshot instead of re-reading. */
  snapshotRef?: string;
}

export interface AssetProvider {
  prepare(input: AssetPrepareInput): Promise<Outcome<PreparedAssetSnapshot>>;
}

export interface AssetResolver {
  /** Returns the backend-specific handle for an asset. Never enters an artifact. */
  resolve(asset: AssetRef): unknown;
}
