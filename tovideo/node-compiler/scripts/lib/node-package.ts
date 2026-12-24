import { createHash } from 'node:crypto';

import type { ArtifactBundle } from '../../src/contract/artifact.js';
import type { AssetRef } from '../../src/contract/assets.js';
import { bundleHash, serializeBundle } from '../../src/artifact/snapshot.js';

/**
 * NodePackage export (component-system plan Task 21).
 *
 * This is tooling, not a core module: it lives under scripts/ so the compiler
 * layer graph stays untouched. A package is a content-addressed bundle plus a
 * sidecar manifest. `bundleHash` (semantic identity, children included) and
 * `bundleBytesSha256` (raw stored bytes) are deliberately separate values.
 */

export const CONSUMER_PROFILE = 'reference-svg-v9@1';

export interface NodePackageAsset {
  assetId: string;
  mimeType: string;
  hash: string;
}

/**
 * Who paints the node's page background (`artifact.scene.style.background`).
 *
 * - `page`: the node IS a whole-page scene. The consumer paints its
 *   `scene.style.background` as an opaque full-viewport rect.
 * - `transparent`: the node is a layer on the host canvas (a character, beam,
 *   title, badge ...). The consumer NEVER paints its own page background,
 *   whatever the artifact's style says and wherever the host places it.
 *
 * This is an explicit declaration, not something the consumer can infer: the
 * previous consumer guessed it from browser layout measurement (a node at
 * 0,0 whose box matched the canvas "owned the page"), so moving a scene 1px
 * silently dropped its background and two stacked full-screen nodes each
 * painted an opaque page over the other.
 */
export type NodeBackground = 'page' | 'transparent';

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
  assets: NodePackageAsset[];
  fontFamilies: string[];
  anchors: string[];
  events: Record<string, { start: number; end: number }>;
  /**
   * The artifact is a beat-locked loop (the Definition declared it): the host
   * embeds it only at its compiled tempo. Written only when TRUE: a loop is a
   * loop by declaration, never by inference, and an absent key reads as an
   * ordinary component — the same contract as the host's Go manifest
   * (`omitempty`). Writing `false` on every package changed the manifest bytes
   * of every existing non-loop package and broke the byte parity between this
   * builder and its copies (free-scene package-parity test).
   */
  beatLocked?: boolean;
}

export interface BuildNodePackageInput {
  bundle: ArtifactBundle;
  /** The Definition's beat-locked declaration (see NodePackageManifest.beatLocked). */
  beatLocked?: boolean;
  /**
   * Who paints the node's page background; see NodeBackground.
   *
   * Always pass it. The field is REQUIRED in the manifest and in the host's
   * strict decoder; the parameter is optional only so that callers which
   * predate it keep building, defaulting to `transparent` — the safe side (the
   * consumer then never paints a page background, instead of covering
   * whatever sits behind the node). A whole-page scene exported without it
   * loses its background, which is visible and caught by the pixel gate,
   * rather than failing to build at all.
   */
  background?: NodeBackground;
  /** Workspace id segment; keys stay inside `video/<workspace>/nodes/`. */
  workspace?: string;
}

export interface NodePackage {
  manifest: NodePackageManifest;
  manifestText: string;
  bundleText: string;
  bundleHash: string;
  bundleBytesSha256: string;
}

const WORKSPACE_PATTERN = /^[a-z0-9][a-z0-9_-]*$/u;

const BACKGROUNDS: readonly NodeBackground[] = ['page', 'transparent'];

function assertBackground(value: unknown): void {
  if (typeof value !== 'string' || !(BACKGROUNDS as readonly string[]).includes(value)) {
    throw new Error(`invalid background ${JSON.stringify(value) ?? 'undefined'}; use "page" or "transparent".`);
  }
}

function sha256(text: string): string {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

function collectAssets(bundle: ArtifactBundle, into = new Map<string, NodePackageAsset>()): NodePackageAsset[] {
  for (const asset of bundle.artifact.assets as AssetRef[]) {
    if (!into.has(asset.assetId)) {
      into.set(asset.assetId, { assetId: asset.assetId, mimeType: asset.mimeType, hash: asset.hash });
    }
  }
  for (const child of bundle.children) collectAssets(child, into);
  return [...into.values()].sort((left, right) => left.assetId.localeCompare(right.assetId));
}

function collectFonts(bundle: ArtifactBundle, into = new Set<string>()): string[] {
  const artifact = bundle.artifact;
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
 * Builds the manifest without touching the bundle bytes. The caller writes
 * `bundleText` verbatim; `bundleBytesSha256` hashes exactly that text.
 */
export function buildNodePackage(input: BuildNodePackageInput): NodePackage {
  const workspace = input.workspace ?? 'ws-demo';
  if (!WORKSPACE_PATTERN.test(workspace)) {
    throw new Error(`invalid workspace id "${workspace}"; use lowercase letters, digits, "_" or "-".`);
  }
  // Runtime guard as well as the type: a JS caller (or a stale build) that
  // passes anything other than the two declared values must not produce a
  // manifest the strict host rejects with an unhelpful decode error.
  //
  // Only an ABSENT argument (`undefined`) takes the default. `null` is a
  // present, wrong value and is refused: `??` would treat it like "omitted"
  // and quietly stamp a transparent node, which is exactly the kind of
  // unearned default the field exists to remove.
  const background = input.background === undefined ? 'transparent' : input.background;
  assertBackground(background);
  const bundleText = serializeBundle(input.bundle);
  const hash = bundleHash(input.bundle);
  const bytesSha = sha256(bundleText);
  const artifact = input.bundle.artifact;
  const manifestKey = `video/${workspace}/nodes/${hash}.manifest.json`;
  const bundleKey = `video/${workspace}/nodes/${hash}.bundle.json`;
  const manifest: NodePackageManifest = {
    manifestVersion: '1',
    consumerProfile: CONSUMER_PROFILE,
    artifactProtocol: '9',
    manifestKey,
    bundleKey,
    bundleHash: hash,
    bundleBytesSha256: bytesSha,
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
    ...(input.beatLocked === true ? { beatLocked: true } : {}),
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
    bundleBytesSha256: bytesSha,
  };
}
