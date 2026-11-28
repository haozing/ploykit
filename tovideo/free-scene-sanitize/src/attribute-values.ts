/**
 * One attribute value -> its canonical string, or an error.
 *
 * The contract of `normalizeAttributeValue`:
 *   - returns `{ value }`: the canonical text to serialize (`''` = omit the
 *     attribute because it equals its default);
 *   - returns `{ error }`: the attribute is not legal here;
 *   - calls `onReference(target)` for every `url(#id)` it admits, so the caller
 *     can check that the id exists and that references do not cycle.
 *
 * It knows nothing about the tree. `recordId` is invoked for a legal `id`.
 */

import { BUDGET } from './allowlists.js';
import {
  COLOR_ATTRIBUTES,
  CONTROL_CHARACTERS,
  ENUM_ATTRIBUTES,
  ID_PATTERN,
  IDENTIFIER_ATTRIBUTES,
  NUMBER_ATTRIBUTES,
  NUMBER_LIST_ATTRIBUTES,
  PAINT_ATTRIBUTES,
  PATH_DATA,
  REFERENCE_ATTRIBUTES,
  SIZE_ATTRIBUTES,
  zeroIsDefault,
} from './attribute-tables.js';
import type { SanitizeError } from './types.js';
import { normalizeDashArray, normalizePreserveAspectRatio, normalizeTransformOrigin, parsePaint, parseReference, parseTransform, formatTransform, parseViewBox } from './paint.js';
import { normalizeColor, normalizeNumber, normalizeNumberList, normalizeNumberOrPercent } from './values.js';

export interface ValueContext {
  element: string;
  onReference(target: string): void;
  recordId(id: string): void;
  idExists(id: string): boolean;
}

export type ValueOutcome = { value: string } | { error: SanitizeError };

export function normalizeAttributeValue(
  name: string,
  raw: string,
  context: ValueContext,
  span: { line: number; column: number },
): ValueOutcome {
  const where = context.element;
  const bad = (code: string, reason: string): ValueOutcome =>
    ({ error: { code, message: `${where}[${name}]: "${raw}" ${reason}.`, line: span.line, column: span.column } });

  if (name === 'd') {
    if (!PATH_DATA.test(raw)) return bad('SVG_PATH_INVALID', 'contains characters other than path commands, numbers and separators');
    return { value: raw.trim() };
  }

  if (NUMBER_ATTRIBUTES.has(name)) {
    const number = normalizeNumberOrPercent(raw);
    if (number === undefined) return bad('SVG_NUMBER_INVALID', 'is not a finite number or percentage');
    if (SIZE_ATTRIBUTES.has(name) && Number(number.replace(/%$/u, '')) < 0) {
      return bad('SVG_NUMBER_INVALID', 'is negative; a size must not be');
    }
    // Omit 0 only where 0 is the default FOR THIS ELEMENT; elsewhere an
    // explicit 0 means something (a vertical gradient, a transparent stop).
    return { value: number === '0' && zeroIsDefault(context.element, name) ? '' : number };
  }

  if (NUMBER_LIST_ATTRIBUTES.has(name)) {
    const list = normalizeNumberList(raw);
    if (list === undefined) return bad('SVG_NUMBER_INVALID', 'is not a list of finite numbers');
    return { value: list.join(' ') };
  }

  if (COLOR_ATTRIBUTES.has(name)) {
    const color = normalizeColor(raw);
    if (color === undefined) return bad('SVG_COLOR_INVALID', 'is not a colour this library understands');
    return { value: color };
  }

  if (PAINT_ATTRIBUTES.has(name)) {
    const paint = parsePaint(raw);
    if (paint === undefined) {
      // Two different mistakes, two different codes: a `url(...)` that is not
      // an in-document reference is an external reference; anything else is
      // simply not a colour.
      const external = /^\s*url\(/iu.test(raw);
      return external
        ? bad('SVG_EXTERNAL_REFERENCE', 'is not an in-document url(#id) reference')
        : bad('SVG_COLOR_INVALID', 'is not a colour this library understands');
    }
    if (paint.reference === undefined && paint.color === undefined) return { value: 'none' };
    if (paint.reference !== undefined) context.onReference(paint.reference);
    if (paint.reference !== undefined && paint.color !== undefined) return { value: `url(#${paint.reference}) ${paint.color}` };
    return { value: paint.reference !== undefined ? `url(#${paint.reference})` : (paint.color ?? 'none') };
  }

  if (REFERENCE_ATTRIBUTES.has(name)) {
    const target = parseReference(raw);
    if (target === undefined) {
      return bad('SVG_EXTERNAL_REFERENCE', 'must be url(#id) referring to this document, or "none"');
    }
    if (target === null) return { value: 'none' };
    context.onReference(target);
    return { value: `url(#${target})` };
  }

  if (name === 'transform') {
    const list = parseTransform(raw);
    if (list === undefined) return bad('SVG_TRANSFORM_INVALID', 'is not a list of matrix/translate/scale/rotate/skewX/skewY calls');
    return { value: formatTransform(list) };
  }

  if (name === 'transform-origin') {
    const origin = normalizeTransformOrigin(raw);
    if (origin === undefined) return bad('SVG_TRANSFORM_INVALID', 'is not a coordinate pair or the top/bottom/left/right/center keywords');
    return { value: origin };
  }

  if (name === 'stroke-dasharray') {
    const dashes = normalizeDashArray(raw);
    if (dashes === undefined) return bad('SVG_NUMBER_INVALID', 'is not a list of non-negative numbers');
    return { value: dashes === 'none' ? '' : dashes };
  }

  if (name === 'id') {
    const id = raw.trim();
    if (!ID_PATTERN.test(id)) return bad('SVG_ATTRIBUTE_INVALID', 'an id must start with a letter and use letters, digits, "_", "-", "." or ":"');
    if (id.length > BUDGET.maxIdLength) return bad('SVG_BUDGET_EXCEEDED', `is longer than ${BUDGET.maxIdLength} characters`);
    if (context.idExists(id)) return bad('SVG_DUPLICATE_ID', `is declared more than once`);
    context.recordId(id);
    return { value: id };
  }

  if (name === 'font-family') {
    const family = raw.trim();
    if (CONTROL_CHARACTERS.test(family)) return bad('SVG_ATTRIBUTE_INVALID', 'contains control characters');
    return { value: family };
  }

  if (name === 'viewBox') {
    const box = parseViewBox(raw);
    if (box === undefined) return bad('SVG_VIEWBOX_INVALID', 'must be four numbers with a positive width and height');
    return { value: `${normalizeNumber(String(box.minX))} ${normalizeNumber(String(box.minY))} ${normalizeNumber(String(box.width))} ${normalizeNumber(String(box.height))}` };
  }

  if (name === 'preserveAspectRatio') {
    const par = normalizePreserveAspectRatio(raw);
    if (par === undefined) return bad('SVG_ATTRIBUTE_INVALID', 'is not a legal preserveAspectRatio value');
    return { value: par ?? '' };
  }

  if (IDENTIFIER_ATTRIBUTES.has(name)) {
    const keyword = ENUM_ATTRIBUTES.get(name)?.has(raw.trim());
    if (keyword === true) return { value: raw.trim() };
    if (!ID_PATTERN.test(raw.trim())) return bad('SVG_ATTRIBUTE_INVALID', 'is neither a filter keyword nor an identifier');
    return { value: raw.trim() };
  }

  if (ENUM_ATTRIBUTES.has(name)) {
    const allowed = ENUM_ATTRIBUTES.get(name);
    const text = raw.trim();
    if (allowed === undefined || !allowed.has(text)) {
      return bad('SVG_ATTRIBUTE_INVALID', `must be one of ${[...(allowed ?? [])].join(' | ')}`);
    }
    return { value: text };
  }

  // Everything else in the allow-list is free text (title/desc handled as text
  // nodes; `version`, `xmlns` are checked by the caller for the root).
  return { value: raw.trim() };
}
