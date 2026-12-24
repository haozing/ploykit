import type { NodeContext, ResolutionContext } from '../contract/context.js';
import type { Diagnostic, Outcome } from '../contract/diagnostics.js';
import { hasErrors } from '../contract/diagnostics.js';
import type { NodeSpec } from '../contract/node.js';
import type { ExpandedStyle } from '../contract/style.js';
import type { AssetProvider } from '../spi/assets.js';
import type { MeasurementProvider } from '../spi/measurements.js';
import { collectAssetIds, failedAssetDiagnostics, prepareAssets, verifyAssetSnapshot } from './assets.js';
import { hashNodeContext } from './node-context.js';
import { buildMeasurementRequest, measureTexts, readMeasurementIdentity, verifyMeasurementSnapshot } from './measurements.js';

export interface PrepareResolutionInput {
  nodeContext: NodeContext;
  spec: NodeSpec;
  style: ExpandedStyle;
  assets: AssetProvider;
  measurements: MeasurementProvider;
}

/**
 * Awaits both ports and freezes one consistent snapshot. Everything after this
 * point is synchronous and deterministic.
 */
export async function prepareResolutionContext(input: PrepareResolutionInput): Promise<Outcome<ResolutionContext>> {
  const assetOutcome = await prepareAssets(input.assets, input.spec, input.nodeContext.assetSnapshotRef);
  if (!assetOutcome.ok) {
    return { ok: false, errors: assetOutcome.errors, diagnostics: assetOutcome.diagnostics };
  }

  // The provider is an external port: verify its answer echoes this request
  // before any record in it is allowed to influence the solve.
  const assetIds = collectAssetIds(input.spec);
  const assetVerification = verifyAssetSnapshot(
    assetOutcome.value,
    assetIds,
    input.nodeContext.assetSnapshotRef,
  );
  if (hasErrors(assetVerification)) {
    return {
      ok: false,
      errors: assetVerification.filter((item) => item.severity === 'error'),
      diagnostics: [...assetOutcome.diagnostics, ...assetVerification],
    };
  }

  const assetErrors = failedAssetDiagnostics(assetOutcome.value, assetIds);
  if (hasErrors(assetErrors)) {
    return { ok: false, errors: assetErrors, diagnostics: [...assetOutcome.diagnostics, ...assetVerification, ...assetErrors] };
  }

  const identityOutcome = readMeasurementIdentity(input.measurements);
  if (!identityOutcome.ok) {
    return {
      ok: false,
      errors: identityOutcome.errors,
      diagnostics: [...assetOutcome.diagnostics, ...assetVerification, ...identityOutcome.diagnostics],
    };
  }

  const request = buildMeasurementRequest(input.spec, input.style, input.nodeContext);
  const measurementOutcome = await measureTexts(input.measurements, request);
  if (!measurementOutcome.ok) {
    return {
      ok: false,
      errors: measurementOutcome.errors,
      diagnostics: [...assetOutcome.diagnostics, ...measurementOutcome.diagnostics],
    };
  }

  const diagnostics: Diagnostic[] = [...assetOutcome.diagnostics, ...measurementOutcome.diagnostics];
  const verification = verifyMeasurementSnapshot(measurementOutcome.value, request, identityOutcome.value);
  diagnostics.push(...verification);
  if (hasErrors(verification)) {
    return {
      ok: false,
      errors: verification.filter((item) => item.severity === 'error'),
      diagnostics,
    };
  }

  return {
    ok: true,
    value: {
      viewport: { ...input.nodeContext.viewport },
      frameRate: { ...input.nodeContext.frameRate },
      seed: input.nodeContext.seed,
      style: input.style,
      assets: assetOutcome.value,
      measurements: measurementOutcome.value,
      measurementIdentity: { ...identityOutcome.value },
      contextHash: hashNodeContext(input.nodeContext),
      assetSnapshotHash: assetOutcome.value.hash,
    },
    diagnostics,
  };
}
