import type { AssetRef } from './assets.js';
import type { PublicNodeBoundary } from './boundary.js';
import type { Capability } from './capabilities.js';
import type { Diagnostic } from './diagnostics.js';
import type { MeasurementProviderIdentity } from './measurements.js';
import type { MotionPlan } from './motion.js';
import type { ResolvedScene } from './node.js';
import type { ResolvedTemporalPlan } from './temporal.js';

export type { PublicNodeBoundary } from './boundary.js';

export interface PlanProvenance {
  intentSpecVersion: string;
  nodeDefinitionVersions: Record<string, string>;
  algorithmSetVersion: string;
  /** Resolved layout implementation, e.g. `flow-overlay@v1`. */
  layoutVersion: string;
  /** Shape implementations actually used, name -> version. */
  shapeDefinitionVersions: Record<string, string>;
  styleVersion: string;
  contextHash: string;
  assetSnapshotHash: string;
  /** Which measurement implementation and font set produced the text metrics. */
  measurement: MeasurementProviderIdentity;
}

/**
 * The only result a backend or an upper layer needs to consume. It never
 * contains backend targets, functions or environment objects.
 *
 * A node artifact is a LEAF: it describes one node only. Child nodes are
 * published separately as `ArtifactBundle`s, so the parent's identity never
 * depends on a child's internal implementation — only on the child's public
 * boundary (see `SceneInstance.boundaryHash`).
 */
export interface NodeArtifact {
  protocolVersion: string;
  nodeId: string;
  scene: ResolvedScene;
  temporal: ResolvedTemporalPlan;
  motion: MotionPlan;
  boundary: PublicNodeBoundary;
  assets: AssetRef[];
  requirements: Capability[];
  diagnostics: Diagnostic[];
  provenance: PlanProvenance;
}

/**
 * Recursive publication unit: one node artifact plus the bundles of its direct
 * child instances. `children[i]` always belongs to `artifact.scene.instances[i]`
 * (same order, same count).
 */
export interface ArtifactBundle {
  artifact: NodeArtifact;
  /** Ordered identically to `artifact.scene.instances`. */
  children: ArtifactBundle[];
}

export type CompileResult =
  | {
    readonly ok: true;
    readonly artifact: NodeArtifact;
    /** Direct child bundles, ordered like `artifact.scene.instances`. */
    readonly children: ArtifactBundle[];
    readonly diagnostics: Diagnostic[];
  }
  | { readonly ok: false; readonly errors: Diagnostic[]; readonly diagnostics: Diagnostic[] };
