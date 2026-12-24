/**
 * Single source of truth for the semantic vocabulary shared by the contract,
 * the semantic validator and the solver pipeline.
 *
 * The `as const` arrays are the runtime authority (validation, iteration); the
 * derived types are the compile-time authority. This module is a leaf: it
 * imports nothing, so every contract module may depend on it.
 */

export const ELEMENT_KINDS = ['rect', 'ellipse', 'text', 'image', 'video', 'shape', 'path'] as const;
export type ElementKind = (typeof ELEMENT_KINDS)[number];

/**
 * Closed line-boil algorithm identifiers. The artifact records which algorithm
 * produced the per-frame wobble so a backend never guesses a different one.
 */
export const LINE_BOIL_ALGORITHMS = ['boil-polyline@v1'] as const;
export type LineBoilAlgorithm = (typeof LINE_BOIL_ALGORITHMS)[number];
export const LINE_BOIL_ALGORITHM: LineBoilAlgorithm = 'boil-polyline@v1';

/**
 * Backend capability identifiers. This array is the runtime authority: the
 * artifact schema and the SPI contract suite both validate against it.
 */
export const CAPABILITIES = [
  'rect',
  'ellipse',
  'text',
  'image',
  'svg-path',
  'affine-transform',
  'text-metrics',
  'rough-path',
  'stroke-draw',
  'line-boil',
  'video-frame-sampling',
  'video-playback',
] as const;
export type Capability = (typeof CAPABILITIES)[number];

/** Phases a diagnostic may belong to. */
export const DIAGNOSTIC_PHASES = [
  'intent',
  'definition',
  'layout',
  'boundary',
  'context',
  'spatial',
  'temporal',
  'motion',
  'capability',
  'backend',
] as const;
export type DiagnosticPhase = (typeof DIAGNOSTIC_PHASES)[number];

export const DIAGNOSTIC_SEVERITIES = ['error', 'warning', 'info'] as const;
export type DiagnosticSeverity = (typeof DIAGNOSTIC_SEVERITIES)[number];

/**
 * Style color tokens. Intent may only name a token or a strict hex literal;
 * arbitrary CSS never enters the language.
 */
export const COLOR_TOKENS = ['text', 'stroke', 'accent', 'surface', 'background', 'muted'] as const;
export type ColorToken = (typeof COLOR_TOKENS)[number];

/** Font roles bound by a style profile; the intent never names a font file. */
export const FONT_TOKENS = ['sans', 'serif', 'mono', 'hand'] as const;
export type FontToken = (typeof FONT_TOKENS)[number];

/** Semantic typography roles. */
export const TEXT_STYLES = ['display', 'title', 'body', 'label', 'caption'] as const;
export type TextStyleName = (typeof TEXT_STYLES)[number];

/**
 * Semantic spacing scales. A scale is a request; the active style owns the
 * concrete pixel table. Numbers remain the explicit design-unit escape hatch.
 */
export const SPACING_SCALES = ['tight', 'normal', 'loose'] as const;
export type SpacingScale = (typeof SPACING_SCALES)[number];

/** Semantic corner-radius roles. Resolved by the active style. */
export const RADIUS_TOKENS = ['none', 'card', 'pill'] as const;
export type RadiusToken = (typeof RADIUS_TOKENS)[number];

/** Semantic stroke-weight roles. Resolved by the active style. */
export const STROKE_TOKENS = ['hairline', 'regular', 'bold'] as const;
export type StrokeToken = (typeof STROKE_TOKENS)[number];

/** Root layout modes. `free` is the explicit pixel escape hatch. */
export const LAYOUT_MODES = ['flow', 'overlay', 'grid', 'free'] as const;
export type LayoutMode = (typeof LAYOUT_MODES)[number];

/**
 * Semantic layout algorithm selected by the Algorithm Set. The intent never
 * names an implementation; projects swap compositions by version.
 */
export const LAYOUT_ALGORITHM = 'flow-overlay';

export const FLOW_DIRECTIONS = ['row', 'column'] as const;
export type FlowDirection = (typeof FLOW_DIRECTIONS)[number];

/** Cross-axis alignment in a flow layout. */
export const CROSS_ALIGNS = ['start', 'center', 'end', 'stretch'] as const;
export type CrossAlign = (typeof CROSS_ALIGNS)[number];

/** Main-axis distribution in a flow layout. */
export const MAIN_JUSTIFIES = ['start', 'center', 'end', 'space-between'] as const;
export type MainJustify = (typeof MAIN_JUSTIFIES)[number];

/** `between` placement uses a main-axis position, not a nine-point anchor. */
export const BETWEEN_ALIGNS = ['center', 'start', 'end'] as const;
export type PlacementBetweenAnchor = (typeof BETWEEN_ALIGNS)[number];

/** Nine-position anchors for overlay placement. */
export const PLACEMENT_ANCHORS = [
  'center',
  'top',
  'bottom',
  'left',
  'right',
  'top-left',
  'top-right',
  'bottom-left',
  'bottom-right',
] as const;
export type PlacementAnchor = (typeof PLACEMENT_ANCHORS)[number];

/** Grid track span vocabulary. */
export const GRID_SPANS = ['single', 'double', 'full'] as const;
export type GridSpan = (typeof GRID_SPANS)[number];

/** Preferred side for `place.near` candidates. */
export const PLACEMENT_SIDES = ['above', 'below', 'left', 'right', 'auto'] as const;
export type PlacementSide = (typeof PLACEMENT_SIDES)[number];

/**
 * Ordinal size scales. A scale is a request ("larger than medium"), not a
 * pixel promise: the layout resolver maps it to the current content box.
 */
export const SIZE_SCALES = ['small', 'medium', 'large'] as const;
export type SizeScale = (typeof SIZE_SCALES)[number];

/**
 * Per-axis size vocabulary. `auto` follows intrinsic content, `fill` consumes
 * available space, and `small/medium/large` are relative magnitudes resolved
 * by the layout policy. Numbers remain the explicit design-unit escape hatch.
 */
export const SIZE_KEYWORDS = ['auto', 'fill', ...SIZE_SCALES] as const;
export type SizeKeyword = (typeof SIZE_KEYWORDS)[number];

/**
 * Semantic role of an element. `important-content` obstacle collection uses
 * it: title/label/data are obstacles by default, decoration/background are not.
 */
export const ELEMENT_ROLES = ['title', 'label', 'data', 'decoration', 'background'] as const;
export type ElementRole = (typeof ELEMENT_ROLES)[number];

/** Text alignment inside its frame. */
export const ALIGNS = ['left', 'center', 'right'] as const;
export type TextAlign = (typeof ALIGNS)[number];

/** How an image fills its frame. */
export const FITS = ['contain', 'cover', 'fill'] as const;
export type Fit = (typeof FITS)[number];

/** `auto` is a selection instruction, not a resolved anchor name. */
export const ANCHORS = ['left', 'right', 'top', 'bottom', 'auto'] as const;
export type AnchorName = (typeof ANCHORS)[number];

/** Motion pace profile selected by style and intent. */
export const MOTION_MOODS = ['calm', 'normal', 'lively'] as const;
export type MotionMood = (typeof MOTION_MOODS)[number];

/** Motion preset registry names. */
export const MOTION_PRESETS = [
  'fade-in',
  'fade-out',
  'draw',
  'flash-in',
  'slide-in',
  'slide-out',
  'pop-in',
  'pop-out',
  'typewriter',
  'word-reveal',
  'stagger-in',
  'pulse',
  'move-to',
  'zoom-to',
] as const;
export type MotionPresetName = (typeof MOTION_PRESETS)[number];

/** Visual stroke treatment selected by a style profile. */
export const STROKE_STYLES = ['clean', 'rough', 'sketch', 'marker'] as const;
export type StrokeStyle = (typeof STROKE_STYLES)[number];

/** Surface texture treatment selected by a style profile. */
export const TEXTURE_STYLES = ['none', 'paper', 'grain'] as const;
export type TextureStyle = (typeof TEXTURE_STYLES)[number];

/** Motion interpolation character. */
export const EASINGS = ['smooth', 'springy', 'stepped'] as const;
export type Easing = (typeof EASINGS)[number];

/**
 * Interpolation between two MotionTrack keys. Closed for now: every backend
 * must implement exactly this curve. Adding a value here is an artifact
 * protocol change, not an implementation detail.
 */
export const MOTION_TRACK_EASINGS = ['linear'] as const;
export type MotionTrackEasing = (typeof MOTION_TRACK_EASINGS)[number];

/** Per-frame motion texture; `line-boil` is generated by the backend. */
export const MOTION_TEXTURES = ['stable', 'subtle-wobble', 'line-boil'] as const;
export type MotionTexture = (typeof MOTION_TEXTURES)[number];

/** Relation kinds understood by the semantic layer. */
export const RELATION_KINDS = ['connect', 'callout', 'highlight-region', 'compare-bracket'] as const;
export type RelationKind = (typeof RELATION_KINDS)[number];

/**
 * Controlled relation render policy. These are implementation strategies the
 * compiler resolves into explicit artifact fields; they never carry pixels or
 * geometry authored by an Agent.
 */
export const STROKE_PATTERNS = ['solid', 'dashed'] as const;
export type StrokePattern = (typeof STROKE_PATTERNS)[number];

export const MARKER_MODES = ['none', 'arrow'] as const;
export type MarkerMode = (typeof MARKER_MODES)[number];

/** Line-to-line crossing strategy; node/text obstacle avoidance is separate. */
export const CROSSING_POLICIES = ['avoid', 'allow'] as const;
export type CrossingPolicy = (typeof CROSSING_POLICIES)[number];

/** Quantization applied when converting seconds to whole frames. */
export const QUANTIZATIONS = ['round', 'floor', 'ceil', 'error'] as const;
export type Quantization = (typeof QUANTIZATIONS)[number];

/**
 * Registry algorithm names shared by semantic normalization and the solver
 * pipeline. These are contract names, never implementation module names.
 */
export const CONNECT_ALGORITHM = 'connect' as const;
export const TIMELINE_DAG_ALGORITHM = 'timeline-dag' as const;
