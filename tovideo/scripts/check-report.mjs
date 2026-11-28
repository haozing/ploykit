#!/usr/bin/env node
/**
 * Structured consumer for HyperFrames check reports (plan Task 1, audit A3).
 *
 * `hyperframes check` saves a JSON report at
 * `<project>/.hyperframes/artifacts/checks/<uuid>.json`. The verify pipeline
 * used to count errors/warnings with a regex on the console log; this module
 * consumes the report itself so every finding can be mapped back to a semantic
 * reference (violation-map, plan Task 2).
 *
 * The format is locked: any unexpected shape throws with the format version
 * prefix instead of being silently tolerated. When HyperFrames changes the
 * report shape, this fails loudly and the version constant must be bumped
 * deliberately.
 *
 * Pure Node ESM, no third-party imports.
 */

import { readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';

export const CHECK_REPORT_FORMAT_VERSION = 'hyperframes-check-report@1';

const FINDING_SHAPE_HINT = 'expected per-section { ok, errorCount, warningCount, infoCount, findings[] }';

/**
 * Parse and validate one check report (JSON text). Throws with the format
 * version prefix when the shape does not match the locked contract.
 */
export function parseCheckReport(text) {
  let raw;
  try {
    raw = JSON.parse(text);
  } catch (error) {
    throw new Error(`${CHECK_REPORT_FORMAT_VERSION}: report is not valid JSON (${String(error.message)})`);
  }
  if (raw === null || typeof raw !== 'object' || typeof raw.ok !== 'boolean') {
    throw new Error(`${CHECK_REPORT_FORMAT_VERSION}: missing top-level boolean "ok" — format changed`);
  }
  const sections = {};
  for (const [key, value] of Object.entries(raw)) {
    if (value === null || typeof value !== 'object' || !Array.isArray(value.findings)) continue;
    if (typeof value.errorCount !== 'number' || typeof value.warningCount !== 'number') {
      throw new Error(`${CHECK_REPORT_FORMAT_VERSION}: section "${key}" is missing numeric counts (${FINDING_SHAPE_HINT}) — format changed`);
    }
    sections[key] = value;
  }
  if (Object.keys(sections).length === 0) {
    throw new Error(`${CHECK_REPORT_FORMAT_VERSION}: no findings sections found (${FINDING_SHAPE_HINT}) — format changed`);
  }
  return { ok: raw.ok, strict: raw.strict === true, sections, formatVersion: CHECK_REPORT_FORMAT_VERSION };
}

/**
 * Semantic namespace of a finding's DOM selector. The prefixes are produced by
 * the adapter (`scene-html.ts`) and are the join key for the violation map:
 * `#caption-*` (host captions), `#content-*` / `#host-*` (scene elements and
 * instances), `[data-composition-id]` (scene-level, e.g. dead stretches).
 */
export function namespaceOf(selector) {
  if (typeof selector !== 'string') return 'other';
  if (selector.startsWith('#caption-')) return 'caption';
  if (selector.startsWith('#content-')) return 'content';
  if (selector.startsWith('#host-')) return 'host';
  if (selector.startsWith('[data-composition-id')) return 'scene';
  return 'other';
}

/** Flatten all findings with namespace and code counts. Throws on drift. */
export function summarizeCheckReport(parsed) {
  const findings = [];
  const byCode = {};
  const byNamespace = {};
  for (const [section, value] of Object.entries(parsed.sections)) {
    for (const finding of value.findings) {
      if (typeof finding.code !== 'string' || typeof finding.selector !== 'string') {
        throw new Error(`${CHECK_REPORT_FORMAT_VERSION}: finding in "${section}" is missing code/selector — format changed`);
      }
      findings.push({
        section,
        code: finding.code,
        severity: finding.severity,
        selector: finding.selector,
        time: finding.time,
        sourceFile: finding.sourceFile,
        message: finding.message,
        fixHint: finding.fixHint,
      });
      byCode[finding.code] = (byCode[finding.code] ?? 0) + 1;
      const namespace = namespaceOf(finding.selector);
      byNamespace[namespace] = (byNamespace[namespace] ?? 0) + 1;
    }
  }
  return { ok: parsed.ok, strict: parsed.strict, findings, byCode, byNamespace };
}

/** Newest saved check report for a rendered project, if any. */
export function newestCheckReportPath(projectDir) {
  const dir = join(projectDir, '.hyperframes', 'artifacts', 'checks');
  let entries;
  try {
    entries = readdirSync(dir);
  } catch {
    return undefined;
  }
  let newest;
  let newestMs = -1;
  for (const name of entries) {
    if (!name.endsWith('.json')) continue;
    const full = join(dir, name);
    const ms = statSync(full).mtimeMs;
    if (ms > newestMs) {
      newestMs = ms;
      newest = full;
    }
  }
  return newest;
}

/**
 * Wait for the check report of a run that started at `sinceMs`. The CLI writes
 * the report asynchronously and may still be flushing right after process
 * exit, so a single read races. Polls until a report newer than `sinceMs`
 * appears; on timeout returns the newest existing report with `stale: true`
 * (or `undefined` when the project has no reports at all).
 */
export async function waitForCheckReportNewerThan(projectDir, sinceMs, { timeoutMs = 6000, intervalMs = 400 } = {}) {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const path = newestCheckReportPath(projectDir);
    if (path !== undefined) {
      let mtimeMs = 0;
      try {
        mtimeMs = statSync(path).mtimeMs;
      } catch {
        mtimeMs = 0;
      }
      if (mtimeMs >= sinceMs) return { path, stale: false };
      if (Date.now() >= deadline) return { path, stale: true };
    } else if (Date.now() >= deadline) {
      return { path: undefined, stale: true };
    }
    await new Promise((resolve) => setTimeout(resolve, intervalMs));
  }
}
