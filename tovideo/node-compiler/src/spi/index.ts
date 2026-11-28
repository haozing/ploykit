/**
 * Backend SPI surface: the ports a host must implement to feed the compiler
 * (assets, measurements) or to consume its artifacts (animation, render), plus
 * the shared capability vocabulary and the contract conformance suite.
 *
 * Fakes live in `./testing` so production integrations cannot accidentally
 * ship them as their backend.
 */

export type { Capability, CapabilitySet } from '../contract/capabilities.js';
export {
  capabilitySet,
  missingCapabilities,
  unionCapabilities,
} from '../contract/capabilities.js';
/**
 * The closed capability vocabulary. Hosts need to enumerate it to decide
 * whether an artifact's `requirements` are executable; it is an ABI value, not
 * an implementation detail.
 */
export { CAPABILITIES } from '../contract/vocabulary.js';

export type {
  AssetIntrinsicSize,
  AssetRef,
  PreparedAsset,
  PreparedAssetSnapshot,
} from '../contract/assets.js';
export type {
  MeasuredText,
  MeasurementProviderIdentity,
  MeasurementRequest,
  MeasurementSnapshot,
  TextAlign,
  TextLine,
  TextMeasureRequest,
} from '../contract/measurements.js';
export { measurementContextKey } from '../contract/measurements.js';
export type { Diagnostic, DiagnosticPhase, DiagnosticSeverity, Outcome } from '../contract/diagnostics.js';
export type { NodeArtifact } from '../contract/artifact.js';

export type { AssetPrepareInput, AssetProvider, AssetResolver } from './assets.js';
export type { MeasurementProvider } from './measurements.js';
export type { AnimationBackend, AnimationSession, AnimationSessionInput, HostTarget } from './animation.js';
export type { RenderBackend, RenderInput, RenderResult } from './render.js';

export {
  checkAnimationBackendContract,
  checkRenderBackendContract,
  checkRequiredCapabilities,
} from './contract-suite.js';
export type { ContractCheckResult } from './contract-suite.js';
