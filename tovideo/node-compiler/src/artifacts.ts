/**
 * Artifact utilities: serialization, validation, hashing and content-addressed
 * storage for Node Artifacts and recursive Artifact Bundles.
 *
 * This surface is separate from the Agent API (`.`) and from the Algorithm SDK
 * (`./algorithms`): a backend only needs the artifact protocol, not the
 * compiler or any solver.
 */

export type {
  ArtifactBundle,
  NodeArtifact,
  PlanProvenance,
  PublicNodeBoundary,
} from './contract/artifact.js';

export {
  ArtifactError,
  artifactHash,
  boundaryHash,
  bundleHash,
  MAX_BUNDLE_DEPTH,
  parseArtifact,
  parseBundle,
  serializeArtifact,
  serializeBundle,
  validateArtifact,
  validateBundle,
} from './artifact/snapshot.js';

export {
  createFileArtifactStore,
  createMemoryArtifactStore,
} from './artifact/store.js';
export type { ArtifactStore, FileArtifactStoreOptions } from './artifact/store.js';
