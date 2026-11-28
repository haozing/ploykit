import type { Capability } from '../contract/capabilities.js';
import type { ResolutionContext } from '../contract/context.js';
import type { Diagnostic, Outcome } from '../contract/diagnostics.js';
import type { MotionExtent, MotionFragment, MotionPresetName } from '../contract/motion.js';
import type { ResolvedElement, LayoutPlan, NodeSpec, RelationPart, SceneModel, SceneRelation } from '../contract/node.js';
import type { Rational } from '../contract/rational.js';
import type { ResolvedAnchorName, SpatialFrame, SpatialPath, SpatialPoint } from '../contract/spatial.js';
import type { ExpandedStyle, MotionMood, SpatialPolicy, StyleRef } from '../contract/style.js';
import type { ResolvedTemporalPlan, TemporalExtent, TemporalSpec, TemporalWindow } from '../contract/temporal.js';

/**
 * What a relation may anchor to: a primitive element's frame, or a child
 * instance's public boundary. Custom anchors (from a boundary) override the
 * implicit frame anchors.
 */
export interface ConnectorTarget {
  id: string;
  frame: SpatialFrame;
  anchors?: Readonly<Record<string, SpatialPoint>>;
}

/**
 * A layout resolver owns every frame in the node. It receives the measured
 * content and the expanded style policy, and never draws or animates.
 */
export interface LayoutSolveInput {
  spec: NodeSpec;
  context: ResolutionContext;
  style: ExpandedStyle;
}

export type LayoutResolver = (input: LayoutSolveInput) => Outcome<LayoutPlan>;

export interface RelationSolveInput {
  relation: SceneRelation;
  scene: SceneModel;
  /** Elements already placed by the spatial stage; the resolver never measures. */
  elements: ResolvedElement[];
  /** Unified anchor targets (elements + black-box instances). */
  targets: ConnectorTarget[];
  /**
   * Paths of already solved relations this relation must not cross. The
   * spatial stage only fills this for `crossing: 'avoid'` and only with
   * relations that do not share an endpoint (they may legitimately meet).
   */
  avoidPaths?: readonly SpatialPath[];
  context: ResolutionContext;
  policy: SpatialPolicy;
}

/**
 * The composable spatial answer of a relation. Parts are node-local objects:
 * connector/leader paths, highlight/bracket regions and measured text. A
 * relation resolver never emits temporal windows; animation is a separate
 * stage.
 */
export interface RelationSolveValue {
  parts: RelationPart[];
  /** Named public geometry (points or frames), stable for parents/adapters. */
  anchors?: Record<string, SpatialPoint | SpatialFrame>;
  /** Optional connector arc length; derived from the first path when absent. */
  length?: number;
  bbox: SpatialFrame;
  capabilities: Capability[];
}

/**
 * v1 relation output kept as a compatibility input. It is normalized to a
 * single `path` part, never retained as a second relation protocol.
 */
export interface LegacyRelationSolveValue {
  path: SpatialPath;
  /** Standard side, or `auto` for a named public point anchor. */
  fromAnchor: ResolvedAnchorName | 'auto';
  toAnchor: ResolvedAnchorName | 'auto';
  length: number;
  bbox: SpatialFrame;
  capabilities: Capability[];
}

export type RelationResolveOutput = RelationSolveValue | LegacyRelationSolveValue;

export type RelationResolver = (input: RelationSolveInput) => Outcome<RelationResolveOutput>;

export interface TemporalSolveInput {
  spec: TemporalSpec;
  frameRate: Rational;
  extents: Record<string, TemporalExtent>;
  motions: Record<string, MotionExtent>;
}

export type TemporalResolver = (input: TemporalSolveInput) => Outcome<ResolvedTemporalPlan>;

export interface MotionEstimateInput {
  target: string;
  frameRate: Rational;
  style: ExpandedStyle;
  /** Present for path-based presets such as draw. */
  pathLength?: number;
  minFrames?: number;
  maxFrames?: number;
}

export interface MotionCompileInput {
  target: string;
  window: TemporalWindow;
  frameRate: Rational;
  style: ExpandedStyle;
  pathLength?: number;
  minFrames?: number;
  maxFrames?: number;
}

export interface MotionPreset {
  readonly name: MotionPresetName;
  readonly version: string;
  estimate(input: MotionEstimateInput): MotionExtent;
  compile(input: MotionCompileInput): Outcome<MotionFragment>;
  capabilities(input: MotionCompileInput): Capability[];
}

export interface StyleExpandInput {
  styleRef: StyleRef;
  motionMood: MotionMood;
}

export type StyleExpander = (input: StyleExpandInput) => Outcome<ExpandedStyle>;

export class RegistryError extends Error {
  override readonly name = 'RegistryError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

/** Diagnostic helper so registry failures speak the same language as solvers. */
export function registryDiagnostic(code: string, path: string, message: string, detail?: string): Diagnostic {
  return {
    code,
    phase: 'capability',
    severity: 'error',
    path,
    message,
    ...(detail !== undefined ? { detail } : {}),
  };
}
