import type { JsonObject } from './json.js';
import type { MediaMetadata } from './assets.js';
import type { PublicNodeBoundary } from './boundary.js';
import type { MotionPresetName } from './motion.js';
import type { ResolvedAnchorName, SpatialFrame, SpatialPath, SpatialPoint } from './spatial.js';
import type { NodeIntent, NodePublicationIntent, PlacementIntent, RelationLabelAlign, RelationLabelSide, SizeIntent } from './intent.js';
import type { Paint, StyleRef } from './style.js';
import type { RelationRenderSpec } from './relation-render.js';
import type { TemporalSpec } from './temporal.js';
import type {
  CrossingPolicy,
  CrossAlign,
  ElementKind,
  ElementRole,
  Fit,
  FlowDirection,
  GridSpan,
  LayoutMode,
  LineBoilAlgorithm,
  MainJustify,
  MarkerMode,
  MotionMood,
  MotionTexture,
  RadiusToken,
  RelationKind,
  SpacingScale,
  StrokeStyle,
  StrokePattern,
  StrokeToken,
  TextAlign,
  TextStyleName,
  TextureStyle,
} from './vocabulary.js';

export interface DefinitionRef {
  name: string;
  version: string;
}

/** Spec-level paint: a token or literal that the style solver resolves. */
export interface ElementStyle {
  fill?: Paint;
  stroke?: Paint;
  /** Numbers win; a token resolves through the active style's stroke table. */
  strokeWidth?: number | StrokeToken;
  /** Numbers win; a token resolves through the active style's radius table. */
  radius?: number | RadiusToken;
  textStyle?: TextStyleName;
  align?: TextAlign;
}

/** Artifact-level style: every token is resolved to a concrete value. */
export interface ResolvedElementStyle {
  fill?: string;
  stroke?: string;
  strokeWidth?: number;
  radius?: number;
  fontSize?: number;
  fontFamily?: string;
  lineHeight?: number;
  align?: TextAlign;
}

/**
 * Normalized root layout. Spacing values may still be semantic scales; the
 * layout solver resolves them once per container against the active style.
 */
export interface SpecLayout {
  mode: LayoutMode;
  direction: FlowDirection;
  gap: number | SpacingScale;
  padding: number | SpacingScale;
  align: CrossAlign;
  justify: MainJustify;
}

/** Normalized group layout; v4 containers are flow-only. */
export interface SpecGroupLayout {
  mode: 'flow';
  direction: FlowDirection;
  gap: number | SpacingScale;
  padding: number | SpacingScale;
  align: CrossAlign;
  justify: MainJustify;
}

export type ElementContent =
  | { type: 'text'; text: string }
  | { type: 'image'; asset: string; fit: Fit }
  | { type: 'video'; asset: string; fit: Fit }
  | { type: 'shape'; shape: string; inputs: JsonObject }
  | { type: 'path'; points: SpatialPoint[]; closed: boolean };

/**
 * Normalized, still-unsolved element. `frame` is only present in the `free`
 * escape hatch; flow/overlay layouts solve it later.
 */
export interface SpecElement {
  id: string;
  kind: ElementKind;
  role: ElementRole;
  size: SizeIntent;
  place?: PlacementIntent;
  frame?: SpatialFrame;
  content?: ElementContent;
  style: ElementStyle;
  span?: GridSpan;
}

export interface RelationStyle {
  stroke?: Paint;
  strokeWidth?: number | StrokeToken;
}

/** A relation label after defaults: every field is explicit. */
export interface RelationLabelSpec {
  text: string;
  textStyle: TextStyleName;
  align: RelationLabelAlign;
  side: RelationLabelSide;
}

export interface SpecRelation {
  id: string;
  /** Semantic relation name, also the registry key. */
  kind: RelationKind;
  /** Algorithm selected for this relation; defaults to `kind`. */
  algorithm: string;
  from: { ref: string; anchor: string };
  to: { ref: string; anchor: string };
  target?: { ref: string; anchor: string };
  text?: string;
  preferred?: 'above' | 'below' | 'left' | 'right';
  shape?: 'rect' | 'ellipse';
  avoidImportant: boolean;
  avoidFrames: SpatialFrame[];
  style: RelationStyle;
  render: RelationRenderSpec;
  label?: RelationLabelSpec;
}

export interface SpecMotion {
  id: string;
  preset: MotionPresetName;
  targets: string[];
  /** Named window in the temporal spec that defines this motion's budget. */
  window: string;
  minFrames?: number;
  maxFrames?: number;
}

/** Normalized black-box child declaration, before child compilation. */
export interface SpecInstance {
  id: string;
  definition: DefinitionRef;
  size: SizeIntent;
  place?: PlacementIntent;
  frame?: SpatialFrame;
  /** Parent-local frame where the child's local frame 0 is placed. */
  frameOffset: number;
  inputs: JsonObject;
  /** Style name override; the version always comes from the Algorithm Set. */
  style?: { name: string };
  span?: GridSpan;
  /** Agent-provided slot contents for the template this instance expands. */
  slots?: Record<string, NodeIntent>;
  /**
   * Trusted template slot placeholder. When present the instance compiles its
   * slot intent at the layout frame instead of going through a definition
   * template; the definition ref names the slot content's definition for
   * provenance and boundary declaration.
   */
  slot?: { name: string; intent: NodeIntent };
}

/**
 * A normalized layout container. Its `childIds` preserve declaration order
 * inside the group; groups themselves are not drawable and never enter the
 * scene element list.
 */
export interface SpecGroup {
  id: string;
  role: ElementRole;
  size: SizeIntent;
  place?: PlacementIntent;
  frame?: SpatialFrame;
  layout: SpecGroupLayout;
  childIds: string[];
  span?: GridSpan;
}

export interface NodeSpec {
  specVersion: string;
  /** Version the Agent wrote, kept separate from the compiler's Node Spec version. */
  intentSpecVersion: string;
  nodeId: string;
  definition: DefinitionRef;
  inputs: JsonObject;
  /** Trusted template publication: public point names -> internal anchors. */
  publication?: NodePublicationIntent;
  layout: SpecLayout;
  /** Declaration order of TOP-LEVEL element, instance and group ids. */
  childOrder: string[];
  elements: SpecElement[];
  relations: SpecRelation[];
  instances: SpecInstance[];
  groups: SpecGroup[];
  /** Container id -> parent id; null marks a top-level child. */
  parentOf: Record<string, string | null>;
  motions: SpecMotion[];
  timeline: TemporalSpec;
  style: StyleRef;
  motionMood: MotionMood;
}

/**
 * A compiled child as seen by the parent. It carries only the public boundary
 * mapped into parent coordinates; `inputs`, `style` and the child artifact hash
 * stay out so the parent can never depend on a child's internals.
 * `boundaryHash` identifies the mapped public boundary and is deterministic
 * across recompiles that keep the same boundary.
 */
export interface SceneInstance {
  id: string;
  definition: DefinitionRef;
  frame: SpatialFrame;
  frameOffset: number;
  /** Public boundary mapped into the parent's coordinates and frames. */
  boundary: PublicNodeBoundary;
  boundaryHash: string;
}

/** A spec element with its layout frame resolved. */
export interface SceneElement extends SpecElement {
  frame: SpatialFrame;
}

export interface SceneRelation {
  id: string;
  kind: 'connector';
  /** Resolved algorithm name; defaults to the semantic relation kind. */
  algorithm: string;
  from: { ref: string; anchor: string };
  to: { ref: string; anchor: string };
  target?: { ref: string; anchor: string };
  text?: string;
  preferred?: 'above' | 'below' | 'left' | 'right';
  shape?: 'rect' | 'ellipse';
  avoid: {
    includeImportant: boolean;
    extra: SpatialFrame[];
  };
  style: RelationStyle;
  render: RelationRenderSpec;
  /** Carried into spatial resolution so the label can be measured/placed. */
  label?: RelationLabelSpec;
}

export interface SceneModel {
  nodeId: string;
  viewport: { width: number; height: number };
  elements: SceneElement[];
  relations: SceneRelation[];
  instances: SceneInstance[];
}

/** Where a text element's final width came from. */
export type TextSlotSource = 'measured' | 'container' | 'explicit';

/** Final geometry produced by the layout stage; the only frame source. */
export interface LayoutPlan {
  /** Safe content box this resolver used; placement without `within` targets it. */
  contentBox: SpatialFrame;
  /** Frame for every frame-bearing child (elements, instances and groups). */
  frames: Record<string, SpatialFrame>;
  /** Final, possibly roughened path geometry keyed by element id. */
  paths: Record<string, { points: SpatialPoint[]; closed: boolean; length: number }>;
  /**
   * For text elements: whether the final width echoes the measurement, came
   * from a container slot, or was pinned explicitly. `solveLayoutWithRefinement`
   * only re-measures `container` slots. Filled by the layout resolver.
   */
  textSlots?: Record<string, TextSlotSource>;
}

export interface ResolvedTextContent {
  type: 'text';
  text: string;
  lines: { text: string; width: number }[];
  fontSize: number;
  fontFamily: string;
  lineHeight: number;
  align: TextAlign;
}

export interface ResolvedImageContent {
  type: 'image';
  assetId: string;
  fit: Fit;
  intrinsic: { width: number; height: number };
}

export interface ResolvedVideoContent {
  type: 'video';
  assetId: string;
  fit: Fit;
  intrinsic: { width: number; height: number };
  media: MediaMetadata;
}

export interface ResolvedPathContent {
  type: 'path';
  points: SpatialPoint[];
  closed: boolean;
  length: number;
}

/** A registered shape resolved to one or more node-local path pieces. */
export interface ResolvedShapeContent {
  type: 'shape';
  shape: string;
  version: string;
  paths: Array<{ points: SpatialPoint[]; closed: boolean }>;
  anchors: Record<string, SpatialPoint>;
}

export type ResolvedContent =
  | ResolvedTextContent
  | ResolvedImageContent
  | ResolvedVideoContent
  | ResolvedShapeContent
  | ResolvedPathContent;

export interface ResolvedElement {
  id: string;
  kind: ElementKind;
  role: ElementRole;
  frame: SpatialFrame;
  style: ResolvedElementStyle;
  content?: ResolvedContent;
}

export interface ResolvedEndpoint {
  ref: string;
  /** Chosen anchor; `auto` is resolved to a concrete side. */
  anchor: ResolvedAnchorName | 'auto';
}

/**
 * A relation label resolved to final geometry. Renderers reveal it once
 * `progress * length >= anchorLength`, so a label never precedes its line.
 */
export interface ResolvedRelationLabel {
  text: string;
  lines: { text: string; width: number }[];
  fontSize: number;
  fontFamily: string;
  lineHeight: number;
  align: TextAlign;
  /** Resolved #rrggbb text color; backends never guess it. */
  fill: string;
  frame: SpatialFrame;
  /** Arc length from `from` at which the label is anchored. */
  anchorLength: number;
}

/**
 * A relation is published as a set of parts, not a single path. Every part id
 * is node-local and stable; parents may reference the relation id, never a
 * backend-private object.
 */
export type RelationPathPartRole = 'connector' | 'leader';
export type RelationRegionPartRole = 'highlight' | 'bracket';

export interface RelationPathPart {
  type: 'path';
  id: string;
  path: SpatialPath;
  role: RelationPathPartRole;
}

export interface RelationRegionPart {
  type: 'region';
  id: string;
  frame: SpatialFrame;
  /** Closed primitive a backend can draw without interpreting a label. */
  shape: 'rect' | 'ellipse';
  role: RelationRegionPartRole;
}

export interface RelationTextPart {
  type: 'text';
  id: string;
  frame: SpatialFrame;
  text: string;
  textStyle: TextStyleName;
}

export type RelationPart = RelationPathPart | RelationRegionPart | RelationTextPart;

export interface ResolvedRelation {
  id: string;
  kind: 'connector';
  from: ResolvedEndpoint;
  to: ResolvedEndpoint;
  /** First path part (or a degenerate fallback) for path-only backends. */
  path: { points: SpatialPoint[] };
  /** The complete spatial answer: connector/leader paths, regions, text. */
  parts: RelationPart[];
  length: number;
  bbox: SpatialFrame;
  style: { stroke: string; strokeWidth: number };
  /** Resolved render strategy; every field is explicit in the Artifact. */
  strokePattern: StrokePattern;
  markerEnd: MarkerMode;
  crossing: CrossingPolicy;
  label?: ResolvedRelationLabel;
  degraded?: boolean;
}

export interface ResolvedStyleRecipe {
  stroke: StrokeStyle;
  texture: TextureStyle;
  motionTexture: MotionTexture;
  seed: number;
  /** Page background as a concrete #rrggbb value; backends must not invent one. */
  background: string;
  roughPath?: { amplitude: number; segments: number };
  lineBoil?: { algorithm: LineBoilAlgorithm; amplitude: number; cadence: number };
}

export interface ResolvedScene {
  viewport: { width: number; height: number };
  bounds: SpatialFrame;
  elements: ResolvedElement[];
  relations: ResolvedRelation[];
  instances: SceneInstance[];
  obstacles: SpatialFrame[];
  /** Extent the scene can occupy once motion overshoot is included. */
  motionEnvelope: SpatialFrame;
  /** Self-describing style recipe so an adapter never re-guesses the look. */
  style: ResolvedStyleRecipe;
}
