/**
 * The two expressions a declaration may contain, recognised by a fixed grammar.
 *
 * There is deliberately no evaluator here. `parseLength` and `parseText` only
 * decide whether a string belongs to the documented grammar and, if so, return
 * its parts. Resolution (`vw` -> the allocated width) happens later against a
 * viewport the template receives; nothing in a declaration is ever run.
 */

import { MAX_DECLARATION_LENGTH_OFFSET } from './types.js';
import { DeclarationRuntimeError } from './diagnostics.js';

/** `<base>` optionally followed by `+`/`-` and an integer: `vw`, `vh-48`, `vh+12`. */
const LENGTH_PATTERN = /^(vw|vh)(?:([+-])(\d+))?$/u;

/** `$inputs.<key>`, key is a lower-case identifier. */
const TEXT_PATTERN = /^\$inputs\.([a-z][a-z0-9_]*)$/u;

/** `$inputs.<key> ?? ""`: the only fallback a declaration may write. */
const TEXT_FALLBACK_PATTERN = /^\$inputs\.([a-z][a-z0-9_]*)\s*\?\?\s*""$/u;

/** Input keys are identifiers so `$inputs.<key>` cannot be ambiguous. */
const INPUT_KEY_PATTERN = /^[a-z][a-z0-9_]*$/u;

export interface ParsedLength {
  /** The literal, for diagnostics. */
  readonly source: string | number;
  /** A number is already an integer pixel length. */
  readonly literal: number | undefined;
  readonly base: 'vw' | 'vh' | undefined;
  /** Signed integer offset, 0 when absent. */
  readonly offset: number;
}

export type ParsedText =
  | { readonly kind: 'literal'; readonly value: string }
  | { readonly kind: 'input'; readonly key: string; readonly fallback: string | undefined };

/**
 * Recognises a frame length. Returns `undefined` for anything that is not an
 * integer or a `<base><±integer>` string. Never throws.
 */
export function parseLength(value: unknown): ParsedLength | undefined {
  if (typeof value === 'number') {
    if (!Number.isSafeInteger(value) || Object.is(value, -0)) return undefined;
    return { source: value, literal: value, base: undefined, offset: 0 };
  }
  if (typeof value !== 'string') return undefined;
  const match = LENGTH_PATTERN.exec(value);
  if (match === null) return undefined;
  const base = match[1];
  if (base !== 'vw' && base !== 'vh') return undefined;
  const magnitude = match[2] === undefined ? 0 : Number(match[3]);
  // The integer is already non-negative digits; apply the sign and bound it.
  const offset = match[2] === '-' ? -magnitude : magnitude;
  if (!Number.isSafeInteger(offset) || Math.abs(offset) > MAX_DECLARATION_LENGTH_OFFSET) return undefined;
  return { source: value, literal: undefined, base, offset };
}

/**
 * Recognises a text value. Returns `undefined` for any `$`-prefixed string
 * that is not one of the two documented forms. A string without a leading `$`
 * is a literal.
 */
export function parseText(value: unknown): ParsedText | undefined {
  if (typeof value !== 'string') return undefined;
  if (!value.startsWith('$')) return { kind: 'literal', value };
  const plain = TEXT_PATTERN.exec(value);
  if (plain !== null) {
    const key = plain[1];
    if (key === undefined) return undefined;
    return { kind: 'input', key, fallback: undefined };
  }
  const withFallback = TEXT_FALLBACK_PATTERN.exec(value);
  if (withFallback !== null) {
    const key = withFallback[1];
    if (key === undefined) return undefined;
    return { kind: 'input', key, fallback: '' };
  }
  return undefined;
}

/** True when a string is a valid public input key. */
export function isInputKey(value: unknown): value is string {
  return typeof value === 'string' && INPUT_KEY_PATTERN.test(value);
}

/**
 * Resolves a parsed length against a viewport. This is arithmetic on two
 * numbers the template was handed; it is not evaluation of the declaration.
 * Throws a `DeclarationRuntimeError` when the result is not a usable length.
 */
export function resolveLength(
  parsed: ParsedLength,
  axis: 'x' | 'y' | 'width' | 'height',
  viewport: { width: number; height: number },
  ref: string,
): number {
  const base = parsed.base === 'vw' ? viewport.width : parsed.base === 'vh' ? viewport.height : undefined;
  const value = parsed.literal !== undefined ? parsed.literal : (base ?? 0) + parsed.offset;
  if (!Number.isFinite(value) || !Number.isSafeInteger(value)) {
    throw new DeclarationRuntimeError(
      'DECLARATION_FRAME_OUTSIDE',
      `Length ${JSON.stringify(parsed.source)} for "${ref}.${axis}" did not resolve to a safe integer.`,
      ref,
    );
  }
  // A size must be positive. A position is only constrained by the whole
  // frame: `assertFrameInside` rejects a frame that leaves the viewport, so a
  // declaration such as `{x:'vw', width:24}` fails there, not here.
  if ((axis === 'width' || axis === 'height') && value <= 0) {
    throw new DeclarationRuntimeError(
      'DECLARATION_FRAME_OUTSIDE',
      `Length ${JSON.stringify(parsed.source)} for "${ref}.${axis}" must be positive at ${viewport.width}x${viewport.height}.`,
      ref,
    );
  }
  return value;
}

/**
 * Checks a whole resolved frame against the viewport. Core also reports
 * `SPATIAL_ELEMENT_OUTSIDE`, but a declaration names its own code so an Agent
 * can tell a declaration problem from a layout problem.
 */
export function assertFrameInside(
  frame: { x: number; y: number; width: number; height: number },
  viewport: { width: number; height: number },
  ref: string,
): void {
  const inside = frame.x >= 0
    && frame.y >= 0
    && frame.width > 0
    && frame.height > 0
    && frame.x + frame.width <= viewport.width
    && frame.y + frame.height <= viewport.height;
  if (!inside) {
    throw new DeclarationRuntimeError(
      'DECLARATION_FRAME_OUTSIDE',
      `Frame of "${ref}" (x=${frame.x}, y=${frame.y}, width=${frame.width}, height=${frame.height}) `
      + `extends outside the ${viewport.width}x${viewport.height} viewport.`,
      ref,
    );
  }
}
