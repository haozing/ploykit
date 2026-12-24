import type { Rational } from './rational.js';

export interface AssetIntrinsicSize {
  width: number;
  height: number;
}

/**
 * Deterministic media facts published with a video/audio asset. A provider
 * that cannot report a duration must omit `media`; the compiler will reject a
 * video instead of guessing a default.
 */
export interface MediaMetadata {
  durationSeconds: Rational;
  sourceFrameRate?: Rational;
  hasAudio: boolean;
}

export interface PreparedAsset {
  assetId: string;
  mimeType: string;
  hash: string;
  status: 'ready' | 'failed';
  intrinsicSize?: AssetIntrinsicSize;
  media?: MediaMetadata;
  failureReason?: string;
}

export interface PreparedAssetSnapshot {
  /** Content hash over every prepared asset record. */
  hash: string;
  /**
   * Sorted, de-duplicated logical ids the caller asked this snapshot for.
   * The core compares it against the current request so a provider cannot
   * substitute an unrelated snapshot.
   */
  requestedIds: string[];
  /** Echo of the provider pin the snapshot was produced under, when one was supplied. */
  snapshotRef?: string;
  assets: Record<string, PreparedAsset>;
}

/** What the artifact publishes about an asset. Never a remote URL. */
export interface AssetRef {
  assetId: string;
  mimeType: string;
  hash: string;
  intrinsicSize?: AssetIntrinsicSize;
  media?: MediaMetadata;
}
