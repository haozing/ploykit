import type { Diagnostic, Outcome } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import { isPlainObject } from '../contract/json.js';
import {
  array,
  boolean,
  object,
  string,
  validateWith,
  type Schema,
} from '../contract/schema.js';
import { DIAGNOSTIC_PHASES, DIAGNOSTIC_SEVERITIES } from '../contract/vocabulary.js';

const diagnosticSchema = object({
  code: string({ nonEmpty: true }),
  phase: string({ values: DIAGNOSTIC_PHASES }),
  severity: string({ values: DIAGNOSTIC_SEVERITIES }),
  path: string({ nonEmpty: true }),
  ref: string({ nonEmpty: true }),
  message: string(),
  detail: string(),
  degraded: boolean(),
}, { optional: ['ref', 'detail', 'degraded'] });

const diagnosticsSchema = array(diagnosticSchema);

function readDiagnostics(value: unknown): Diagnostic[] | undefined {
  const parsed = validateWith(diagnosticsSchema, value, { phase: 'context', code: 'PROVIDER_OUTCOME_INVALID' });
  return parsed.value as Diagnostic[] | undefined;
}

export interface ProviderOutcomeOptions<T> {
  /** SPIs are outside the trust boundary: the value shape must be proven. */
  schema: Schema<T>;
  /** Code used when the provider's own outcome is malformed. */
  invalidCode: string;
  /** Code used when the provider's value fails its snapshot schema. */
  snapshotCode: string;
  path: string;
}

/**
 * Reads an external provider outcome without trusting it: a malformed shape
 * becomes a diagnostic instead of a TypeError, and a successful but malformed
 * value is rejected before any field is read.
 */
export function readProviderOutcome<T>(raw: unknown, options: ProviderOutcomeOptions<T>): Outcome<T> {
  if (!isPlainObject(raw) || typeof raw.ok !== 'boolean') {
    const failure = diagnostic({
      code: options.invalidCode,
      phase: 'context',
      path: options.path,
      message: 'Provider returned a malformed outcome.',
      detail: 'Expected { ok: true, value } or { ok: false, errors }.',
    });
    return { ok: false, errors: [failure], diagnostics: [failure] };
  }

  if (raw.ok === false) {
    const errors = readDiagnostics(raw.errors);
    const diagnostics = readDiagnostics(raw.diagnostics) ?? [];
    if (errors !== undefined && errors.length > 0) {
      return {
        ok: false,
        errors,
        diagnostics: [...diagnostics, ...errors],
      };
    }
    const failure = diagnostic({
      code: options.invalidCode,
      phase: 'context',
      path: options.path,
      message: 'Provider reported failure without a stable diagnostic.',
    });
    return { ok: false, errors: [failure], diagnostics: [failure] };
  }

  const parsed = validateWith(options.schema, raw.value, { phase: 'context', code: options.snapshotCode });
  if (parsed.value === undefined) {
    return { ok: false, errors: parsed.diagnostics, diagnostics: parsed.diagnostics };
  }
  return { ok: true, value: parsed.value, diagnostics: [] };
}
