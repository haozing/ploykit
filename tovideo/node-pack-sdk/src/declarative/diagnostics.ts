/**
 * Extension-layer diagnostics for ComponentDeclaration@1.
 *
 * These codes are NOT part of the core `diagnostics-catalogue`. They belong to
 * the pack SDK (an extension layer), so they are namespaced `DECLARATION_*`
 * and always carry `phase: 'definition'`. Their shape is the core `Diagnostic`
 * shape, so they can travel in the same array as core diagnostics.
 */

import type { Diagnostic } from 'semantic-node-compiler';

/** Stable codes published by the declaration interpreter. */
export const DECLARATION_DIAGNOSTIC_CODES = [
  // --- shape / version ---
  /** The declaration is not a JSON object, or is not JSON-safe. */
  'DECLARATION_INVALID',
  /** `specVersion` is missing or not `'1'`. */
  'DECLARATION_SPEC_VERSION_UNSUPPORTED',
  /** A field that is not part of ComponentDeclaration@1. */
  'DECLARATION_UNKNOWN_FIELD',
  /** A required field is missing or has the wrong type. */
  'DECLARATION_FIELD_INVALID',
  /** A declaration budget (children, string length, input count) was exceeded. */
  'DECLARATION_BUDGET_EXCEEDED',
  // --- identity ---
  /** `name` / `version` are not the kebab-case identity core requires. */
  'DECLARATION_NAME_INVALID',
  /** Two children share one id, or an id collides with a motion id. */
  'DECLARATION_DUPLICATE_ID',
  // --- template ---
  /** A child type outside `rect|ellipse|text|path|image|video|shape`. */
  'DECLARATION_PRIMITIVE_UNSUPPORTED',
  /** A style key outside the declarable whitelist (filter, opacity, fontFamily...). */
  'DECLARATION_STYLE_KEY_FORBIDDEN',
  /** A frame length is not an integer or `<base><±integer>`. */
  'DECLARATION_EXPRESSION_INVALID',
  /** A text value is not a literal, `$inputs.<key>` or `$inputs.<key> ?? ""`. */
  'DECLARATION_TEXT_EXPRESSION_INVALID',
  /** A text expression names an input key the schema does not declare. */
  'DECLARATION_INPUT_UNKNOWN',
  /** A motion preset is not selected by the target Algorithm Set. */
  'DECLARATION_MOTION_PRESET_UNKNOWN',
  /** A motion target names no child in the template. */
  'DECLARATION_MOTION_TARGET_UNKNOWN',
  /** A resolved frame extends outside the allocated viewport. Runtime only. */
  'DECLARATION_FRAME_OUTSIDE',
] as const;

export type DeclarationDiagnosticCode = (typeof DECLARATION_DIAGNOSTIC_CODES)[number];

/** Every declaration diagnostic is produced at the definition phase. */
export const DECLARATION_DIAGNOSTIC_PHASE = 'definition';

export interface DeclarationDiagnostic extends Diagnostic {
  readonly code: DeclarationDiagnosticCode;
  readonly phase: typeof DECLARATION_DIAGNOSTIC_PHASE;
  readonly severity: 'error';
}

/**
 * Builds one error diagnostic. Declaration validation never emits warnings:
 * a declaration either compiles to a definition or it does not.
 */
export function declarationError(
  code: DeclarationDiagnosticCode,
  path: string,
  message: string,
  detail?: string,
  ref?: string,
): DeclarationDiagnostic {
  return {
    code,
    phase: DECLARATION_DIAGNOSTIC_PHASE,
    severity: 'error',
    path,
    message,
    ...(detail !== undefined ? { detail } : {}),
    ...(ref !== undefined ? { ref } : {}),
  };
}

/**
 * A template-time failure. Core wraps an error thrown by a definition template
 * into a diagnostic that keeps `error.code`, so throwing this from the template
 * surfaces the stable `DECLARATION_*` code in the compile result.
 */
export class DeclarationRuntimeError extends Error {
  override readonly name = 'DeclarationRuntimeError';
  readonly code: DeclarationDiagnosticCode;
  readonly ref: string | undefined;

  constructor(code: DeclarationDiagnosticCode, message: string, ref?: string) {
    super(message);
    this.code = code;
    this.ref = ref;
  }
}
