/**
 * ComponentDeclaration@1: a component authored as pure data.
 *
 * A declaration is a closed, JSON-safe description of one node component: a
 * public input schema plus a template tree built only from Intent v5
 * primitives. The engine turns it into an ordinary `NodeDefinition`, so every
 * existing gate (closed vocabulary, boundary, frame domain, determinism,
 * strict totality) applies unchanged. Nothing here evaluates code: the only
 * expressions a declaration may contain are the two documented below, and
 * both are recognised by a fixed grammar, never evaluated.
 *
 * Expressions (anything else is rejected with a stable `DECLARATION_*` code):
 *   - frame length: `<base>` or `<base><+|-><integer>`, base ∈ {vw, vh}
 *   - text:          `$inputs.<key>` or `$inputs.<key> ?? ""`
 */

import type { JsonObject, Paint } from 'semantic-node-compiler';
import type { NodeDefinition, NodeInputSchema } from 'semantic-node-compiler/algorithms';

/**
 * Catalog v2 component metadata. `NodeComponentMetadata` is not exported from
 * a public core entry, so the type is read off `NodeDefinition` the same way
 * every existing pack does: structurally, by writing a `component` literal.
 */
export type DeclarationComponentMetadata = NonNullable<NodeDefinition['component']>;

/** The only declaration spec version this interpreter understands. */
export type DeclarationSpecVersion = '1';

/** Viewport-relative length base. `vw` is the allocated width, `vh` the height. */
export type LengthBase = 'vw' | 'vh';

/**
 * A frame length. A number is an integer in node-local pixels; a string is
 * `<base>` or `<base><+|-><integer>`, e.g. `'vw'`, `'vh'`, `'vw-48'`, `'vh+12'`.
 */
export type LengthExpression = number | string;

/** A template frame. All four axes are required; nothing is solved implicitly. */
export interface DeclarationFrame {
  x: LengthExpression;
  y: LengthExpression;
  width: LengthExpression;
  height: LengthExpression;
}

/**
 * A text value. A string that does not start with `$` is a literal; otherwise
 * it must be exactly `$inputs.<key>` or `$inputs.<key> ?? ""`.
 */
export type TextExpression = string;

/** Intent v5 primitives a declaration may place. Nothing else is declarable. */
export const DECLARATION_PRIMITIVES = [
  'rect',
  'ellipse',
  'text',
  'path',
  'image',
  'video',
  'shape',
] as const;

export type DeclarationPrimitive = (typeof DECLARATION_PRIMITIVES)[number];

/**
 * Keys a declaration may set on a primitive. This is a strict subset of the
 * Intent v5 fields: style escape hatches (`stroke`, `strokeWidth`, `opacity`,
 * `filter`, `fontFamily`, `fontSize`, `shadow`, ...) are deliberately absent so
 * a declaration can only compose tokens the active style already owns.
 */
export interface DeclarationChildBase {
  id: string;
  role?: 'title' | 'label' | 'data' | 'decoration' | 'background';
  frame: DeclarationFrame;
}

export interface DeclarationRect extends DeclarationChildBase {
  type: 'rect';
  fill?: Paint;
  radius?: number | 'none' | 'card' | 'pill';
}

export interface DeclarationEllipse extends DeclarationChildBase {
  type: 'ellipse';
  fill?: Paint;
}

export interface DeclarationText extends DeclarationChildBase {
  type: 'text';
  text: TextExpression;
  textStyle?: 'display' | 'title' | 'body' | 'label' | 'caption';
  align?: 'left' | 'center' | 'right';
  fill?: Paint;
}

export interface DeclarationImage extends DeclarationChildBase {
  type: 'image';
  asset: string;
  fit?: 'contain' | 'cover' | 'fill';
}

export interface DeclarationVideo extends DeclarationChildBase {
  type: 'video';
  asset: string;
  fit?: 'contain' | 'cover' | 'fill';
}

/** A registered shape. The shape definition owns the geometry, never motion. */
export interface DeclarationShape extends DeclarationChildBase {
  type: 'shape';
  shape: string;
  inputs?: JsonObject;
}

/**
 * A self-positioned vector path. Paths carry no frame: their points are
 * node-local geometry, so they are the one place a declaration names pixels.
 */
export interface DeclarationPath {
  id: string;
  type: 'path';
  role?: 'title' | 'label' | 'data' | 'decoration' | 'background';
  points: Array<{ x: LengthExpression; y: LengthExpression }>;
  closed?: boolean;
  fill?: Paint;
}

export type DeclarationChild =
  | DeclarationRect
  | DeclarationEllipse
  | DeclarationText
  | DeclarationImage
  | DeclarationVideo
  | DeclarationShape
  | DeclarationPath;

/**
 * A motion entry. Only the preset name and the target are declarable; timing
 * is solved by the temporal stage. `preset` must be a motion the target
 * Algorithm Set already selects.
 */
export interface DeclarationMotion {
  id?: string;
  preset: string;
  target: string | string[];
}

/** Root layout of the template. Declarations compose in `free` layout only. */
export interface DeclarationLayout {
  mode: 'free';
  padding?: number | 'tight' | 'normal' | 'loose';
}

export interface DeclarationTimeline {
  /** Total length in frames; an integer ≥ 1, or `{op, refs}`. */
  end?:
    | number
    | { op: 'latest' | 'earliest'; refs: Array<string | number> };
  windows?: Array<{
    id: string;
    from?: number | string;
    until?: number | string;
    for?: { frames: number } | { seconds: { numerator: number; denominator: number } };
  }>;
  instants?: Array<{ id: string; at: number | string }>;
  quantize?: 'round' | 'floor' | 'ceil' | 'error';
}

export interface DeclarationTemplate {
  layout?: DeclarationLayout;
  children: DeclarationChild[];
  motions?: DeclarationMotion[];
  timeline: DeclarationTimeline;
}

/** The pure-data component. Everything in here is JSON. */
export interface ComponentDeclaration {
  specVersion: DeclarationSpecVersion;
  name: string;
  version: string;
  description?: string;
  /** Catalog v2 metadata; the same closed vocabulary core already publishes. */
  component?: DeclarationComponentMetadata;
  /** Public inputs. Same subset as core `NodeInputSchema`. */
  inputs: NodeInputSchema;
  template: DeclarationTemplate;
}

//
// ---------------------------------------------------------------------------
// Budgets. Hard-coded on purpose: a declaration is an AI-authored artifact
// and must stay small enough to read, hash and review.
// ---------------------------------------------------------------------------
//

/** Maximum number of children one template may place. */
export const MAX_DECLARATION_CHILDREN = 64;

/**
 * Maximum length, in UTF-16 code units, of any single string in a declaration
 * (names, literal text, asset ids, expression sources, descriptions).
 */
export const MAX_DECLARATION_STRING_LENGTH = 2000;

/** Maximum number of top-level properties in `inputs.properties`. */
export const MAX_DECLARATION_INPUT_PROPERTIES = 32;

/**
 * Maximum absolute offset in a length expression. It bounds the integer a
 * declaration may name so a template cannot smuggle in an absurd pixel value.
 */
export const MAX_DECLARATION_LENGTH_OFFSET = 65536;

/** Maximum number of points one path may declare. */
export const MAX_DECLARATION_PATH_POINTS = 256;

/** Maximum number of motion entries one template may declare. */
export const MAX_DECLARATION_MOTIONS = 64;
