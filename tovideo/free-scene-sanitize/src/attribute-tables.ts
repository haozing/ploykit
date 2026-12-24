/**
 * Attribute classification: which value grammar each allowed attribute uses.
 * Pure data; the grammar that applies lives in attribute-values.ts.
 */

/** Attributes whose value is a single number. */
export const NUMBER_ATTRIBUTES: ReadonlySet<string> = new Set([
  'x', 'y', 'width', 'height', 'rx', 'ry', 'cx', 'cy', 'r', 'x1', 'y1', 'x2', 'y2',
  'fx', 'fy', 'fr', 'refX', 'refY', 'markerWidth', 'markerHeight',
  'stroke-width', 'stroke-dashoffset', 'stroke-miterlimit',
  'opacity', 'fill-opacity', 'stroke-opacity', 'stop-opacity', 'flood-opacity',
  'offset', 'font-size', 'letter-spacing', 'dx', 'dy', 'rotate',
  'stdDeviation', 'k1', 'k2', 'k3', 'k4',
]);

/** Sizes: a negative value draws nothing, so it is refused rather than frozen. */
export const SIZE_ATTRIBUTES: ReadonlySet<string> = new Set([
  'width', 'height', 'r', 'rx', 'ry', 'markerWidth', 'markerHeight',
]);

/**
 * Numeric attributes whose SVG default IS 0, so they may be omitted at 0.
 * Key: `${element}.${attribute}`.
 *
 * This is an explicit table on purpose. "The value is 0, so drop it" is wrong
 * for every attribute whose default is not 0, and whether it is depends on
 * the ELEMENT as well as the attribute:
 *
 *   - `stop-opacity="0"` is fully transparent; omitted means fully opaque.
 *     Dropping it turned a soft glow's transparent rim into a solid disc.
 *   - `x2="0"` on a <linearGradient> makes the gradient vertical; omitted
 *     means the default 100%, i.e. horizontal. Dropping it rotated gradients.
 *     The same `x1/y1/x2/y2` on a <line> DO default to 0 and are omitted.
 *   - `dx="0"` on <feDropShadow> cancels its default offset; omitted means
 *     dx=2, so dropping it shifted every drop shadow. On <text>/<tspan> the
 *     same `dx/dy` DO default to 0.
 *   - `x="0"` on <mask> pins the mask region to the origin; omitted means the
 *     default -10%, so dropping it grew the mask region and let a fade run
 *     further. The default is -10% WHATEVER maskUnits says (the units only
 *     say how -10% is measured), so this cannot be made safe by reading the
 *     units attribute. <filter> defaults to -10% too and <pattern>/<marker>
 *     take percentages; their x/y are never omitted.
 *   - `x="0"` on a <tspan> is an ABSOLUTE position: "put this run back at
 *     x=0". Omitted, a tspan continues after the preceding text — a different
 *     layout mode, not the same one at zero. `ab<tspan x="0">cd</tspan>` drew
 *     "ab" with "d" at the left edge; with the x dropped it drew "abcd". On a
 *     <text> x does default to 0, and it is only the tspan that differs: this
 *     is the one entry where two elements share an attribute name and do NOT
 *     share a default.
 *
 * Opacity, stroke width, font size, refX/refY and the k1..k4 factors default
 * to something other than 0 and are deliberately absent. So is any x/y on a
 * container whose region is defined in percentages (see above), and the x/y
 * of a <tspan>.
 */
export const ZERO_DEFAULT_ATTRIBUTES: ReadonlySet<string> = new Set(
  // Graphics elements and text: x/y/cx/cy default to 0. (Not tspan: above.)
  ['rect', 'circle', 'ellipse', 'line', 'polyline', 'polygon', 'path', 'text', 'svg']
    .flatMap((element) => [`${element}.x`, `${element}.y`, `${element}.cx`, `${element}.cy`])
    .concat([
      'line.x1', 'line.y1', 'line.x2', 'line.y2',
      '*.stroke-dashoffset', '*.letter-spacing',
      // A relative shift of 0 is no shift, on either element.
      'text.dx', 'text.dy', 'tspan.dx', 'tspan.dy',
      'stop.offset',
    ]),
);

/** True when `value` 0 on `element.attribute` equals the SVG default. */
export function zeroIsDefault(element: string, attribute: string): boolean {
  return ZERO_DEFAULT_ATTRIBUTES.has(`*.${attribute}`) || ZERO_DEFAULT_ATTRIBUTES.has(`${element}.${attribute}`);
}

/** Attributes whose value is a list of numbers. */
export const NUMBER_LIST_ATTRIBUTES: ReadonlySet<string> = new Set(['points', 'values', 'textLength']);

/** Attributes whose value is a colour. */
export const COLOR_ATTRIBUTES: ReadonlySet<string> = new Set(['stop-color', 'flood-color', 'color']);

/** Attributes whose value is a paint: a colour, `none`, or `url(#id)`. */
export const PAINT_ATTRIBUTES: ReadonlySet<string> = new Set(['fill', 'stroke']);

/** Attributes whose value is `url(#id)` or `none`. */
export const REFERENCE_ATTRIBUTES: ReadonlySet<string> = new Set([
  'clip-path', 'filter', 'mask', 'marker-start', 'marker-mid', 'marker-end',
]);

/** Enumerated attributes and their legal values. Anything else is refused. */
export const ENUM_ATTRIBUTES: ReadonlyMap<string, ReadonlySet<string>> = new Map([
  ['fill-rule', new Set(['nonzero', 'evenodd'])],
  ['clip-rule', new Set(['nonzero', 'evenodd'])],
  ['stroke-linecap', new Set(['butt', 'round', 'square'])],
  ['stroke-linejoin', new Set(['miter', 'round', 'bevel'])],
  ['spreadMethod', new Set(['pad', 'reflect', 'repeat'])],
  ['gradientUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['patternUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['patternContentUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['clipPathUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['maskUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['maskContentUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['markerUnits', new Set(['strokeWidth', 'userSpaceOnUse'])],
  ['filterUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['primitiveUnits', new Set(['userSpaceOnUse', 'objectBoundingBox'])],
  ['edgeMode', new Set(['duplicate', 'wrap', 'none'])],
  ['mode', new Set(['normal', 'multiply', 'screen', 'darken', 'lighten', 'overlay',
    'color-dodge', 'color-burn', 'hard-light', 'soft-light', 'difference', 'exclusion',
    'hue', 'saturation', 'color', 'luminosity'])],
  ['operator', new Set(['over', 'in', 'out', 'atop', 'xor', 'lighter', 'arithmetic'])],
  ['type', new Set(['matrix', 'saturate', 'hueRotate', 'luminanceToAlpha'])],
  ['text-anchor', new Set(['start', 'middle', 'end'])],
  ['dominant-baseline', new Set(['auto', 'use-script', 'no-change', 'reset-size', 'ideographic',
    'alphabetic', 'hanging', 'mathematical', 'central', 'middle', 'text-after-edge',
    'text-before-edge', 'text-top'])],
  ['font-style', new Set(['normal', 'italic', 'oblique'])],
  ['font-weight', new Set(['normal', 'bold', 'bolder', 'lighter', '100', '200', '300', '400',
    '500', '600', '700', '800', '900'])],
  ['lengthAdjust', new Set(['spacing', 'spacingAndGlyphs', 'none'])],
  ['orient', new Set(['auto', 'auto-start-reverse'])],
  ['in', new Set(['SourceGraphic', 'SourceAlpha', 'BackgroundImage', 'BackgroundAlpha',
    'FillPaint', 'StrokePaint'])],
  ['in2', new Set(['SourceGraphic', 'SourceAlpha', 'BackgroundImage', 'BackgroundAlpha',
    'FillPaint', 'StrokePaint'])],
]);

/**
 * `in` / `in2` / `result` may also name the result of an earlier primitive in
 * the same filter. That is a same-filter name reference, resolved by the
 * renderer's filter graph and not by this library, so beyond the keyword set
 * above the only rule is the identifier grammar.
 */
export const IDENTIFIER_ATTRIBUTES: ReadonlySet<string> = new Set(['in', 'in2', 'result']);

/** Path data: command letters, numbers and separators. */
export const PATH_DATA = /^[MmZzLlHhVvCcSsQqTtAa0-9eE.,\s+-]+$/u;
export const PATH_COMMAND = /[MmZzLlHhVvCcSsQqTtAa]/gu;

/** Control characters are refused wherever free text is allowed. */
export const CONTROL_CHARACTERS = /[\u0000-\u0008\u000B\u000C\u000E-\u001F\uFFFE\uFFFF]/u;

/** An id: starts with a letter or underscore. */
export const ID_PATTERN = /^[A-Za-z_][A-Za-z0-9_.:-]*$/u;

/** Reference kinds that can form a cycle through a `<defs>` element. */
export const CYCLABLE_REFERENCES: ReadonlySet<string> = new Set([
  'filter', 'mask', 'clip-path', 'marker-start', 'marker-mid', 'marker-end',
  'fill', 'stroke',
]);
