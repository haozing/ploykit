import { describe, expect, it } from 'vitest';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';

/**
 * Guard against documentation drift between the source diagnostics and the
 * published catalogue (`agent-surface/diagnostics.md`). The catalogue claims
 * to be generated from `src/**`; this test enforces the warning subset, which
 * is the contract agents branch on for degraded outputs. Born from the
 * 2026-11-21 closed-surface ledger: `SPATIAL_CROSSING_UNAVOIDABLE` existed in
 * `connect.ts` but was missing from the catalogue.
 */

const SRC_ROOT = join(__dirname, '..', 'src');
const CATALOGUE = join(__dirname, '..', 'agent-surface', 'diagnostics.md');

function* walkTs(dir: string): Generator<string> {
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    const stat = statSync(full);
    if (stat.isDirectory()) yield* walkTs(full);
    else if (entry.endsWith('.ts') && !entry.endsWith('.test.ts')) yield full;
  }
}

/** Codes emitted with `severity: 'warning'` somewhere in the same object literal. */
function warningCodesFromObjectLiterals(text: string): Set<string> {
  const codes = new Set<string>();
  const pattern = /code:\s*'([A-Z0-9_]+)'[\s\S]{0,600}?severity:\s*'warning'/g;
  for (const match of text.matchAll(pattern)) {
    const code = match[1];
    if (code !== undefined) codes.add(code);
  }
  return codes;
}

/** Codes passed through the `warning(phase, code, ...)` helper (validate.ts style). */
function warningCodesFromHelperCalls(text: string): Set<string> {
  const codes = new Set<string>();
  const pattern = /\bwarning\(\s*'[a-z]+'\s*,\s*'([A-Z0-9_]+)'/g;
  for (const match of text.matchAll(pattern)) {
    const code = match[1];
    if (code !== undefined) codes.add(code);
  }
  return codes;
}

function catalogueCodes(): Set<string> {
  const text = readFileSync(CATALOGUE, 'utf8');
  const codes = new Set<string>();
  for (const line of text.split(/\r?\n/)) {
    const match = line.match(/^\|\s*`([A-Z0-9_]+)`\s*\|/);
    if (match?.[1] !== undefined) codes.add(match[1]);
  }
  return codes;
}

describe('diagnostics catalogue drift guard', () => {
  it('documents every warning code emitted by src/**', () => {
    const emitted = new Set<string>();
    for (const file of walkTs(SRC_ROOT)) {
      const text = readFileSync(file, 'utf8');
      for (const code of warningCodesFromObjectLiterals(text)) emitted.add(code);
      for (const code of warningCodesFromHelperCalls(text)) emitted.add(code);
    }
    const documented = catalogueCodes();
    const missing = [...emitted].filter((code) => !documented.has(code)).sort();
    expect(missing).toEqual([]);
  });
});
