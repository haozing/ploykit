/**
 * Allow-lists: the whole security surface of this library.
 *
 * Everything here is an ALLOW list. An element, attribute, paint function or
 * transform that is not listed is rejected, whatever it is. That is deliberate:
 * enumerating "bad" things loses to the next SVG feature, while an allow list
 * only has to be right about what it admits.
 *
 * The vocabulary is sized for one job — a stage scene an AI draws freely:
 * shapes, paths, text, gradients, a few filters, clipping and masking. It is
 * static on purpose (no animation elements): motion belongs to the engine's
 * tracks, never to the asset.
 */

/** Elements a frozen asset may contain. Anything else is `SVG_FORBIDDEN_ELEMENT`. */
export const ALLOWED_ELEMENTS: ReadonlySet<string> = new Set([
  'svg',
  'g',
  'path',
  'rect',
  'circle',
  'ellipse',
  'line',
  'polyline',
  'polygon',
  'text',
  'tspan',
  'defs',
  'linearGradient',
  'radialGradient',
  'stop',
  'filter',
  'clipPath',
  'mask',
  'pattern',
  'marker',
  'title',
  'desc',
]);

/**
 * Filter primitives admitted inside `<filter>`. `feImage` is the notable
 * omission: it loads an external or in-document resource into the filter
 * chain, which is an exfiltration and smuggling channel. `feTurbulence`,
 * `feDisplacementMap`, lighting and tile primitives are left out only because
 * they are heavy and not needed; admitting one later is a one-line change.
 */
export const ALLOWED_FILTER_PRIMITIVES: ReadonlySet<string> = new Set([
  'feGaussianBlur',
  'feDropShadow',
  'feColorMatrix',
  'feBlend',
  'feFlood',
  'feComposite',
  'feOffset',
  'feMerge',
  'feMergeNode',
]);

/**
 * Attributes any element may carry, plus the per-element tables below.
 *
 * Not here, on purpose:
 *   - `style`       inline CSS can carry `url()`, `expression()`, `@import`.
 *   - `class`       there is no stylesheet (it is rejected), so it means
 *                   nothing; keeping it would only make hashes differ.
 *   - `href` / `xlink:href`  every reference channel. `url(#id)` on paint,
 *                   filter, mask and clip-path is the only way to refer to
 *                   something, and that is resolved and checked in-document.
 *   - every `on*`  event handler.
 */
const COMMON_ATTRIBUTES: readonly string[] = [
  'id',
  // Paint.
  'fill',
  'fill-opacity',
  'fill-rule',
  'stroke',
  'stroke-width',
  'stroke-opacity',
  'stroke-linecap',
  'stroke-linejoin',
  'stroke-dasharray',
  'stroke-dashoffset',
  'stroke-miterlimit',
  'opacity',
  'color',
  // Geometry transform.
  'transform',
  'transform-origin',
  // References, `url(#id)` only.
  'clip-path',
  'clip-rule',
  'filter',
  'mask',
  // Arrowheads: each is `url(#id)` to a <marker>, or `none`.
  'marker-start',
  'marker-mid',
  'marker-end',
  // Inherited text properties. They are legal on any container (a <g> that
  // sets them for all its <text> children is the common way to write it),
  // not only on <text>/<tspan>.
  'font-size',
  'font-family',
  'font-weight',
  'font-style',
  'letter-spacing',
  'text-anchor',
  'dominant-baseline',
];

/** Text layout attributes; font resolution itself belongs to the renderer. */
const TEXT_ATTRIBUTES: readonly string[] = [
  'x', 'y', 'dx', 'dy', 'rotate',
  'text-anchor',
  'dominant-baseline',
  'font-size',
  'font-family',
  'font-weight',
  'font-style',
  'letter-spacing',
  'textLength',
  'lengthAdjust',
];

const GRADIENT_ATTRIBUTES: readonly string[] = [
  'gradientUnits',
  'gradientTransform',
  'spreadMethod',
  'x1', 'y1', 'x2', 'y2',
  'cx', 'cy', 'r', 'fx', 'fy',
  'fr',
];

const FILTER_ATTRIBUTES: readonly string[] = [
  'x', 'y', 'width', 'height',
  'filterUnits',
  'primitiveUnits',
];

const FILTER_PRIMITIVE_ATTRIBUTES: readonly string[] = [
  'x', 'y', 'width', 'height',
  'in', 'in2', 'result',
  // feGaussianBlur
  'stdDeviation',
  'edgeMode',
  // feDropShadow
  'dx', 'dy',
  'flood-color',
  'flood-opacity',
  // feBlend
  'mode',
  // feColorMatrix
  'type',
  'values',
  // feComposite
  'operator',
  'k1', 'k2', 'k3', 'k4',
  // feMergeNode: no `href` (it uses an `in` reference by name, not a URL).
];

const CLIP_PATH_ATTRIBUTES: readonly string[] = ['clipPathUnits', 'clip-rule'];

const MASK_ATTRIBUTES: readonly string[] = [
  'maskUnits', 'maskContentUnits',
  // The mask region: without it, a userSpaceOnUse mask covers -10%..120%.
  'x', 'y', 'width', 'height',
];

const PATTERN_ATTRIBUTES: readonly string[] = [
  'patternUnits',
  'patternContentUnits',
  'patternTransform',
  'x', 'y', 'width', 'height',
];

const MARKER_ATTRIBUTES: readonly string[] = [
  'markerWidth',
  'markerHeight',
  'refX',
  'refY',
  'orient',
  'markerUnits',
  'viewBox',
];

/** Root-only attributes. `xmlns` is checked separately for its exact value. */
const ROOT_ATTRIBUTES: readonly string[] = [
  'viewBox',
  'x', 'y', 'width', 'height',
  'preserveAspectRatio',
  'xmlns',
  'version',
];

type AttributeTable = Record<string, readonly string[]>;

const PER_ELEMENT: AttributeTable = {
  svg: ROOT_ATTRIBUTES,
  g: [],
  path: ['d'],
  rect: ['x', 'y', 'width', 'height', 'rx', 'ry'],
  circle: ['cx', 'cy', 'r'],
  ellipse: ['cx', 'cy', 'rx', 'ry'],
  line: ['x1', 'y1', 'x2', 'y2'],
  polyline: ['points'],
  polygon: ['points'],
  text: TEXT_ATTRIBUTES,
  tspan: TEXT_ATTRIBUTES,
  defs: [],
  linearGradient: GRADIENT_ATTRIBUTES,
  radialGradient: GRADIENT_ATTRIBUTES,
  stop: ['offset', 'stop-color', 'stop-opacity'],
  filter: FILTER_ATTRIBUTES,
  feGaussianBlur: FILTER_PRIMITIVE_ATTRIBUTES,
  feDropShadow: FILTER_PRIMITIVE_ATTRIBUTES,
  feColorMatrix: FILTER_PRIMITIVE_ATTRIBUTES,
  feBlend: FILTER_PRIMITIVE_ATTRIBUTES,
  feFlood: FILTER_PRIMITIVE_ATTRIBUTES,
  feComposite: FILTER_PRIMITIVE_ATTRIBUTES,
  feOffset: FILTER_PRIMITIVE_ATTRIBUTES,
  feMerge: [],
  // `in` names the `result` of an earlier primitive (or a keyword); `href` is
  // the SVG 2 spelling of the same thing and is refused with every other href.
  feMergeNode: ['in'],
  clipPath: CLIP_PATH_ATTRIBUTES,
  mask: MASK_ATTRIBUTES,
  pattern: PATTERN_ATTRIBUTES,
  marker: MARKER_ATTRIBUTES,
  title: [],
  desc: [],
};

/** The one XML namespace an `<svg>` root may declare. */
export const SVG_NAMESPACE = 'http://www.w3.org/2000/svg';

/**
 * Attributes whose value is a paint server reference, i.e. where `url(#id)`
 * is meaningful and where the id must exist in the same document.
 *
 * `fill` and `stroke` are NOT here: for them `url(#id)` is one legal choice
 * among colours, so they are handled by the paint parser.
 */
export const REFERENCE_ATTRIBUTES: ReadonlySet<string> = new Set([
  'clip-path',
  'filter',
  'mask',
]);

/** The named colours of SVG 1.1 / CSS Colour Module Level 3. */
export const NAMED_COLORS: ReadonlySet<string> = new Set([
  'aliceblue', 'antiquewhite', 'aqua', 'aquamarine', 'azure', 'beige', 'bisque',
  'black', 'blanchedalmond', 'blue', 'blueviolet', 'brown', 'burlywood',
  'cadetblue', 'chartreuse', 'chocolate', 'coral', 'cornflowerblue', 'cornsilk',
  'crimson', 'cyan', 'darkblue', 'darkcyan', 'darkgoldenrod', 'darkgray',
  'darkgreen', 'darkgrey', 'darkkhaki', 'darkmagenta', 'darkolivegreen',
  'darkorange', 'darkorchid', 'darkred', 'darksalmon', 'darkseagreen',
  'darkslateblue', 'darkslategray', 'darkslategrey', 'darkturquoise',
  'darkviolet', 'deeppink', 'deepskyblue', 'dimgray', 'dimgrey', 'dodgerblue',
  'firebrick', 'floralwhite', 'forestgreen', 'fuchsia', 'gainsboro',
  'ghostwhite', 'gold', 'goldenrod', 'gray', 'green', 'greenyellow', 'grey',
  'honeydew', 'hotpink', 'indianred', 'indigo', 'ivory', 'khaki', 'lavender',
  'lavenderblush', 'lawngreen', 'lemonchiffon', 'lightblue', 'lightcoral',
  'lightcyan', 'lightgoldenrodyellow', 'lightgray', 'lightgreen', 'lightgrey',
  'lightpink', 'lightsalmon', 'lightseagreen', 'lightskyblue', 'lightslategray',
  'lightslategrey', 'lightsteelblue', 'lightyellow', 'lime', 'limegreen',
  'linen', 'magenta', 'maroon', 'mediumaquamarine', 'mediumblue',
  'mediumorchid', 'mediumpurple', 'mediumseagreen', 'mediumslateblue',
  'mediumspringgreen', 'mediumturquoise', 'mediumvioletred', 'midnightblue',
  'mintcream', 'mistyrose', 'moccasin', 'navajowhite', 'navy', 'oldlace',
  'olive', 'olivedrab', 'orange', 'orangered', 'orchid', 'palegoldenrod',
  'palegreen', 'paleturquoise', 'palevioletred', 'papayawhip', 'peachpuff',
  'peru', 'pink', 'plum', 'powderblue', 'purple', 'rebeccapurple', 'red',
  'rosybrown', 'royalblue', 'saddlebrown', 'salmon', 'sandybrown', 'seagreen',
  'seashell', 'sienna', 'silver', 'skyblue', 'slateblue', 'slategray',
  'slategrey', 'snow', 'springgreen', 'steelblue', 'tan', 'teal', 'thistle',
  'tomato', 'turquoise', 'violet', 'wheat', 'white', 'whitesmoke', 'yellow',
  'yellowgreen',
]);

/**
 * Attributes that take a colour (so `none` / `currentColor` rules apply) as
 * opposed to a full paint (which may also be `url(#id)`).
 */
export const COLOR_ATTRIBUTES: ReadonlySet<string> = new Set([
  'stop-color',
  'flood-color',
  'color',
  'lighting-color',
]);

/** Budgets. A scene larger than this is refused, not truncated. */
export const BUDGET = Object.freeze({
  maxElements: 2000,
  maxBytes: 2 * 1024 * 1024,
  maxDepth: 64,
  maxPathCommands: 50_000,
  maxNumberList: 10_000,
  maxTextLength: 20_000,
  maxIdLength: 256,
  maxBlur: 1000,
  maxRegionExtent: 10_000,
  maxPercent: 1000,
  minPatternSize: 0.01,
});

/** The transform functions admitted, and their argument counts. */
export const TRANSFORM_FUNCTIONS: ReadonlyMap<string, number | null> = new Map([
  ['matrix', 6],
  ['translate', null],
  ['scale', null],
  ['rotate', null],
  ['skewX', 1],
  ['skewY', 1],
]);

/** `transform-origin` must be a coordinate pair or the keywords, in a fixed grammar. */
export const TRANSFORM_ORIGIN_KEYWORDS: ReadonlySet<string> = new Set([
  'top', 'bottom', 'left', 'right', 'center',
]);

/**
 * The full attribute allow-list for one element: the common set plus the
 * element's own. Filter primitives share the common set (they need `in`/`in2`
 * which are in their own table).
 */
export function allowedAttributesFor(element: string): ReadonlySet<string> {
  const own = PER_ELEMENT[element];
  if (own === undefined) return new Set();
  return new Set([...COMMON_ATTRIBUTES, ...own]);
}

/** True when `name` is an element this library may emit. */
export function isAllowedElement(name: string): boolean {
  return ALLOWED_ELEMENTS.has(name);
}

/** True when `name` may appear inside a `<filter>`. */
export function isAllowedFilterPrimitive(name: string): boolean {
  return ALLOWED_FILTER_PRIMITIVES.has(name);
}
