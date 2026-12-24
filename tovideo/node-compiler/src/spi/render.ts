import type { NodeArtifact } from '../contract/artifact.js';
import type { CapabilitySet } from '../contract/capabilities.js';
import type { Diagnostic } from '../contract/diagnostics.js';
import type { AssetResolver } from './assets.js';
import type { HostTarget } from './animation.js';

export interface RenderInput {
  artifact: NodeArtifact;
  /** Host target. Present only at the SPI boundary. */
  target: HostTarget;
  assets: AssetResolver;
  /** Optional frame subset; the backend decides how frames are produced. */
  frames?: { start: number; end: number };
}

export interface RenderResult {
  ok: boolean;
  /** Number of frames actually produced. */
  frameCount: number;
  error?: Diagnostic;
}

export interface RenderBackend {
  capabilities(): CapabilitySet;
  render(input: RenderInput): Promise<RenderResult>;
}
