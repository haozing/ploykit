/**
 * free-scene-sanitize: sanitize and canonicalize a freely drawn SVG.
 *
 * The one entry point is `sanitizeSvg`. It is the compile-time gate of the
 * "AI draws freely -> freeze into a hashed asset" path: whatever passes is
 * static vector that refers to nothing outside itself, and its bytes are a
 * pure function of what it says, not of how it was typed.
 */

import { createHash } from 'node:crypto';

import { BUDGET } from './allowlists.js';
import { parseXml } from './xml.js';
import { serializeDocument } from './serialize.js';
import { validateDocument } from './validate.js';
import type { SanitizeResult, SanitizeStats } from './types.js';

export const SANITIZE_SPEC_VERSION = '1';

export type { SanitizeError, SanitizeResult, SanitizeStats } from './types.js';

const MAX_ERRORS = 50;

function sha256Hex(text: string): string {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

/**
 * Sanitizes and canonicalizes an SVG document.
 *
 * Returns the canonical SVG text and its SHA-256 — the asset's identity — or
 * every problem found. It never throws for bad input.
 */
export function sanitizeSvg(source: string): SanitizeResult {
  if (typeof source !== 'string' || source.trim().length === 0) {
    return { ok: false, errors: [{ code: 'SVG_EMPTY', message: 'the SVG source is empty.' }] };
  }
  const bytes = Buffer.byteLength(source, 'utf8');
  if (bytes > BUDGET.maxBytes) {
    return {
      ok: false,
      errors: [{
        code: 'SVG_BUDGET_EXCEEDED',
        message: `input is ${bytes} bytes, limit ${BUDGET.maxBytes}.`,
      }],
    };
  }

  const parsed = parseXml(source);
  if (!parsed.ok) {
    return {
      ok: false,
      errors: [{
        code: 'SVG_NOT_WELL_FORMED',
        message: parsed.problem.message,
        line: parsed.problem.span.line,
        column: parsed.problem.span.column,
      }],
    };
  }

  const validated = validateDocument(parsed.root);
  if (!validated.ok) {
    return { ok: false, errors: validated.errors.slice(0, MAX_ERRORS) };
  }

  const svg = serializeDocument(validated.document);
  const { elements, paths } = validated.document.stats;
  const stats: SanitizeStats = {
    elements,
    paths,
    bytes: Buffer.byteLength(svg, 'utf8'),
    removed: describeRemoved(source, svg),
  };
  return { ok: true, svg, hash: sha256Hex(svg), stats };
}

/** Names the harmless material that did not survive, for the audit trail. */
function describeRemoved(source: string, canonical: string): string[] {
  const removed: string[] = [];
  if (source.charCodeAt(0) === 0xfeff) removed.push('byte-order mark');
  if (/^\s*<\?xml\s/u.test(source)) removed.push('xml declaration');
  if (source.includes('<!--')) removed.push('comments');
  // Default-valued attributes are dropped by the validator; say how many.
  const attributeCount = (text: string): number => (text.match(/[\w:-]+="[^"]*"/gu) ?? []).length;
  const dropped = attributeCount(source) - attributeCount(canonical);
  if (dropped > 0) removed.push(`${dropped} default-valued or redundant attribute(s)`);
  return removed;
}
