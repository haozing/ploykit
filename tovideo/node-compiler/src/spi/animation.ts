import type { NodeArtifact } from '../contract/artifact.js';
import type { CapabilitySet } from '../contract/capabilities.js';
import type { AssetResolver } from './assets.js';

/** Host-owned object (DOM node, canvas, layer handle...). Never serialized. */
export type HostTarget = unknown;

export interface AnimationSessionInput {
  artifact: NodeArtifact;
  target: HostTarget;
  assets: AssetResolver;
}

export interface AnimationSession {
  readonly frameCount: number;
  seek(frame: number): void | Promise<void>;
  destroy(): void | Promise<void>;
}

export interface AnimationBackend {
  capabilities(): CapabilitySet;
  createSession(input: AnimationSessionInput): AnimationSession | Promise<AnimationSession>;
}
