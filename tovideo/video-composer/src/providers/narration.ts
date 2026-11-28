import type { Outcome, Rational } from 'semantic-node-compiler';
import type { NarrationSnapshot } from '../contract/timing.js';

/**
 * Narration is an external media service behind an SPI port. The composer
 * freezes one snapshot per asset before compiling any scene, so a provider can
 * never observe (or depend on) a scene's total duration.
 */
export interface NarrationProvider {
  /** Recorded in Video Provenance; optional for local fakes. */
  readonly version?: string;
  prepare(input: { assetId: string; frameRate: Rational }): Promise<Outcome<NarrationSnapshot>>;
}
