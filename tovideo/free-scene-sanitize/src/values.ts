/**
 * Value grammars: the shapes an attribute value may take.
 *
 * Every parser here returns a normalized string (so two spellings of one
 * value serialize identically) or `undefined` when the value is not legal.
 * Nothing in this file knows which attribute it is parsing for, except through
 * its name; the element rules live in validate.ts.
 */

/** A finite number in canonical form: no trailing zeros, no "-0", at most 6 decimals. */
export function normalizeNumber(raw: string): string | undefined {
  const text = raw.trim();
  if (!/^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/u.test(text)) return undefined;
  const value = Number(text);
  if (!Number.isFinite(value)) return undefined;
  if (value === 0) return '0';
  const rounded = Number(value.toFixed(6));
  if (!Number.isFinite(rounded)) return undefined;
  // Rounding may shorten a number but must not change WHAT IT IS. Whether a
  // value is zero is a semantic threshold in SVG: a radius of 0 is not
  // rendered, a radius of 1e-7 is (and with a stroke it is a visible hairline).
  // Rounding 1e-7 to 0 turned a hairline ellipse into nothing — in Chrome,
  // in production. So a non-zero value that would round to zero keeps its
  // own magnitude instead, in exponential form, and never collides with 0.
  if (rounded === 0) return value.toExponential().replace('e+', 'e');
  return String(rounded);
}

/**
 * A number or a percentage ("50", "50%", "-12.5%"). The "%" is kept: in a
 * filter region or a gradient offset `50%` and `50` mean different things, so
 * the two can never be folded into one spelling.
 */
export function normalizeNumberOrPercent(raw: string): string | undefined {
  const text = raw.trim();
  if (!text.endsWith('%')) return normalizeNumber(text);
  const number = normalizeNumber(text.slice(0, -1));
  return number === undefined ? undefined : `${number}%`;
}

/** A list of numbers ("1 2 3", or "1,2,3"), normalized. */
export function normalizeNumberList(raw: string): string[] | undefined {
  const parts = raw.trim().split(/[\s,]+/u).filter((part) => part.length > 0);
  const out: string[] = [];
  for (const part of parts) {
    const value = normalizeNumber(part);
    if (value === undefined) return undefined;
    out.push(value);
  }
  return out;
}

const HEX_COLOR = /^#([0-9a-fA-F]{3}|[0-9a-fA-F]{4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$/u;
const NAMED = /^[a-z]+$/u;
const FUNC_COLOR = /^(rgb|rgba|hsl|hsla)\((.*)\)$/u;

function clamp01(value: number): number {
  return Math.min(1, Math.max(0, value));
}

/** Converts an sRGB colour to `#rrggbb` (or `#rrggbbaa` when alpha < 1). */
function toHex(r: number, g: number, b: number, a: number): string {
  const channel = (value: number): string =>
    Math.round(clamp01(value) * 255).toString(16).padStart(2, '0');
  const hex = `#${channel(r)}${channel(g)}${channel(b)}`;
  return a >= 1 ? hex : `${hex}${channel(a)}`;
}

/** The SVG 1.1 named colours as `#rrggbb`. */
export const NAMED_COLOR_HEX: ReadonlyMap<string, string> = new Map(Object.entries({
  aliceblue: '#f0f8ff', antiquewhite: '#faebd7', aqua: '#00ffff', aquamarine: '#7fffd4',
  azure: '#f0ffff', beige: '#f5f5dc', bisque: '#ffe4c4', black: '#000000',
  blanchedalmond: '#ffebcd', blue: '#0000ff', blueviolet: '#8a2be2', brown: '#a52a2a',
  burlywood: '#deb887', cadetblue: '#5f9ea0', chartreuse: '#7fff00', chocolate: '#d2691e',
  coral: '#ff7f50', cornflowerblue: '#6495ed', cornsilk: '#fff8dc', crimson: '#dc143c',
  cyan: '#00ffff', darkblue: '#00008b', darkcyan: '#008b8b', darkgoldenrod: '#b8860b',
  darkgray: '#a9a9a9', darkgreen: '#006400', darkgrey: '#a9a9a9', darkkhaki: '#bdb76b',
  darkmagenta: '#8b008b', darkolivegreen: '#556b2f', darkorange: '#ff8c00', darkorchid: '#9932cc',
  darkred: '#8b0000', darksalmon: '#e9967a', darkseagreen: '#8fbc8f', darkslateblue: '#483d8b',
  darkslategray: '#2f4f4f', darkslategrey: '#2f4f4f', darkturquoise: '#00ced1',
  darkviolet: '#9400d3', deeppink: '#ff1493', deepskyblue: '#00bfff', dimgray: '#696969',
  dimgrey: '#696969', dodgerblue: '#1e90ff', firebrick: '#b22222', floralwhite: '#fffaf0',
  forestgreen: '#228b22', fuchsia: '#ff00ff', gainsboro: '#dcdcdc', ghostwhite: '#f8f8ff',
  gold: '#ffd700', goldenrod: '#daa520', gray: '#808080', green: '#008000', greenyellow: '#adff2f',
  grey: '#808080', honeydew: '#f0fff0', hotpink: '#ff69b4', indianred: '#cd5c5c',
  indigo: '#4b0082', ivory: '#fffff0', khaki: '#f0e68c', lavender: '#e6e6fa',
  lavenderblush: '#fff0f5', lawngreen: '#7cfc00', lemonchiffon: '#fffacd', lightblue: '#add8e6',
  lightcoral: '#f08080', lightcyan: '#e0ffff', lightgoldenrodyellow: '#fafad2', lightgray: '#d3d3d3',
  lightgreen: '#90ee90', lightgrey: '#d3d3d3', lightpink: '#ffb6c1', lightsalmon: '#ffa07a',
  lightseagreen: '#20b2aa', lightskyblue: '#87cefa', lightslategray: '#778899',
  lightslategrey: '#778899', lightsteelblue: '#b0c4de', lightyellow: '#ffffe0', lime: '#00ff00',
  limegreen: '#32cd32', linen: '#faf0e6', magenta: '#ff00ff', maroon: '#800000',
  mediumaquamarine: '#66cdaa', mediumblue: '#0000cd', mediumorchid: '#ba55d3',
  mediumpurple: '#9370db', mediumseagreen: '#3cb371', mediumslateblue: '#7b68ee',
  mediumspringgreen: '#00fa9a', mediumturquoise: '#48d1cc', mediumvioletred: '#c71585',
  midnightblue: '#191970', mintcream: '#f5fffa', mistyrose: '#ffe4e1', moccasin: '#ffe4b5',
  navajowhite: '#ffdead', navy: '#000080', oldlace: '#fdf5e6', olive: '#808000',
  olivedrab: '#6b8e23', orange: '#ffa500', orangered: '#ff4500', orchid: '#da70d6',
  palegoldenrod: '#eee8aa', palegreen: '#98fb98', paleturquoise: '#afeeee',
  palevioletred: '#db7093', papayawhip: '#ffefd5', peachpuff: '#ffdab9', peru: '#cd853f',
  pink: '#ffc0cb', plum: '#dda0dd', powderblue: '#b0e0e6', purple: '#800080',
  rebeccapurple: '#663399', red: '#ff0000', rosybrown: '#bc8f8f', royalblue: '#4169e1',
  saddlebrown: '#8b4513', salmon: '#fa8072', sandybrown: '#f4a460', seagreen: '#2e8b57',
  seashell: '#fff5ee', sienna: '#a0522d', silver: '#c0c0c0', skyblue: '#87ceeb',
  slateblue: '#6a5acd', slategray: '#708090', slategrey: '#708090', snow: '#fffafa',
  springgreen: '#00ff7f', steelblue: '#4682b4', tan: '#d2b48c', teal: '#008080',
  thistle: '#d8bfd8', tomato: '#ff6347', turquoise: '#40e0d0', violet: '#ee82ee',
  wheat: '#f5deb3', white: '#ffffff', whitesmoke: '#f5f5f5', yellow: '#ffff00',
  yellowgreen: '#9acd32',
}));

/**
 * A colour, normalized to `#rrggbb` / `#rrggbbaa`.
 *
 * Every spelling of one colour becomes one string: `#FFF`, `white`,
 * `rgb(255,255,255)`, `rgb(100%,100%,100%)` all serialize as `#ffffff`. That
 * is what makes "same semantics, different authoring" hash the same.
 */
export function normalizeColor(raw: string): string | undefined {
  const text = raw.trim().toLowerCase();
  const hex = HEX_COLOR.exec(text);
  if (hex !== null) {
    const digits = hex[1] ?? '';
    if (digits.length === 3) return `#${digits[0]}${digits[0]}${digits[1]}${digits[1]}${digits[2]}${digits[2]}`;
    if (digits.length === 4) {
      return `#${digits[0]}${digits[0]}${digits[1]}${digits[1]}${digits[2]}${digits[2]}${digits[3]}${digits[3]}`;
    }
    return `#${digits}`;
  }
  if (NAMED.test(text)) return NAMED_COLOR_HEX.get(text);
  const func = FUNC_COLOR.exec(text);
  if (func === null) return undefined;
  // exec() returns [whole match, function name, body].
  const [, name, body] = func as unknown as [string, string, string];
  // Alpha may be written two ways, never both: as a 4th comma-separated
  // channel (rgba(0,0,255,0.5)) or after a slash (rgb(0 0 255 / 50%)).
  const slashParts = body.split('/');
  if (slashParts.length > 2) return undefined;
  const slashAlpha = slashParts.length === 2 ? (slashParts[1] ?? '').trim() : undefined;
  const channels = (slashParts[0] ?? '').split(/[\s,]+/u).filter((part) => part.length > 0);
  const commaAlpha = channels.length === 4 ? (channels[3] ?? '') : undefined;
  if (channels.length !== 3 && channels.length !== 4) return undefined;
  if (slashAlpha !== undefined && commaAlpha !== undefined) return undefined;
  const parseChannel = (value: string, max: number): number | undefined => {
    if (value.endsWith('%')) {
      const number = Number(value.slice(0, -1));
      return Number.isFinite(number) ? (number / 100) * max : undefined;
    }
    const number = Number(value);
    return Number.isFinite(number) ? number : undefined;
  };
  const parseAlpha = (value: string | undefined): number => {
    if (value === undefined) return 1;
    const number = value.endsWith('%') ? Number(value.slice(0, -1)) / 100 : Number(value);
    return Number.isFinite(number) ? clamp01(number) : Number.NaN;
  };
  const a = parseAlpha(slashAlpha ?? commaAlpha);
  if (Number.isNaN(a)) return undefined;
  const isRgb = name === 'rgb' || name === 'rgba';
  const x = parseChannel(channels[0] ?? '', isRgb ? 255 : 360);
  const y = parseChannel(channels[1] ?? '', isRgb ? 255 : 100);
  const z = parseChannel(channels[2] ?? '', isRgb ? 255 : 100);
  if (x === undefined || y === undefined || z === undefined) return undefined;
  // A 3-channel rgb()/hsl() carries no alpha whatever its 4th channel says.
  if (commaAlpha !== undefined && !(name === 'rgba' || name === 'hsla')) {
    if (channels.length === 4) return undefined;
  }
  return isRgb ? toHex(x / 255, y / 255, z / 255, a) : hslToHex(x, y, z, a);
}

function hslToHex(h: number, s: number, l: number, a: number): string {
  const sat = clamp01(s / 100);
  const lig = clamp01(l / 100);
  const c = (1 - Math.abs(2 * lig - 1)) * sat;
  const hp = (((h % 360) + 360) % 360) / 60;
  const x = c * (1 - Math.abs((hp % 2) - 1));
  const [r1, g1, b1] = hp < 1 ? [c, x, 0]
    : hp < 2 ? [x, c, 0]
      : hp < 3 ? [0, c, x]
        : hp < 4 ? [0, x, c]
          : hp < 5 ? [x, 0, c]
            : [c, 0, x];
  const m = lig - c / 2;
  return toHex((r1 ?? 0) + m, (g1 ?? 0) + m, (b1 ?? 0) + m, a);
}
