/**
 * Node package format: the manifest sidecar plus the bundle, as text.
 *
 * This mirrors `node-compiler/scripts/lib/node-package.ts` field for field.
 * That helper is a tooling script outside the compiler package's `exports`, so
 * the arrangement layer re-implements it instead of importing an unpublished
 * path. `tests/package-parity.test.ts` asserts both produce identical bytes, so
 * the two copies cannot drift apart silently.
 */
import { createHash } from 'node:crypto';

import { bundleHash, serializeBundle } from 'semantic-node-compiler/artifacts';
import type { ArtifactBundle } from 'semantic-node-compiler';

/** The consumer profile every node package is published under. */
export const CONSUMER_PROFILE = 'reference-svg-v9@1';

/**
 * Who paints the node's page background (mirror of the reference builder).
 *
 * - `page`: the node IS a whole-page scene; the consumer paints its
 *   `scene.style.background` as an opaque full-viewport rect.
 * - `transparent`: the node is a layer on the host canvas; the consumer never
 *   paints a page background, wherever the host places it.
 *
 * The field is REQUIRED in the manifest and in the host's strict decoder, so
 * it is always written. The default is `transparent`, the safe side: a layer
 * exported without it still renders correctly, while a whole-page scene
 * exported without it merely loses its background (visible, not fatal).
 */
export type NodeBackground = 'page' | 'transparent';

const BACKGROUNDS: readonly NodeBackground[] = ['page', 'transparent'];

/** Workspace id segment must stay a safe path piece of the storage key. */
const WORKSPACE_PATTERN = /^[a-z0-9][a-z0-9_-]*$/u;

/** ploykit's `node.manifest.json` shape. */
export interface NodePackageManifest {
  manifestVersion: '1';
  consumerProfile: typeof CONSUMER_PROFILE;
  artifactProtocol: '9';
  manifestKey: string;
  bundleKey: string;
  bundleHash: string;
  bundleBytesSha256: string;
  nodeId: string;
  background: NodeBackground;
  viewport: { width: number; height: number };
  frameRate: { numerator: number; denominator: number };
  frameCount: number;
  requirements: string[];
  assets: { assetId: string; mimeType: string; hash: string }[];
  fontFamilies: string[];
  anchors: string[];
  events: Record<string, { start: number; end: number }>;
}

export interface NodePackageTexts {
  manifest: NodePackageManifest;
  /** `node.manifest.json` text (two-space JSON + trailing newline). */
  manifestText: string;
  /** `node.bundle.json` text. */
  bundleText: string;
  bundleHash: string;
  bundleBytesSha256: string;
}

type AssetTriple = { assetId: string; mimeType: string; hash: string };

function sha256(text: string): string {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

function collectAssets(bundle: ArtifactBundle, into = new Map<string, AssetTriple>()): AssetTriple[] {
  for (const asset of bundle.artifact.assets) {
    if (!into.has(asset.assetId)) {
      into.set(asset.assetId, { assetId: asset.assetId, mimeType: asset.mimeType, hash: asset.hash });
    }
  }
  for (const child of bundle.children) collectAssets(child, into);
  return [...into.values()].sort((left, right) => left.assetId.localeCompare(right.assetId));
}

function collectFonts(bundle: ArtifactBundle, into = new Set<string>()): string[] {
  const { artifact } = bundle;
  for (const element of artifact.scene.elements) {
    if (element.content?.type === 'text') into.add(element.content.fontFamily);
    if (typeof element.style.fontFamily === 'string') into.add(element.style.fontFamily);
  }
  for (const relation of artifact.scene.relations) {
    if (relation.label !== undefined) into.add(relation.label.fontFamily);
  }
  for (const child of bundle.children) collectFonts(child, into);
  return [...into].sort();
}

/**
 * Build the manifest and the bundle text of one compiled node.
 *
 * `bundleHash` is the semantic identity (children included) the host stores;
 * `bundleBytesSha256` is the sha256 of exactly `bundleText`. They are
 * deliberately separate values.
 */
export function buildNodePackageTexts(input: {
  bundle: ArtifactBundle;
  workspace: string;
  /** Who paints the page background; defaults to `transparent` like the reference. */
  background?: NodeBackground;
}): NodePackageTexts {
  if (!WORKSPACE_PATTERN.test(input.workspace)) {
    throw new Error(`invalid workspace id "${input.workspace}"; use lowercase letters, digits, "_" or "-".`);
  }
  // Runtime guard as well as the type: anything other than the two declared
  // values must not produce a manifest the strict host rejects.
  //
  // Only an ABSENT argument (`undefined`) takes the default. `null` is a
  // present, wrong value and is refused: `??` would treat it like "omitted"
  // and quietly stamp a transparent node (mirrors the reference builder).
  const background = input.background === undefined ? 'transparent' : input.background;
  if (!BACKGROUNDS.includes(background)) {
    throw new Error(`invalid background ${JSON.stringify(input.background) ?? 'undefined'}; use "page" or "transparent".`);
  }
  const bundleText = serializeBundle(input.bundle);
  const hash = bundleHash(input.bundle);
  const bundleBytesSha256 = sha256(bundleText);
  const { artifact } = input.bundle;
  const manifest: NodePackageManifest = {
    manifestVersion: '1',
    consumerProfile: CONSUMER_PROFILE,
    artifactProtocol: '9',
    manifestKey: `video/${input.workspace}/nodes/${hash}.manifest.json`,
    bundleKey: `video/${input.workspace}/nodes/${hash}.bundle.json`,
    bundleHash: hash,
    bundleBytesSha256,
    nodeId: artifact.nodeId,
    background,
    viewport: { ...artifact.scene.viewport },
    frameRate: {
      numerator: artifact.temporal.frameRate.numerator,
      denominator: artifact.temporal.frameRate.denominator,
    },
    frameCount: artifact.temporal.frameCount,
    requirements: [...artifact.requirements],
    assets: collectAssets(input.bundle),
    fontFamilies: collectFonts(input.bundle),
    anchors: Object.keys(artifact.boundary.anchors).sort(),
    events: Object.fromEntries(
      Object.entries(artifact.boundary.events)
        .sort(([left], [right]) => left.localeCompare(right))
        .map(([name, window]) => [name, { start: window.start, end: window.end }]),
    ),
  };
  return {
    manifest,
    manifestText: `${JSON.stringify(manifest, null, 2)}\n`,
    bundleText,
    bundleHash: hash,
    bundleBytesSha256,
  };
}

export { sha256 };
