/**
 * Public surface of `node-pack-sdk`.
 *
 * This package owns the only pack assembly protocol: Pack manifests,
 * registration order, protocol and declaration consistency checks and the
 * composed Algorithm Set. Registries are never sealed here; the caller seals
 * them when it creates the compiler or video compiler.
 */
export {
  ALGORITHM_FAMILIES,
  PackError,
  type AlgorithmFamily,
  type PackRegistrationContext,
  type PartialAlgorithmSelections,
  type NodeExtensionPack,
  type NodePackManifest,
} from './pack.js';
export {
  DEFAULT_COMPOSED_ALGORITHM_SET_VERSION,
  composeNodePacks,
  composeNodePacksWithReport,
  type NodePackCompositionReport,
} from './compose.js';
export {
  DECLARATION_SPEC_VERSION,
  compileComponentDeclaration,
  declarationHash,
  DECLARATION_DIAGNOSTIC_CODES,
  DECLARATION_DIAGNOSTIC_PHASE,
  DECLARATION_PRIMITIVES,
  MAX_DECLARATION_CHILDREN,
  MAX_DECLARATION_INPUT_PROPERTIES,
  MAX_DECLARATION_LENGTH_OFFSET,
  MAX_DECLARATION_MOTIONS,
  MAX_DECLARATION_PATH_POINTS,
  MAX_DECLARATION_STRING_LENGTH,
  DeclarationRuntimeError,
} from './declarative/index.js';
export type {
  CompileComponentDeclarationOptions,
  CompileComponentDeclarationResult,
  CompiledComponentDeclaration,
  ComponentDeclaration,
  DeclarationChild,
  DeclarationDiagnostic,
  DeclarationDiagnosticCode,
  DeclarationFrame,
  DeclarationMotion,
  DeclarationPrimitive,
  DeclarationTemplate,
  LengthExpression,
  RejectedComponentDeclaration,
  TextExpression,
} from './declarative/index.js';
