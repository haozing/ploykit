import type {
  ARTIFACT_PROTOCOL_VERSION,
  SUPPORTED_INTENT_SPEC_VERSIONS,
} from 'semantic-node-compiler';
import type {
  AlgorithmRegistrySet,
  NodeDefinitionRegistry,
  ShapeDefinitionRegistry,
  SemanticDeclaration,
} from 'semantic-node-compiler/algorithms';

/** Algorithm families whose selections a composed Algorithm Set can extend. */
export const ALGORITHM_FAMILIES = ['layout', 'relation', 'temporal', 'motion', 'style'] as const;

export type AlgorithmFamily = (typeof ALGORITHM_FAMILIES)[number];

/**
 * Algorithm selections a pack contributes on top of the baseline set. Only
 * `layout/relation/temporal/motion/style` may appear; names and versions are
 * the same strings used by the corresponding algorithm registry.
 */
export interface PartialAlgorithmSelections {
  layout?: Record<string, string>;
  relation?: Record<string, string>;
  temporal?: Record<string, string>;
  motion?: Record<string, string>;
  style?: Record<string, string>;
}

/**
 * The single registration boundary. Packs may only touch these three
 * registries; they never receive a compiler, an Asset/Measurement provider,
 * a transition registry or the resolved world. Video-level concepts such as
 * transitions are owned by the host, not by this protocol.
 */
export interface PackRegistrationContext {
  algorithms: AlgorithmRegistrySet;
  definitions: NodeDefinitionRegistry;
  shapes: ShapeDefinitionRegistry;
  /** Version of the composed set created by `composeNodePacks`. */
  algorithmSetVersion?: string;
  /** Baseline whose selections are extended. */
  baseAlgorithmSetVersion?: string;
}

/**
 * The only pack assembly protocol. A pack is plain data plus one synchronous
 * registration function; there is no runtime module loading.
 */
export interface NodeExtensionPack {
  manifest: {
    name: string;
    version: string;
    description: string;
    /** Protocol versions this pack was compiled against; derived from core. */
    requiredProtocol: {
      intent: (typeof SUPPORTED_INTENT_SPEC_VERSIONS)[number];
      artifact: typeof ARTIFACT_PROTOCOL_VERSION;
    };
    provides: SemanticDeclaration[];
  };
  /**
   * Algorithm selections this pack contributes (additions/overrides only).
   * The composed set starts from the baseline set.
   */
  algorithms?: PartialAlgorithmSelections;
  register(context: PackRegistrationContext): void;
}

export type NodePackManifest = NodeExtensionPack['manifest'];

/** Stable error surface for pack assembly failures. */
export class PackError extends Error {
  override readonly name = 'PackError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(`${code}: ${message}`);
    this.code = code;
  }
}
