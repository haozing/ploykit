import type { NodeIntent } from '../contract/intent.js';
import type { AssetProvider } from '../spi/assets.js';
import type { MeasurementProvider } from '../spi/measurements.js';
import type { AlgorithmRegistrySet } from '../registry/algorithm-set.js';
import type { NodeDefinitionRegistry } from '../scene/definitions.js';
import type { ShapeDefinitionRegistry } from '../scene/shapes.js';
import type { CompileResult } from '../contract/artifact.js';
import type { MeasurementSnapshot, MeasuredText } from '../contract/measurements.js';
import type { DefinitionRef } from '../contract/node.js';
import type { MotionMood } from '../contract/style.js';
import type { SemanticCapabilityCatalog } from '../contract/semantics.js';

/** Serializable Agent-facing defaults, injected when the compiler is created. */
export interface CompilerDefaults {
  /** Fallback node definition name. */
  definition: string;
  motionMood: MotionMood;
  /**
   * Closed-surface totality (plan Task 11): when true, a computation failure
   * on the closed surface (`STRICT_TOTALITY_BLOCKERS` — the degraded warnings
   * whose output may be non-compliant) is an error and produces no artifact.
   * Semantic compromises (`SIZE_CLAMPED`, `MOTION_COMPRESSED`, …) stay
   * explicit warnings in every mode.
   */
  strictTotality: boolean;
}

/**
 * Host-injected canvas safe-band policy, in full-canvas pixels. The effective
 * authoring canvas becomes the inset content box: measurement, root template
 * expansion and layout solve inside it, and the solved plan is translated
 * back into full-canvas coordinates exactly once. Applies only at the root
 * compile (depth 0); child instances are laid out inside their own frame and
 * must never be inset twice. This is a canvas constraint, not a design token —
 * the style-level `LayoutPolicy` (solver/layout/policy.ts) owns design knobs.
 */
export interface CanvasInsets {
  top: number;
  right: number;
  bottom: number;
  left: number;
}

/**
 * Host services injected at construction time. They are deliberately NOT part
 * of Node Context: none of them is serializable or replayable. The compiler
 * snapshots and seals them at construction; they are never exposed.
 */
export interface CompilerServices {
  assets: AssetProvider;
  measurements: MeasurementProvider;
  algorithms: AlgorithmRegistrySet;
  definitions: NodeDefinitionRegistry;
  shapes: ShapeDefinitionRegistry;
  /** Frozen capability catalogs, one per Algorithm Set defined at construction. */
  catalogs: Readonly<Record<string, SemanticCapabilityCatalog>>;
  /** Optional root-level safe-band policy; frozen at construction. */
  canvasInsetPolicy?: CanvasInsets;
}

export interface BoundaryDeclaration {
  anchors: string[];
  /** Dynamic point namespaces such as `item.*`. */
  anchorPatterns?: string[];
  events: string[];
  /** Dynamic event namespaces such as `reveal.*`. */
  eventPatterns?: string[];
}

export interface NodeCompileInput {
  services: CompilerServices;
  defaults: CompilerDefaults;
  intent: unknown;
  context: unknown;
  /**
   * Public boundary declaration to publish for this node. Child compilation
   * passes the declaration of the definition instance the parent named; a root
   * compile falls back to the definition resolved from the spec.
   */
  boundaryDeclaration?: BoundaryDeclaration;
  /** Definition actually instantiated by the parent; root compiles omit it. */
  definitionRef?: DefinitionRef;
  /** True only for trusted DefinitionTemplate expansions (slot placeholders). */
  allowSlots?: boolean;
  /** True only for trusted DefinitionTemplate expansions (named publication). */
  allowPublish?: boolean;
  /** Agent-provided slot contents, keyed by placeholder name. */
  slotContents?: Record<string, NodeIntent>;
  /**
   * Text measurements from a previous attempt, keyed by element id. Only a
   * bounded retry after `TEXT_TRUNCATED` sets this; the root template receives
   * it as `DefinitionTemplateInput.measurements`.
   */
  templateMeasurements?: Readonly<Record<string, MeasuredText>>;
  /**
   * Called with the first-pass snapshot and after every successful refinement
   * (plus once on failure paths so the caller always has the last snapshot).
   * The compiler never retains the snapshot; this is the feedback channel the
   * bounded template retry reads.
   */
  onMeasurements?: (snapshot: MeasurementSnapshot) => void;
  /** Recursion bookkeeping for black-box children. */
  depth?: number;
  definitionStack?: string[];
}

export interface ChildCompileInput {
  instances: import('../contract/node.js').SpecInstance[];
  /** Layout-resolved frames for every child instance. */
  frames: Readonly<Record<string, import('../contract/spatial.js').SpatialFrame>>;
  parentContext: import('../contract/context.js').NodeContext;
  /** Resolved parent style, inherited by children that do not override it. */
  parentStyle: import('../contract/style.js').StyleRef;
  /** Style name -> version selected by the Algorithm Set. */
  styleVersions: Readonly<Record<string, string>>;
  services: CompilerServices;
  defaults: CompilerDefaults;
  definitionStack: string[];
  depth: number;
  /**
   * Injected recursion: the child loop never imports the node compiler. This
   * keeps the compiler modules acyclic and makes recursion explicit.
   */
  compileOne: (input: NodeCompileInput) => Promise<CompileResult>;
}
