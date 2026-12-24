/**
 * Paint servers, transforms and the viewBox: the attribute values that carry
 * structure rather than a single number or colour.
 */

import { normalizeColor, normalizeNumber, normalizeNumberList } from './values.js';
import { TRANSFORM_FUNCTIONS } from './allowlists.js';

/** A paint value: `none`, a colour, or `url(#id)` optionally followed by a fallback colour. */
export interface Paint {
  reference: string | undefined;
  color: string | undefined;
}

const URL_REFERENCE = /^url\(\s*["']?#([A-Za-z_][A-Za-z0-9_.:-]*)["']?\s*\)$/u;

/**
 * Parses a paint. `url(#id)` is the ONLY reference form: a URL, a data URI,
 * a path or `url(#id)` with anything but an identifier inside is refused, so
 * no paint can point outside the document.
 */
export function parsePaint(raw: string): Paint | undefined {
  const text = raw.trim();
  if (text === 'none') return { reference: undefined, color: undefined };
  const url = URL_REFERENCE.exec(text);
  if (url !== null) return { reference: url[1], color: undefined };
  // `url(#id) color` is a legal fallback syntax; the reference is what matters.
  const withFallback = /^url\(\s*["']?#([A-Za-z_][A-Za-z0-9_.:-]*)["']?\s*\)\s+(.+)$/u.exec(text);
  if (withFallback !== null) {
    const color = normalizeColor(withFallback[2] ?? '');
    return color === undefined ? undefined : { reference: withFallback[1], color };
  }
  const color = normalizeColor(text);
  return color === undefined ? undefined : { reference: undefined, color };
}

/** A pure reference attribute (clip-path, mask): `url(#id)` or `none`. */
export function parseReference(raw: string): string | undefined | null {
  const text = raw.trim();
  if (text === 'none') return null;
  const url = URL_REFERENCE.exec(text);
  return url === null ? undefined : url[1] ?? undefined;
}

/**
 * A transform list, normalized to a canonical string.
 * Returns the list of `{name, args}`, or `undefined` when not legal.
 */
export function parseTransform(raw: string): { name: string; args: string[] }[] | undefined {
  const text = raw.trim();
  if (text === 'none') return [];
  const out: { name: string; args: string[] }[] = [];
  let rest = text;
  // Every function's argument list is normalized; identity transforms are
  // dropped so "transform=scale(1)" and no transform at all hash the same.
  const isIdentity = (item: { name: string; args: string[] }): boolean => {
    const [a = '0', b = '0', c = '0', d = '0'] = item.args;
    switch (item.name) {
      case 'translate': return a === '0' && b === '0';
      case 'scale': return a === '1' && (item.args.length === 1 || b === '1');
      case 'rotate': return a === '0' && (item.args.length === 1 || (b === '0' && c === '0'));
      case 'skewX': case 'skewY': return a === '0';
      case 'matrix': return a === '1' && b === '0' && c === '0' && d === '1' && item.args[4] === '0' && item.args[5] === '0';
      default: return false;
    }
  };
  for (;;) {
    const open = rest.indexOf('(');
    if (open < 0) {
      if (rest.trim().length !== 0) return undefined;
      return out.filter((item) => !isIdentity(item));
    }
    const close = rest.indexOf(')', open);
    if (close < 0) return undefined;
    const name = rest.slice(0, open).trim();
    if (name.length === 0) return undefined;
    const body = rest.slice(open + 1, close);
    const args = normalizeNumberList(body);
    if (args === undefined) return undefined;
    const arity = TRANSFORM_FUNCTIONS.get(name);
    if (arity === undefined) return undefined;
    if (arity !== null && args.length !== arity) return undefined;
    if (arity === null) {
      const legal = (name === 'translate' || name === 'scale') ? args.length === 1 || args.length === 2
        : name === 'rotate' ? args.length === 1 || args.length === 2 || args.length === 3
          : false;
      if (!legal) return undefined;
    }
    out.push({ name, args });
    rest = rest.slice(close + 1);
  }
}

/** Serializes a parsed transform list back to its canonical form. */
export function formatTransform(list: { name: string; args: string[] }[]): string {
  return list.map((item) => `${item.name}(${item.args.join(' ')})`).join(' ');
}

/** A dash array: `none`, or a list of non-negative numbers (odd lengths repeat). */
export function normalizeDashArray(raw: string): string | undefined {
  const text = raw.trim();
  if (text === 'none') return 'none';
  const numbers = normalizeNumberList(text);
  if (numbers === undefined || numbers.length === 0) return undefined;
  if (numbers.some((value) => Number(value) < 0)) return undefined;
  return numbers.join(' ');
}

/** `transform-origin`: numbers, percentages or the keywords, 1..2 items. */
export function normalizeTransformOrigin(raw: string): string | undefined {
  const text = raw.trim();
  const items = text.split(/\s+/u);
  if (items.length < 1 || items.length > 2) return undefined;
  const out: string[] = [];
  for (const item of items) {
    if (item === 'top' || item === 'bottom' || item === 'left' || item === 'right' || item === 'center') {
      out.push(item);
      continue;
    }
    if (item.endsWith('%')) {
      const number = normalizeNumber(item.slice(0, -1));
      if (number === undefined) return undefined;
      out.push(`${number}%`);
      continue;
    }
    const number = normalizeNumber(item);
    if (number === undefined) return undefined;
    out.push(number);
  }
  return out.join(' ');
}

export interface ViewBox {
  minX: number;
  minY: number;
  width: number;
  height: number;
}

/** Parses the root `viewBox`: four finite numbers, the size strictly positive. */
export function parseViewBox(raw: string): ViewBox | undefined {
  const numbers = normalizeNumberList(raw);
  if (numbers === undefined || numbers.length !== 4) return undefined;
  const [minX, minY, width, height] = numbers.map(Number) as [number, number, number, number];
  if (minX === undefined || minY === undefined || width === undefined || height === undefined) return undefined;
  if (width <= 0 || height <= 0) return undefined;
  return { minX, minY, width, height };
}

/** Normalizes a `preserveAspectRatio` value; only the SVG 1.1 keywords are legal. */
export function normalizePreserveAspectRatio(raw: string): string | undefined {
  const text = raw.trim();
  const parts = text.split(/\s+/u);
  if (parts[0] === 'defer') parts.shift();
  const align = parts[0] ?? '';
  const meet = parts[1] ?? 'meet';
  const aligns = new Set([
    'none', 'xMinYMin', 'xMidYMin', 'xMaxYMin', 'xMinYMid', 'xMidYMid', 'xMaxYMid',
    'xMinYMax', 'xMidYMax', 'xMaxYMax',
  ]);
  if (!aligns.has(align) || parts.length > 2) return undefined;
  if (parts.length === 2 && !new Set(['meet', 'slice', 'none']).has(meet)) return undefined;
  if (align === 'none' && parts.length === 2) return undefined;
  // The default is not written out, so it never affects the hash.
  return align === 'xMidYMid' && meet === 'meet' ? undefined : parts.join(' ');
}
