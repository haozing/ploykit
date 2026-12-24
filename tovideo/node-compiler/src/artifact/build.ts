import type { AssetRef } from '../contract/assets.js';
import type { NodeArtifact } from '../contract/artifact.js';
import { capabilitySet } from '../contract/capabilities.js';
import type { ResolutionContext } from '../contract/context.js';
import type { Diagnostic } from '../contract/diagnostics.js';
import { canonicalizeJson } from '../contract/json.js';
import type { MotionPlan } from '../contract/motion.js';
import type { DefinitionRef, NodeSpec, ResolvedScene } from '../contract/node.js';
import type { Capability } from '../contract/capabilities.js';
import type { ResolvedTemporalPlan, TemporalWindow } from '../contract/temporal.js';
import { ARTIFACT_PROTOCOL_VERSION } from '../contract/version.js';
import { createBoundary } from './boundary.js';
import { buildProvenance } from './provenance.js';
import { ArtifactError, validateArtifact } from './snapshot.js';

/**
 * Structural input assembled by the composition root. Artifact must not import
 * the solver: it only knows the contract shapes it publishes.
 */
export interface ArtifactPipeline {
  scene: ResolvedScene;
  temporal: ResolvedTemporalPlan;
  motion: MotionPlan;
  events: Record<string, TemporalWindow>;
  enterWindow: TemporalWindow;
  capabilities: Capability[];
  shapeVersions: Record<string, string>;
  diagnostics: Diagnostic[];
}

export interface BuildArtifactInput {
  spec: NodeSpec;
  context: ResolutionContext;
  pipeline: ArtifactPipeline;
  /** Flattened requirements of every descendant artifact (deduped here). */
  inheritedRequirements: Capability[];
  /** Anchors/events the root definition declares as public. */
  boundary: {
    anchors: string[];
    events: string[];
    /** Dynamic event namespaces such as `step.*`. */
    eventPatterns?: string[];
    /** Resolved point values for trusted template publications. */
    namedAnchors?: Record<string, import('../contract/spatial.js').SpatialPoint>;
  };
  algorithmSetVersion: string;
  /** Resolved layout implementation, e.g. `flow-overlay@v1`. */
  layoutVersion: string;
  /** Definition actually instantiated by the parent, recorded in provenance. */
  definitionRef: DefinitionRef;
  diagnostics: Diagnostic[];
}

function readyAssets(context: ResolutionContext): AssetRef[] {
  return Object.values(context.assets.assets)
    .filter((asset) => asset.status === 'ready')
    // Code-unit order is locale/ICU independent, so the artifact hash stays
    // stable across machines.
    .sort((left, right) => (left.assetId < right.assetId ? -1 : left.assetId > right.assetId ? 1 : 0))
    .map((asset) => ({
      assetId: asset.assetId,
      mimeType: asset.mimeType,
      hash: asset.hash,
      ...(asset.intrinsicSize !== undefined ? { intrinsicSize: { ...asset.intrinsicSize } } : {}),
      ...(asset.media !== undefined
        ? {
          media: {
            durationSeconds: { ...asset.media.durationSeconds },
            hasAudio: asset.media.hasAudio,
            ...(asset.media.sourceFrameRate !== undefined
              ? { sourceFrameRate: { ...asset.media.sourceFrameRate } }
              : {}),
          },
        }
        : {}),
    }));
}

/**
 * Assembles the only object a backend or parent node ever consumes. The result
 * is verified to survive a real JSON round trip before it leaves the compiler.
 * Child artifacts are NOT embedded: they are published as separate bundles and
 * only their requirements are inherited here.
 */
export function buildArtifact(input: BuildArtifactInput): NodeArtifact {
  const { spec, context, pipeline } = input;
  // A backend that renders this node recursively must also satisfy every
  // descendant's requirements, so they are merged into the parent's contract.
  const requirements = capabilitySet([
    ...pipeline.capabilities,
    ...input.inheritedRequirements,
  ]).required;

  const availableEvents: Record<string, { start: number; end: number }> = { ...pipeline.events };
  for (const [name, window] of Object.entries(pipeline.temporal.windows)) {
    if (availableEvents[name] === undefined) {
      availableEvents[name] = { start: window.start, end: window.end };
    }
  }
  for (const [name, instant] of Object.entries(pipeline.temporal.instants)) {
    if (availableEvents[name] === undefined) {
      availableEvents[name] = { start: instant, end: instant };
    }
  }

  const artifact: NodeArtifact = {
    protocolVersion: ARTIFACT_PROTOCOL_VERSION,
    nodeId: spec.nodeId,
    scene: pipeline.scene,
    temporal: {
      frameRate: { ...pipeline.temporal.frameRate },
      frameCount: pipeline.temporal.frameCount,
      windows: Object.fromEntries(
        Object.entries(pipeline.temporal.windows).map(([name, window]) => [name, { start: window.start, end: window.end }]),
      ),
      instants: { ...pipeline.temporal.instants },
    },
    motion: pipeline.motion,
    boundary: createBoundary({
      viewport: pipeline.scene.viewport,
      frameRate: context.frameRate,
      frameCount: pipeline.motion.frameCount,
      enter: pipeline.enterWindow,
      capabilities: capabilitySet(requirements),
      anchorNames: input.boundary.anchors,
      eventNames: input.boundary.events,
      ...(input.boundary.eventPatterns !== undefined ? { eventPatterns: input.boundary.eventPatterns } : {}),
      ...(input.boundary.namedAnchors !== undefined ? { namedAnchors: input.boundary.namedAnchors } : {}),
      availableEvents,
    }),
    assets: readyAssets(context),
    requirements,
    diagnostics: [...input.diagnostics],
    provenance: buildProvenance({
      spec,
      context,
      definitionRef: input.definitionRef,
      algorithmSetVersion: input.algorithmSetVersion,
      layoutVersion: input.layoutVersion,
      shapeDefinitionVersions: pipeline.shapeVersions,
    }),
  };

  // One canonical value crosses the ABI: sorted keys and no -0. Then the
  // compiler proves its own output parses, so an invalid artifact can never be
  // returned as a success.
  const canonical = canonicalizeJson(artifact) as unknown as NodeArtifact;
  const errors = validateArtifact(canonical).filter((item) => item.severity === 'error');
  if (errors.length > 0) {
    throw new ArtifactError('COMPILER_ARTIFACT_INVALID', `Compiler produced an invalid artifact: ${errors[0]?.message ?? 'unknown error'}`);
  }
  return canonical;
}
