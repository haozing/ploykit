import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';

import { stableStringify } from 'semantic-node-compiler';
import type {
  AssetIntrinsicSize,
  AssetPrepareInput,
  AssetProvider,
  Outcome,
  PreparedAsset,
  PreparedAssetSnapshot,
} from 'semantic-node-compiler/spi';

import {
  detectAssetFormat,
  rasterIntrinsicSize,
  svgIntrinsicSize,
} from './formats.js';
import type { DetectedAssetFormat, LocalAssetMimeType } from './formats.js';

/**
 * Local file asset provider.
 *
 * `createLocalFileAssets` maps logical asset ids to files on the local
 * filesystem and supports SVG plus the raster formats an authoring preview
 * needs (PNG, JPEG, WebP). The format is detected from the file bytes, not
 * from the extension, so a screenshot renamed `.img` still resolves as PNG
 * and a mislabeled file fails instead of being published under a wrong MIME
 * type.
 *
 * The provider publishes only hashes, MIME types and intrinsic sizes (the
 * Artifact never contains bytes or URLs). `resolveAsset` returns a data URI
 * synchronously so a renderer can inline images without I/O during frame
 * rendering:
 * - SVG: `data:image/svg+xml;base64,<utf8 source>`
 * - raster: `data:<mime>;base64,<raw bytes>`
 *
 * Trust model: files are read from local paths only; URL schemes and data
 * URIs are rejected. SVG source is trusted input (the provider hashes and
 * embeds it, it does not sanitize scripts, `foreignObject` or external
 * references). Raster bytes are embedded verbatim and never decoded beyond
 * the header fields used for intrinsic size.
 *
 * `createLocalSvgAssets` is the SVG-only wrapper kept for existing callers;
 * it has the same shape and only accepts SVG documents.
 */

export interface LocalFileAssetOptions {
  /** Logical asset id -> absolute local file path. */
  files: Record<string, string>;
  /**
   * Optional intrinsic-size overrides keyed by asset id. An override always
   * wins over the size parsed from the file, for every supported format.
   */
  intrinsicSize?: Record<string, AssetIntrinsicSize>;
  /**
   * Restrict which detected formats are accepted. Defaults to all supported
   * formats: `image/svg+xml`, `image/png`, `image/jpeg`, `image/webp`.
   */
  allowedMimeTypes?: readonly LocalAssetMimeType[];
}

export interface LocalFileAssets {
  provider: AssetProvider;
  resolveAsset(assetId: string): string | undefined;
}

/** Options for the SVG-only wrapper; same shape as `LocalFileAssetOptions`. */
export type LocalSvgAssetOptions = LocalFileAssetOptions;

/** Result of the SVG-only wrapper; same shape as `LocalFileAssets`. */
export type LocalSvgAssets = LocalFileAssets;

interface StoredAsset {
  assetId: string;
  mimeType: string;
  hash: string;
  intrinsicSize: AssetIntrinsicSize | undefined;
  dataUri: string;
  failed: boolean;
  failureReason: string | undefined;
}

const ALL_MIME_TYPES: readonly LocalAssetMimeType[] = Object.freeze([
  'image/svg+xml',
  'image/png',
  'image/jpeg',
  'image/webp',
]);

const SVG_ONLY: readonly LocalAssetMimeType[] = Object.freeze(['image/svg+xml']);

const URL_SCHEME = /^([a-z][a-z0-9+.-]*):/iu;

function sha256(text: string): string {
  return `sha256:${createHash('sha256').update(text, 'utf8').digest('hex')}`;
}

function sha256Bytes(bytes: Buffer): string {
  return `sha256:${createHash('sha256').update(bytes).digest('hex')}`;
}

/** URL schemes (http:, data:, file:, ...) are rejected; `C:` is a path. */
function isRemoteReference(path: string): boolean {
  const match = URL_SCHEME.exec(path);
  return match !== null && (match[1]?.length ?? 0) > 1;
}

function failedAsset(
  assetId: string,
  mimeType: string,
  hash: string,
  failureReason: string,
  intrinsicSize: AssetIntrinsicSize | undefined,
): StoredAsset {
  return { assetId, mimeType, hash, intrinsicSize, dataUri: '', failed: true, failureReason };
}

function loadAsset(
  assetId: string,
  path: string,
  override: AssetIntrinsicSize | undefined,
  options: {
    allowedMimeTypes: readonly LocalAssetMimeType[];
    defaultMimeType: string;
  },
): StoredAsset {
  if (isRemoteReference(path)) {
    return failedAsset(
      assetId,
      options.defaultMimeType,
      sha256(`${assetId}:remote`),
      `asset "${assetId}" maps to "${path}"; remote URLs and data URIs are not supported, map a local file path`,
      override,
    );
  }

  let bytes: Buffer;
  try {
    bytes = readFileSync(path);
  } catch (error) {
    return failedAsset(
      assetId,
      options.defaultMimeType,
      sha256(`${assetId}:missing`),
      error instanceof Error ? error.message : String(error),
      override,
    );
  }

  const format: DetectedAssetFormat | undefined = detectAssetFormat(bytes);
  if (format === undefined) {
    return failedAsset(
      assetId,
      'application/octet-stream',
      sha256Bytes(bytes),
      `unsupported asset type for "${path}": expected SVG, PNG, JPEG, or WebP content detected from magic bytes, regardless of extension`,
      override,
    );
  }

  if (!options.allowedMimeTypes.includes(format.mimeType)) {
    return failedAsset(
      assetId,
      format.mimeType,
      sha256Bytes(bytes),
      `asset "${assetId}" is ${format.mimeType}, but this provider only accepts ${options.allowedMimeTypes.join(', ')}`,
      override,
    );
  }

  if (format.kind === 'svg') {
    const source = bytes.toString('utf8');
    return {
      assetId,
      mimeType: format.mimeType,
      hash: sha256(source),
      intrinsicSize: override ?? svgIntrinsicSize(source),
      dataUri: `data:image/svg+xml;base64,${Buffer.from(source, 'utf8').toString('base64')}`,
      failed: false,
      failureReason: undefined,
    };
  }

  const parsed = rasterIntrinsicSize(format.kind, bytes);
  if (!parsed.ok) {
    return failedAsset(
      assetId,
      format.mimeType,
      sha256Bytes(bytes),
      `invalid ${format.kind.toUpperCase()} asset "${assetId}": ${parsed.reason}`,
      override,
    );
  }

  return {
    assetId,
    mimeType: format.mimeType,
    hash: sha256Bytes(bytes),
    intrinsicSize: override ?? parsed.intrinsicSize,
    dataUri: `data:${format.mimeType};base64,${bytes.toString('base64')}`,
    failed: false,
    failureReason: undefined,
  };
}

function createAssets(options: LocalFileAssetOptions): LocalFileAssets {
  const allowedMimeTypes = options.allowedMimeTypes ?? ALL_MIME_TYPES;
  const defaultMimeType = allowedMimeTypes.length === 1 && allowedMimeTypes[0] === 'image/svg+xml'
    ? 'image/svg+xml'
    : 'application/octet-stream';
  const stored = new Map<string, StoredAsset>();
  const snapshots = new Map<string, PreparedAssetSnapshot>();

  function asset(assetId: string): StoredAsset {
    const cached = stored.get(assetId);
    if (cached !== undefined) return cached;
    const path = options.files[assetId];
    const loaded = path === undefined
      ? failedAsset(
        assetId,
        defaultMimeType,
        sha256(`${assetId}:missing`),
        `asset "${assetId}" is not mapped to a file`,
        options.intrinsicSize?.[assetId],
      )
      : loadAsset(assetId, path, options.intrinsicSize?.[assetId], {
        allowedMimeTypes,
        defaultMimeType,
      });
    stored.set(assetId, loaded);
    return loaded;
  }

  const provider: AssetProvider = {
    async prepare(input: AssetPrepareInput): Promise<Outcome<PreparedAssetSnapshot>> {
      const ids = [...new Set(input.assetIds)].sort();
      const cacheKey = `${input.snapshotRef ?? 'live'}:${ids.join(',')}`;
      const cached = snapshots.get(cacheKey);
      if (cached !== undefined) return { ok: true, value: cached, diagnostics: [] };

      const assets: Record<string, PreparedAsset> = {};
      for (const assetId of ids) {
        const entry = asset(assetId);
        assets[assetId] = {
          assetId,
          mimeType: entry.mimeType,
          hash: entry.hash,
          status: entry.failed ? 'failed' : 'ready',
          ...(entry.failed
            ? { failureReason: entry.failureReason ?? 'failed' }
            : { intrinsicSize: entry.intrinsicSize ?? { width: 0, height: 0 } }),
        };
      }
      const snapshot: PreparedAssetSnapshot = Object.freeze({
        hash: sha256(stableStringify({ assets })),
        requestedIds: ids,
        ...(input.snapshotRef !== undefined ? { snapshotRef: input.snapshotRef } : {}),
        assets,
      });
      snapshots.set(cacheKey, snapshot);
      return { ok: true, value: snapshot, diagnostics: [] };
    },
  };

  return {
    provider,
    resolveAsset(assetId: string): string | undefined {
      const entry = asset(assetId);
      return entry.failed || entry.dataUri.length === 0 ? undefined : entry.dataUri;
    },
  };
}

/**
 * Creates an asset provider for local SVG, PNG, JPEG and WebP files.
 *
 * Format detection is content-based (magic bytes); extensions are ignored.
 * Unknown or corrupt headers become `status: 'failed'` records with a reason
 * instead of being embedded under a guessed MIME type.
 */
export function createLocalFileAssets(options: LocalFileAssetOptions): LocalFileAssets {
  return createAssets(options);
}

/**
 * Creates the SVG-only provider used by existing callers.
 *
 * This is a thin wrapper over `createLocalFileAssets` restricted to
 * `image/svg+xml`; SVG behavior (hash of the UTF-8 text, 24x24 fallback,
 * `data:image/svg+xml;base64,...`) is unchanged. Raster files are rejected
 * with a clear failure instead of being embedded as SVG; use
 * `createLocalFileAssets` for PNG/JPEG/WebP.
 */
export function createLocalSvgAssets(options: LocalSvgAssetOptions): LocalSvgAssets {
  return createAssets({ ...options, allowedMimeTypes: SVG_ONLY });
}

export {
  detectAssetFormat,
  isSvgDocument,
  jpegIntrinsicSize,
  pngIntrinsicSize,
  rasterIntrinsicSize,
  svgIntrinsicSize,
  webpIntrinsicSize,
} from './formats.js';
export type {
  DetectedAssetFormat,
  IntrinsicSizeResult,
  LocalAssetKind,
  LocalAssetMimeType,
} from './formats.js';
