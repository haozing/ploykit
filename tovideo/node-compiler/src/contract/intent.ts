import type { JsonObject } from './json.js';
import type { SpatialPoint } from './spatial.js';
import type { PointAnchorName } from './boundary.js';
import type { TimelineIntent, WindowDuration } from './temporal.js';
import type {
  CrossAlign,
  ElementRole,
  GridSpan,
  PlacementSide,
  Fit,
  FlowDirection,
  LayoutMode,
  MainJustify,
  MotionMood,
  MotionPresetName,
  PlacementAnchor,
  PlacementBetweenAnchor,
  RadiusToken,
  RelationKind,
  SizeKeyword,
  SpacingScale,
  StrokeToken,
  TextAlign,
  TextStyleName,
} from './vocabulary.js';
import type { Paint } from './style.js';
import type { RelationRenderPolicy } from './relation-render.js';

export type { ElementKind, ElementRole, MotionPresetName } from './vocabulary.js';

/** Absolute frame. Only legal in `layout.mode: 'free'`, the pixel escape hatch. */
export interface FixedFrameIntent {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** Per-axis size. Numbers are design units; `auto`/`fill` are solved. */
export type SizeAxisIntent = SizeKeyword | number;

/**
 * Semantic size. `auto` derives from content or the style's block default;
 * `fill` consumes the available axis; an object overrides one axis.
 */
export type SizeIntent =
  | SizeKeyword
  | {
    width?: SizeAxisIntent;
    height?: SizeAxisIntent;
  };

/** Reads one axis of a size intent; a bare keyword applies to both axes. */
export function sizeAxisIntent(size: SizeIntent, axis: 'width' | 'height'): SizeAxisIntent {
  if (typeof size === 'string') return size;
  return size[axis] ?? 'auto';
}

/**
 * Overlay placement. Without `within` the anchor is relative to the owning
 * container's content box; with `within` it is relative to an earlier
 * pre-order sibling's frame. `between` is flow-only and targets the gap
 * between two adjacent flow siblings.
 */
export interface PlacementIntent {
  /** Default `center`. With `between`, only center/start/end are legal. */
  at?: PlacementAnchor | PlacementBetweenAnchor;
  /** Earlier sibling id whose frame is the placement box. */
  within?: string;
  /** Two adjacent flow siblings whose gap is the placement box. */
  between?: [string, string];
  /** Anchor a candidate box relative to an already placed sibling. */
  near?: string;
  /** Preferred side for `near` candidates. Default `auto`. */
  side?: PlacementSide;
  /** Distance kept from the edges for corner/edge anchors. */
  inset?: number;
  offset?: {
    x?: number;
    y?: number;
  };
}

/** Root layout. Omitted means the default flow: column, gap 16, padding 24. */
export interface LayoutIntent {
  mode: LayoutMode;
  direction?: FlowDirection;
  /** Numbers are design units; scales resolve through the active style. */
  gap?: number | SpacingScale;
  padding?: number | SpacingScale;
  align?: CrossAlign;
  justify?: MainJustify;
}

/**
 * A group's own layout. v4 containers are flow-only: `overlay` and `free`
 * inside a group would require a second sizing/coordinate protocol.
 */
export interface GroupLayoutIntent {
  /** Optional; only `flow` is legal in v4. */
  mode?: 'flow';
  direction?: FlowDirection;
  gap?: number | SpacingScale;
  padding?: number | SpacingScale;
  align?: CrossAlign;
  justify?: MainJustify;
}

interface ElementIntentBase {
  id: string;
  role?: ElementRole;
  /** Semantic size; ignored by `path`, which is self-positioned geometry. */
  size?: SizeIntent;
  /** Overlay placement. Only legal in flow/overlay layouts. */
  place?: PlacementIntent;
  /** Absolute frame. Only legal in `layout.mode: 'free'`. */
  frame?: FixedFrameIntent;
  /** Grid mode track span; ignored by non-grid layouts. */
  span?: GridSpan;
}

export interface RectIntent extends ElementIntentBase {
  type: 'rect';
  fill?: Paint;
  stroke?: Paint;
  strokeWidth?: number | StrokeToken;
  radius?: number | RadiusToken;
}

export interface EllipseIntent extends ElementIntentBase {
  type: 'ellipse';
  fill?: Paint;
  stroke?: Paint;
  strokeWidth?: number | StrokeToken;
}

export interface TextIntent extends ElementIntentBase {
  type: 'text';
  text: string;
  /** Semantic typography role resolved by the style. Default `body`. */
  textStyle?: TextStyleName;
  align?: TextAlign;
  fill?: Paint;
}

export interface ImageIntent extends ElementIntentBase {
  type: 'image';
  /** Logical asset id resolved through AssetProvider. */
  asset: string;
  fit?: Fit;
}

/**
 * A video primitive. The agent never authors source frame/time: playback and
 * crop belong to a video-composer media plan, not to node intent.
 */
export interface VideoIntent extends ElementIntentBase {
  type: 'video';
  asset: string;
  fit?: Fit;
}

/**
 * A registered shape. It receives only the frame the layout allocated; the
 * shape definition decides node-local geometry, never colours or motion.
 */
export interface ShapeIntent extends ElementIntentBase {
  type: 'shape';
  shape: string;
  inputs?: JsonObject;
}

/**
 * A vector path is self-positioned geometry: its points are node-local and it
 * does not participate in flow. Size/place/frame are rejected for paths.
 */
export interface PathIntent extends Omit<ElementIntentBase, 'size' | 'place' | 'frame'> {
  type: 'path';
  points: SpatialPoint[];
  closed?: boolean;
  stroke?: Paint;
  strokeWidth?: number | StrokeToken;
  fill?: Paint;
}

export type PrimitiveElementIntent = RectIntent | EllipseIntent | TextIntent | ImageIntent | VideoIntent | ShapeIntent | PathIntent;

/**
 * A black-box child. The parent allocates its box; the child compiles
 * independently at exactly that size and exposes only its public boundary.
 */
export interface NodeInstanceIntent extends ElementIntentBase {
  id: string;
  type: 'node-instance';
  definition: string;
  inputs?: JsonObject;
  /**
   * v6 black-box slots: independent NodeIntent roots keyed by the names a
   * trusted definition template places via `type:'slot'`. Slot content is
   * compiled at the placeholder frame, never stretched or inlined.
   */
  slots?: Record<string, NodeIntent>;
  /** Parent-local frame where the child's local frame 0 starts. Default 0. */
  windowOffset?: number;
  /** Style name override for the child compile; version comes from the Set. */
  style?: string;
}

/**
 * Compile-time slot placeholder emitted by a trusted DefinitionTemplate.
 * Agent-authored root intents and slot roots cannot use this type; the
 * semantic validator rejects it unless the compiler is expanding a template.
 */
export interface SlotReferenceIntent extends ElementIntentBase {
  id: string;
  type: 'slot';
  name: string;
}

/**
 * A layout container. It participates in its parent like an element (size,
 * placement, and a frame only in a free parent), then lays its own children
 * out inside its content box. Groups are not drawable and cannot be relation
 * endpoints; paths are rejected inside groups in v4.
 */
export interface GroupIntent extends ElementIntentBase {
  type: 'group';
  layout?: GroupLayoutIntent;
  children: ChildIntent[];
}

export type ChildIntent = PrimitiveElementIntent | NodeInstanceIntent | GroupIntent | SlotReferenceIntent;

export interface EndpointIntent {
  /** Stable node-local child id. */
  ref: string;
  /** `auto` asks the solver to choose the side; otherwise a standard anchor of
   * the target element, or a declared public name on a black-box instance. */
  anchor?: string;
}

/** Public-name publication, allowed only inside a trusted DefinitionTemplate. */
export interface NodePublicationIntent {
  /**
   * Public point names mapped to an internal child's standard frame anchor.
   * Names must be declared by the definition (exact or pattern); standard
   * names are published automatically and cannot be overridden here.
   */
  anchors?: Record<string, { ref: string; at: PointAnchorName }>;
}

/** Where a relation label sits along the connector path. */
export type RelationLabelAlign = 'start' | 'center' | 'end';
/** Which side of the directed path the label prefers. */
export type RelationLabelSide = 'above' | 'below' | 'auto';

/**
 * A short relation annotation. Deliberately not a paragraph: chart-like
 * business semantics belong in a node component, not in core connect.
 */
export interface RelationLabelIntent {
  text: string;
  /** Semantic typography role resolved by the style. Default `label`. */
  textStyle?: TextStyleName;
  /** Position along the path. Default `center`. */
  align?: RelationLabelAlign;
  /** Preferred side of the path. Default `auto`. */
  side?: RelationLabelSide;
}

export interface ConnectRelationIntent {
  id: string;
  type: RelationKind;
  /**
   * Optional per-relation algorithm override. Defaults to `type`; future
   * packs register richer algorithms without adding new relation kinds.
   */
  algorithm?: string;
  from?: EndpointIntent;
  to?: EndpointIntent;
  /** Callout/highlight target. */
  target?: EndpointIntent;
  /** Callout/compare annotation text. */
  text?: string;
  /** Preferred callout side. */
  preferred?: 'above' | 'below' | 'left' | 'right';
  /** Compare brackets may highlight a range instead of a connector. */
  shape?: 'rect' | 'ellipse';
  /** `important-content` (default) means "avoid all semantically important content". */
  avoid?: 'important-content' | 'none';
  /** Extra caller-supplied restricted frames. Only legal in free layout. */
  avoidFrames?: FixedFrameIntent[];
  stroke?: Paint;
  strokeWidth?: number | StrokeToken;
  /** Controlled render strategy; omitted fields take solid/none/avoid. */
  render?: RelationRenderPolicy;
  /** Short semantic annotation placed by the spatial stage. */
  label?: RelationLabelIntent;
}

export type RelationIntent = ConnectRelationIntent;

export interface MotionIntent {
  /** Generated from the index when omitted. */
  id?: string;
  preset: MotionPresetName;
  /** Target child id, or an array of child ids. */
  target: string | string[];
  /** Start after these events end. Bare refs imply `.end`. */
  after?: string[];
  /** Start when these events start. Bare refs imply `.start`. */
  with?: string[];
  /** Explicit named window from the timeline. */
  window?: string;
  duration?: WindowDuration;
  minFrames?: number;
  maxFrames?: number;
}

/**
 * The Agent-facing, versioned, restricted intent. Unknown fields are rejected
 * by semantic validation. Geometry is expressed with layout, size and
 * placement vocabulary; pixels are an explicit escape hatch, never a default.
 */
export interface NodeIntent {
  specVersion: string;
  nodeId: string;
  definition?: string;
  inputs?: JsonObject;
  layout?: LayoutIntent;
  children?: ChildIntent[];
  relations?: RelationIntent[];
  timeline?: TimelineIntent;
  motions?: MotionIntent[];
  /** Semantic style name; the version comes from the Algorithm Set. */
  style?: string;
  motionMood?: MotionMood;
  /** Trusted template expansion only; Agent root intents cannot publish. */
  publish?: NodePublicationIntent;
}
