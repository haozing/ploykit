/**
 * Public surface of the declarative component entry.
 *
 * A `ComponentDeclaration@1` is pure data; `compileComponentDeclaration` turns
 * it into an ordinary `NodeDefinition`. The interpreter lives in the pack SDK
 * because it is an extension layer over core: it defines no algorithm, adds no
 * diagnostic code to the core catalogue, and never evaluates anything.
 */

export {
  DECLARATION_SPEC_VERSION,
  compileComponentDeclaration,
  declarationHash,
} from './compile.js';
export type {
  CompileComponentDeclarationOptions,
  CompileComponentDeclarationResult,
  CompiledComponentDeclaration,
  RejectedComponentDeclaration,
} from './compile.js';
export {
  DECLARATION_DIAGNOSTIC_CODES,
  DECLARATION_DIAGNOSTIC_PHASE,
  DeclarationRuntimeError,
} from './diagnostics.js';
export type {
  DeclarationDiagnostic,
  DeclarationDiagnosticCode,
} from './diagnostics.js';
export type {
  ComponentDeclaration,
  DeclarationChild,
  DeclarationChildBase,
  DeclarationEllipse,
  DeclarationFrame,
  DeclarationImage,
  DeclarationLayout,
  DeclarationMotion,
  DeclarationPath,
  DeclarationPrimitive,
  DeclarationRect,
  DeclarationShape,
  DeclarationSpecVersion,
  DeclarationText,
  DeclarationTimeline,
  DeclarationTemplate,
  DeclarationVideo,
  LengthBase,
  LengthExpression,
  TextExpression,
} from './types.js';
export {
  DECLARATION_PRIMITIVES,
  MAX_DECLARATION_CHILDREN,
  MAX_DECLARATION_INPUT_PROPERTIES,
  MAX_DECLARATION_LENGTH_OFFSET,
  MAX_DECLARATION_MOTIONS,
  MAX_DECLARATION_PATH_POINTS,
  MAX_DECLARATION_STRING_LENGTH,
} from './types.js';
