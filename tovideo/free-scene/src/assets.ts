import { createHash } from 'node:crypto';

import { stableStringify } from 'semantic-node-compiler';
import type {
  AssetIntrinsicSize,
  AssetPrepareInput,
  AssetProvider,
  Outcome,
  PreparedAssetSnapshot,
} from 'semantic-node-compiler/spi';

/**
 * AssetProvider that serves one SVG from memory. It never touches the file
 * system and never makes a network request: the bytes are the ones
 * `freezeScene` just sanitized, so the hash it publishes is the identity of
 * exactly what will be uploaded.
 *
 * What it publishes into the artifact is metadata only (id, MIME type, hash,
 * intrinsic size). The bytes themselves travel out of band through
 * `resolveAsset`, as a data URI — the same convention as `assets-local-svg`.
 */
export interface InlineSvgAsset {
  /** Logical asset id the intent refers to. */
  assetId: string;
  /** Normalized SVG source. */
  svg: string;
  /** sha256 of `svg`, 64 lowercase hex chars (no `sha256:` prefix). */
  assetHash: string;
  intrinsicSize: AssetIntrinsicSize;
}

export interface InlineSvgAssets {
  provider: AssetProvider;
  /** `data:image/svg+xml;base64,<base64 of svg>`. */
  resolveAsset(assetId: string): string | undefined;
}

const MIME_TYPE = 'image/svg+xml';

function sha256(value: unknown): string {
  const text = typeof value === 'string' ? value : stableStringify(value);
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

/**
 * Verifies, rather than trusts, that `assetHash` really is the hash of `svg`.
 * The asset hash is the identity the host stores the SVG under; a mismatch
 * would silently attach one document's bytes to another document's name.
 */
function verifiedHash(asset: InlineSvgAsset): string {
  const actual = sha256(asset.svg);
  if (actual !== asset.assetHash) {
    throw new Error(
      `inline asset "${asset.assetId}": declared hash ${asset.assetHash} does not match the svg bytes (${actual}).`,
    );
  }
  return actual;
}

export function createInlineSvgAssets(asset: InlineSvgAsset): InlineSvgAssets {
  const hash = verifiedHash(asset);
  const dataUri = `data:${MIME_TYPE};base64,${Buffer.from(asset.svg, 'utf8').toString('base64')}`;

  const provider: AssetProvider = {
    async prepare(input: AssetPrepareInput): Promise<Outcome<PreparedAssetSnapshot>> {
      const ids = [...new Set(input.assetIds)].sort();
      const assets: PreparedAssetSnapshot['assets'] = {};
      for (const assetId of ids) {
        // The provider holds exactly one asset. Anything else the intent asks
        // for is reported as failed rather than silently aliased to it.
        assets[assetId] = assetId === asset.assetId
          ? {
            assetId,
            mimeType: MIME_TYPE,
            hash: `sha256:${hash}`,
            status: 'ready',
            intrinsicSize: { width: asset.intrinsicSize.width, height: asset.intrinsicSize.height },
          }
          : {
            assetId,
            mimeType: 'application/octet-stream',
            hash: sha256({ assetId, missing: true }),
            status: 'failed',
            failureReason: `Asset "${assetId}" is not the frozen scene asset "${asset.assetId}".`,
          };
      }
      return {
        ok: true,
        value: {
          hash: sha256({ assets }),
          requestedIds: ids,
          ...(input.snapshotRef !== undefined ? { snapshotRef: input.snapshotRef } : {}),
          assets,
        },
        diagnostics: [],
      };
    },
  };

  return {
    provider,
    resolveAsset(assetId: string): string | undefined {
      return assetId === asset.assetId ? dataUri : undefined;
    },
  };
}
