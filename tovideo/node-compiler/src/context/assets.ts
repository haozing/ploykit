import type { PreparedAsset, PreparedAssetSnapshot } from '../contract/assets.js';
import type { Diagnostic, Outcome } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import { isPlainObject } from '../contract/json.js';
import type { NodeSpec } from '../contract/node.js';
import { array, boolean, number, object, record, string, type Schema } from '../contract/schema.js';
import type { AssetProvider } from '../spi/assets.js';
import { readProviderOutcome } from './provider-outcome.js';

const rationalSchema = object({
  numerator: number({ safeInteger: true, positive: true }),
  denominator: number({ safeInteger: true, positive: true }),
});

const mediaSchema = object({
  durationSeconds: rationalSchema,
  sourceFrameRate: rationalSchema,
  hasAudio: boolean(),
}, { optional: ['sourceFrameRate'] });

const preparedAssetSchema = object({
  assetId: string({ nonEmpty: true }),
  mimeType: string({ nonEmpty: true }),
  hash: string({ nonEmpty: true }),
  status: string({ values: ['ready', 'failed'] }),
  intrinsicSize: object({ width: number({ positive: true }), height: number({ positive: true }) }),
  media: mediaSchema,
  failureReason: string(),
}, { optional: ['intrinsicSize', 'media', 'failureReason'] });

const assetSnapshotSchema = object({
  hash: string({ nonEmpty: true }),
  requestedIds: array(string()),
  snapshotRef: string({ nonEmpty: true }),
  assets: record(preparedAssetSchema),
}, { optional: ['snapshotRef'] }) as unknown as Schema<PreparedAssetSnapshot>;

/**
 * Collects logical asset ids referenced by image elements. Only the node-local
 * closure is considered; remote URLs never appear here.
 */
export function collectAssetIds(spec: NodeSpec): string[] {
  const ids = new Set<string>();
  for (const element of spec.elements) {
    if (element.content?.type === 'image' || element.content?.type === 'video') {
      ids.add(element.content.asset);
    }
  }
  return [...ids].sort();
}

export async function prepareAssets(
  provider: AssetProvider,
  spec: NodeSpec,
  snapshotRef?: string,
): Promise<Outcome<PreparedAssetSnapshot>> {
  const assetIds = collectAssetIds(spec);
  let raw: unknown;
  try {
    raw = await provider.prepare({
      assetIds,
      ...(snapshotRef !== undefined ? { snapshotRef } : {}),
    });
  } catch (error) {
    return {
      ok: false,
      errors: [diagnostic({
        code: 'ASSET_PROVIDER_FAILED',
        phase: 'context',
        path: '$.assets',
        message: 'Asset preparation failed.',
        detail: error instanceof Error ? error.message : String(error),
      })],
      diagnostics: [],
    };
  }
  return readProviderOutcome(raw, {
    schema: assetSnapshotSchema,
    invalidCode: 'ASSET_PROVIDER_FAILED',
    snapshotCode: 'ASSET_SNAPSHOT_INVALID',
    path: '$.assets',
  });
}

/**
 * A snapshot is only usable for the request that produced it. Providers are
 * external ports, so their answer is treated as untrusted data: it must echo
 * the requested ids (and the requested pin, when one was supplied) and every
 * requested asset must have a record.
 */
export function verifyAssetSnapshot(
  snapshot: PreparedAssetSnapshot,
  requestedIds: string[],
  snapshotRef?: string,
): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const assets: Record<string, PreparedAsset> = isPlainObject(snapshot.assets)
    ? snapshot.assets as Record<string, PreparedAsset>
    : {};
  const expected = [...requestedIds].sort();

  // `requestedIds` is required by the contract, but a provider is a port: read
  // it defensively and fall back to the snapshot keys when it is missing.
  const rawRequestedIds: unknown = (snapshot as { requestedIds?: unknown }).requestedIds;
  let declared: string[] | undefined;
  if (rawRequestedIds === undefined) {
    declared = Object.keys(assets).sort();
  } else if (Array.isArray(rawRequestedIds) && rawRequestedIds.every((item) => typeof item === 'string')) {
    declared = rawRequestedIds as string[];
  }
  const matchesRequest = declared !== undefined
    && declared.length === expected.length
    && declared.every((assetId, index) => assetId === expected[index]);
  if (!matchesRequest) {
    diagnostics.push(diagnostic({
      code: 'ASSET_SNAPSHOT_MISMATCH',
      phase: 'context',
      path: '$.assets',
      message: 'Asset snapshot does not match the assets requested for this compile.',
      detail: declared === undefined
        ? `Requested: [${expected.join(', ')}]; the snapshot declares a malformed requestedIds list.`
        : `Requested: [${expected.join(', ')}]; snapshot declares: [${declared.join(', ')}].`,
    }));
  }

  for (const assetId of expected) {
    if (!Object.hasOwn(assets, assetId)) {
      diagnostics.push(diagnostic({
        code: 'ASSET_SNAPSHOT_MISMATCH',
        phase: 'context',
        path: `$.assets.${assetId}`,
        message: `Asset snapshot has no record for the requested asset "${assetId}".`,
        ref: assetId,
      }));
      continue;
    }
    const record = assets[assetId];
    if (record === undefined || typeof record !== 'object' || record.assetId !== assetId) {
      diagnostics.push(diagnostic({
        code: 'ASSET_SNAPSHOT_MISMATCH',
        phase: 'context',
        path: `$.assets.${assetId}`,
        message: `Asset snapshot record under "${assetId}" does not declare assetId "${assetId}".`,
        detail: `Received assetId "${String(record?.assetId)}".`,
        ref: assetId,
      }));
    }
  }

  // The provider must echo exactly the requested key set: any extra record is
  // an unrequested asset that must not leak into the artifact or diagnostics.
  for (const assetId of Object.keys(assets).sort()) {
    if (expected.includes(assetId)) continue;
    diagnostics.push(diagnostic({
      code: 'ASSET_SNAPSHOT_MISMATCH',
      phase: 'context',
      path: `$.assets.${assetId}`,
      message: `Asset snapshot contains an unrequested asset record "${assetId}".`,
      ref: assetId,
    }));
  }

  if (snapshotRef !== undefined && snapshot.snapshotRef !== snapshotRef) {
    diagnostics.push(diagnostic({
      code: 'ASSET_SNAPSHOT_MISMATCH',
      phase: 'context',
      path: '$.assets',
      message: 'Asset snapshot was not produced for the requested snapshotRef.',
      detail: snapshot.snapshotRef === undefined
        ? `Requested snapshotRef "${snapshotRef}", but the snapshot does not declare one.`
        : `Requested snapshotRef "${snapshotRef}", snapshot declares "${snapshot.snapshotRef}".`,
    }));
  }

  return diagnostics;
}

/**
 * Failed assets are hard errors: the artifact must never pretend a remote or
 * broken asset is ready. Only assets this compile actually requested can fail
 * it; an extra unrequested record is ignored here (and rejected by snapshot
 * verification).
 */
export function failedAssetDiagnostics(
  snapshot: PreparedAssetSnapshot,
  requestedIds?: readonly string[],
): Diagnostic[] {
  const assets: Record<string, PreparedAsset> = isPlainObject(snapshot.assets)
    ? snapshot.assets as Record<string, PreparedAsset>
    : {};
  const ids = requestedIds === undefined ? Object.keys(assets) : requestedIds;
  const diagnostics: Diagnostic[] = [];
  for (const assetId of ids) {
    if (!Object.hasOwn(assets, assetId)) continue;
    const asset = assets[assetId];
    if (asset !== undefined && asset.status === 'ready') continue;
    diagnostics.push(diagnostic({
      code: 'ASSET_UNAVAILABLE',
      phase: 'context',
      path: `$.assets.${assetId}`,
      message: `Asset "${assetId}" is not ready.`,
      detail: asset?.failureReason ?? 'The asset provider did not return a ready record.',
      ref: assetId,
    }));
  }
  return diagnostics;
}
