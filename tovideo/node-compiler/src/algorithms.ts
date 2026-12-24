/**
 * Algorithm SDK surface.
 *
 * Everything an algorithm author needs: the four registries and Algorithm
 * Sets, the resolver/preset/expander contracts, the shared vocabulary, node
 * definitions, the built-in algorithm factories and the geometry helpers they
 * are built from.
 *
 * The semantic compiler entry (`compileIntent`) is intentionally NOT here: it
 * is an internal stage of the Agent API, not an extension point.
 */

export type { AlgorithmSelections, AlgorithmSet, AlgorithmSetDefinition } from './registry/algorithm-set.js';
export { AlgorithmRegistrySet } from './registry/algorithm-set.js';
export { SEMANTIC_FAMILIES } from './contract/semantics.js';
export type {
  SemanticCapability,
  SemanticCapabilityCatalog,
  SemanticDeclaration,
  SemanticFamily,
} from './contract/semantics.js';
export { createDefaultAlgorithmRegistrySet } from './solver/default-algorithms.js';
export { LayoutResolverRegistry } from './registry/layout.js';
export { MotionPresetRegistry } from './registry/motion.js';
export { RelationResolverRegistry } from './registry/relation.js';
export { StyleRegistry } from './registry/style.js';
export { TemporalResolverRegistry } from './registry/temporal.js';

export type {
  ConnectorTarget,
  LayoutResolver,
  LayoutSolveInput,
  MotionCompileInput,
  MotionEstimateInput,
  MotionPreset,
  RelationResolver,
  RelationResolveOutput,
  RelationSolveInput,
  RelationSolveValue,
  LegacyRelationSolveValue,
  StyleExpandInput,
  StyleExpander,
  TemporalResolver,
  TemporalSolveInput,
} from './registry/contracts.js';
export { RegistryError, registryDiagnostic } from './registry/contracts.js';

export {
  ALIGNS,
  ANCHORS,
  CAPABILITIES,
  COLOR_TOKENS,
  CONNECT_ALGORITHM,
  CROSSING_POLICIES,
  CROSS_ALIGNS,
  ELEMENT_KINDS,
  ELEMENT_ROLES,
  FITS,
  FLOW_DIRECTIONS,
  FONT_TOKENS,
  LAYOUT_ALGORITHM,
  LAYOUT_MODES,
  LINE_BOIL_ALGORITHM,
  LINE_BOIL_ALGORITHMS,
  MAIN_JUSTIFIES,
  MARKER_MODES,
  MOTION_MOODS,
  MOTION_PRESETS,
  MOTION_TRACK_EASINGS,
  PLACEMENT_ANCHORS,
  QUANTIZATIONS,
  RADIUS_TOKENS,
  RELATION_KINDS,
  SIZE_KEYWORDS,
  SIZE_SCALES,
  SPACING_SCALES,
  STROKE_PATTERNS,
  STROKE_TOKENS,
  TEXT_STYLES,
  TIMELINE_DAG_ALGORITHM,
} from './contract/vocabulary.js';
export type {
  AnchorName,
  ColorToken,
  CrossingPolicy,
  CrossAlign,
  ElementKind,
  ElementRole,
  Fit,
  FlowDirection,
  FontToken,
  LayoutMode,
  LineBoilAlgorithm,
  MainJustify,
  MarkerMode,
  MotionMood,
  MotionPresetName,
  MotionTrackEasing,
  PlacementAnchor,
  Quantization,
  RadiusToken,
  RelationKind,
  SizeKeyword,
  SizeScale,
  SpacingScale,
  StrokePattern,
  StrokeToken,
  TextAlign,
  TextStyleName,
} from './contract/vocabulary.js';

export type {
  DefinitionTemplate,
  InputPropertySchema,
  InputPropertyType,
  NodeDefinition,
  NodeInputSchema,
} from './scene/definitions.js';
export {
  cardDefinition,
  createDefaultDefinitionRegistry,
  freeformDefinition,
  NodeDefinitionRegistry,
  SceneError,
} from './scene/definitions.js';

export { createFlowOverlayLayoutResolver } from './solver/layout/flow-overlay.js';
export { createConnectResolver } from './solver/spatial/connect-resolver.js';
export { createCalloutResolver } from './solver/spatial/callout-resolver.js';
export { createHighlightRegionResolver } from './solver/spatial/highlight-region-resolver.js';
export { createCompareBracketResolver } from './solver/spatial/compare-bracket-resolver.js';
export { normalizeRelationResult, primaryRelationPath } from './solver/spatial/relation-parts.js';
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
export { createTimelineDagResolver } from './solver/temporal/timeline-dag.js';
export { createFadeInPreset } from './solver/motion/fade-in.js';
export { createFlashInPreset } from './solver/motion/flash-in.js';
export { createDrawPreset } from './solver/motion/draw.js';
export { createDefaultStyleExpander } from './solver/style/default.js';
export { expandStyleRecipe, StyleRecipeError } from './solver/style/recipe.js';
export type { StyleRecipe } from './solver/style/recipe.js';
export {
  createBrandStyleExpander,
  createDarkStudioStyleExpander,
  createEditorialCleanStyleExpander,
  createTechnicalBlueprintStyleExpander,
} from './solver/style/explainer-styles.js';
export { createDesignerStyleExpander } from './solver/style/designer-style.js';
export type { DesignerStyleColors, DesignerStyleParams } from './solver/style/designer-style.js';
export { resolveRadius, resolveSpacing, resolveStroke } from './solver/style/tokens.js';
export { createHandDrawnStyleExpander, createHandDrawnZhStyleExpander } from './solver/style/hand-drawn.js';
export { createYellowHandDrawnStyleExpander } from './solver/style/yellow-hand-drawn.js';

export { anchorsOf, solveConnect } from './solver/spatial/connect.js';
export type { ConnectInput, ConnectValue } from './solver/spatial/connect.js';
export { sampleCubicBezier } from './solver/geometry/bezier.js';
export type { CubicBezier } from './solver/geometry/bezier.js';
export {
  RELATION_DASH_PATTERN,
  relationArrowPolygon,
  relationRevealOffset,
} from './contract/relation-render.js';
export type { RelationRenderPolicy, RelationRenderSpec } from './contract/relation-render.js';
export { createSeededRandom, randomBetween } from './solver/geometry/rng.js';
export { boilPolyline, roughPolyline, seedFrom } from './solver/geometry/rough.js';
export type { BoilOptions, RoughPathOptions } from './solver/geometry/rough.js';

export type {
  DegradationRule,
  Easing,
  ExpandedStyle,
  GroupLayoutDefaults,
  HexColor,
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
  StyleRef,
  StyleTokens,
  TextStyleRole,
  TextureStyle,
} from './contract/style.js';

export type {
  Diagnostic,
  DiagnosticInput,
  DiagnosticPhase,
  DiagnosticSeverity,
  Outcome,
} from './contract/diagnostics.js';
export {
  diagnostic,
  errorDiagnostic,
  hasErrors,
  infoDiagnostic,
  isError,
  warningDiagnostic,
} from './contract/diagnostics.js';

export type { Rational } from './contract/rational.js';
export {
  framesToSeconds,
  isRational,
  rational,
  rationalEquals,
  rationalToNumber,
  RationalError,
  secondsToFrames,
} from './contract/rational.js';

export type { Anchors, ResolvedAnchorName, SpatialFrame, SpatialMap2D, SpatialPath, SpatialPoint } from './contract/spatial.js';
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
export type {
  MotionExtent,
  MotionFragment,
  MotionKey,
  MotionPlan,
  MotionProperty,
  MotionTrack,
} from './contract/motion.js';
export { trackTarget } from './contract/motion.js';

export type {
  DefinitionRef,
  ElementContent,
  ElementStyle,
  NodeSpec,
  RelationLabelSpec,
  RelationStyle,
  ResolvedContent,
  ResolvedElement,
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
  SpecGroupLayout,
  SpecLayout,
  SpecInstance,
  SpecMotion,
  SpecRelation,
  TextSlotSource,
} from './contract/node.js';
export type { Capability, CapabilitySet } from './contract/capabilities.js';
