/**
 * Agent API surface.
 *
 * This entry is deliberately narrow: create a compiler, describe an intent,
 * pass a Node Context, read a Node Artifact. Solvers, registries, definition
 * factories, artifact storage and SPI ports live on their own subpaths:
 *
 * - `./algorithms`  Algorithm SDK (registries, contracts, definitions, helpers)
 * - `./artifacts`   Artifact serialization / validation / hashing / stores
 * - `./spi`         Backend SPI ports, capabilities and conformance suite
 * - `./testing`     Deterministic fakes for the SPI
 */

export {
  ARTIFACT_PROTOCOL_VERSION,
  DEFAULT_ALGORITHM_SET_VERSION,
  DEFAULT_DEFINITION_NAME,
  DEFAULT_DEFINITION_VERSION,
  DEFAULT_STYLE_NAME,
  DEFAULT_STYLE_VERSION,
  INTENT_SPEC_VERSION,
  NODE_SPEC_VERSION,
  SUPPORTED_INTENT_SPEC_VERSIONS,
} from './contract/version.js';

export type { JsonObject, JsonPrimitive, JsonValue } from './contract/json.js';
export {
  assertJsonSafe,
  canonicalizeJson,
  deepCloneJson,
  isPlainObject,
  JsonSafetyError,
  stableStringify,
} from './contract/json.js';

export type { Quantization, Rational } from './contract/rational.js';
export {
  framesToSeconds,
  isRational,
  rational,
  rationalEquals,
  rationalToNumber,
  RationalError,
  secondsToFrames,
} from './contract/rational.js';

export type { Anchors, AnchorName, ResolvedAnchorName, SpatialFrame, SpatialMap2D, SpatialPath, SpatialPoint } from './contract/spatial.js';
export type {
  FrameIndex,
  InstantIntent,
  MediaExtentIntent,
  ResolvedTemporalPlan,
  TemporalExtent,
  TemporalInstant,
  TemporalRef,
  TemporalSpec,
  TemporalWindow,
  TimelineEndIntent,
  TimelineIntent,
  WindowDuration,
  WindowIntent,
} from './contract/temporal.js';
export type { MotionExtent, MotionFragment, MotionKey, MotionPlan, MotionPresetName, MotionProperty, MotionSample, MotionTrack, MotionTrackEasing } from './contract/motion.js';
export {
  clampMotionTrack,
  composeLocalMotionTransform,
  composeMotionTransform,
  isTransformIdentity,
  motionDefault,
  MOTION_DEFAULTS,
  MOTION_PROPERTIES,
  MOTION_TRANSFORM_ORDER,
  MOTION_TRANSFORM_ORIGIN,
  MOTION_TRANSFORM_PROPERTIES,
  parseMotionTarget,
  sampleMotionPlan,
  sampleMotionTrack,
  trackTarget,
  unsupportedMotionTracks,
} from './contract/motion.js';

export type {
  ColorToken,
  CrossAlign,
  DegradationRule,
  Easing,
  ExpandedStyle,
  FlowDirection,
  FontToken,
  GroupLayoutDefaults,
  HexColor,
  LayoutMode,
  MainJustify,
  MotionMood,
  MotionPolicy,
  MotionTexture,
  Paint,
  PathScorePolicy,
  ResolvedGroupLayout,
  ResolvedLayout,
  SpatialPolicy,
  StrokeStyle,
  StyleEffects,
  StyleProfile,
  RadiusToken,
  SizeScale,
  SpacingScale,
  StrokeToken,
  StyleRef,
  StyleTokens,
  TextStyleName,
  TextStyleRole,
  TextureStyle,
} from './contract/style.js';
export { DEFAULT_GROUP_LAYOUT, DEFAULT_LAYOUT } from './contract/style.js';

export type { Capability, CapabilitySet } from './contract/capabilities.js';

export type { Diagnostic, DiagnosticInput, DiagnosticPhase, DiagnosticSeverity, Outcome } from './contract/diagnostics.js';
export { hasErrors, isError } from './contract/diagnostics.js';

export type { AssetIntrinsicSize, AssetRef, MediaMetadata } from './contract/assets.js';
export type { NodeContext, ResolutionContext } from './contract/context.js';

export type {
  ChildIntent,
  ConnectRelationIntent,
  ElementKind,
  ElementRole,
  EllipseIntent,
  EndpointIntent,
  FixedFrameIntent,
  GroupIntent,
  GroupLayoutIntent,
  ImageIntent,
  LayoutIntent,
  MotionIntent,
  NodeInstanceIntent,
  NodeIntent,
  PathIntent,
  PlacementIntent,
  PrimitiveElementIntent,
  RectIntent,
  RelationIntent,
  RelationLabelAlign,
  RelationLabelIntent,
  RelationLabelSide,
  SizeAxisIntent,
  SizeIntent,
  TextIntent,
  VideoIntent,
} from './contract/intent.js';
export { sizeAxisIntent } from './contract/intent.js';
export type {
  DefinitionRef,
  ElementContent,
  ElementStyle,
  NodeSpec,
  RelationLabelSpec,
  RelationPart,
  RelationPathPart,
  RelationPathPartRole,
  RelationRegionPart,
  RelationRegionPartRole,
  RelationStyle,
  RelationTextPart,
  ResolvedContent,
  ResolvedElement,
  ResolvedElementStyle,
  ResolvedEndpoint,
  ResolvedImageContent,
  ResolvedPathContent,
  ResolvedRelation,
  ResolvedRelationLabel,
  ResolvedScene,
  ResolvedStyleRecipe,
  ResolvedTextContent,
  SceneElement,
  SceneInstance,
  SceneModel,
  SceneRelation,
  SpecElement,
  SpecGroup,
  SpecInstance,
  SpecMotion,
  SpecRelation,
  TextSlotSource,
} from './contract/node.js';
export type { ArtifactBundle, NodeArtifact, PlanProvenance, PublicNodeBoundary, CompileResult } from './contract/artifact.js';

export type { CanvasInsets, CompilerDefaults, CompilerServices } from './compiler/types.js';
export type { CreateNodeCompilerOptions, NodeCompiler } from './compiler/create-compiler.js';
export { createNodeCompiler } from './compiler/create-compiler.js';
export { DEFAULT_COMPILER_DEFAULTS } from './compiler/defaults.js';
export { selectPublicEvents } from './artifact/boundary.js';
export { isPublicEventName, PUBLIC_EVENT_NAMES } from './contract/boundary.js';
export { sampleCubicBezier } from './solver/geometry/bezier.js';
export type { CubicBezier } from './solver/geometry/bezier.js';
export {
  RELATION_DASH_PATTERN,
  relationArrowPolygon,
  relationRevealOffset,
} from './contract/relation-render.js';
export type { RelationRenderPolicy, RelationRenderSpec } from './contract/relation-render.js';
export { normalizeRelationResult } from './solver/spatial/relation-parts.js';
export type { NormalizedRelationResult } from './solver/spatial/relation-parts.js';
export {
  ShapeDefinitionRegistry,
  ShapeRegistryError,
  validateShapeInputs,
} from './scene/shapes.js';
export type { ShapeDefinition } from './scene/shapes.js';
export {
  arrowShapeDefinition,
  badgeShapeDefinition,
  bracketShapeDefinition,
  createDefaultShapeRegistry,
} from './scene/shape-library.js';
export { createCalloutResolver } from './solver/spatial/callout-resolver.js';
export { createHighlightRegionResolver } from './solver/spatial/highlight-region-resolver.js';
export { createCompareBracketResolver } from './solver/spatial/compare-bracket-resolver.js';
