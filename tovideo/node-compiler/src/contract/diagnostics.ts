import type { DiagnosticPhase, DiagnosticSeverity } from './vocabulary.js';

export type { DiagnosticPhase, DiagnosticSeverity } from './vocabulary.js';
export { DIAGNOSTIC_PHASES, DIAGNOSTIC_SEVERITIES } from './vocabulary.js';

/**
 * Every diagnostic carries a stable code, the phase that produced it, a
 * node-local JSON path and both a caller-facing message and a developer detail.
 */
export interface Diagnostic {
  readonly code: string;
  readonly phase: DiagnosticPhase;
  readonly severity: DiagnosticSeverity;
  readonly path: string;
  readonly ref?: string;
  readonly message: string;
  readonly detail?: string;
  readonly degraded?: boolean;
}

export interface DiagnosticInput {
  code: string;
  phase: DiagnosticPhase;
  path: string;
  message: string;
  severity?: DiagnosticSeverity;
  ref?: string;
  detail?: string;
  degraded?: boolean;
}

export function diagnostic(input: DiagnosticInput): Diagnostic {
  return {
    code: input.code,
    phase: input.phase,
    severity: input.severity ?? 'error',
    path: input.path,
    message: input.message,
    ...(input.ref !== undefined ? { ref: input.ref } : {}),
    ...(input.detail !== undefined ? { detail: input.detail } : {}),
    ...(input.degraded !== undefined ? { degraded: input.degraded } : {}),
  };
}

export function errorDiagnostic(input: Omit<DiagnosticInput, 'severity'>): Diagnostic {
  return diagnostic({ ...input, severity: 'error' });
}

export function warningDiagnostic(input: Omit<DiagnosticInput, 'severity'>): Diagnostic {
  return diagnostic({ ...input, severity: 'warning' });
}

export function infoDiagnostic(input: Omit<DiagnosticInput, 'severity'>): Diagnostic {
  return diagnostic({ ...input, severity: 'info' });
}

export function isError(diagnostic_: Diagnostic): boolean {
  return diagnostic_.severity === 'error';
}

export function hasErrors(diagnostics: readonly Diagnostic[]): boolean {
  return diagnostics.some(isError);
}

/**
 * Uniform outcome for solvers: either a value (possibly with warnings) or hard
 * errors. A hard error must never be returned together with a usable value.
 */
export type Outcome<T> =
  | { readonly ok: true; readonly value: T; readonly diagnostics: Diagnostic[] }
  | { readonly ok: false; readonly errors: Diagnostic[]; readonly diagnostics: Diagnostic[] };
