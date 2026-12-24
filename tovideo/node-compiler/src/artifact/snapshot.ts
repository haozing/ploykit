import { createHash } from 'node:crypto';

import type { ArtifactBundle, NodeArtifact } from '../contract/artifact.js';
import type { PublicNodeBoundary } from '../contract/boundary.js';
import type { Diagnostic } from '../contract/diagnostics.js';
import { diagnostic } from '../contract/diagnostics.js';
import { canonicalizeJson, stableStringify } from '../contract/json.js';
import { parseMotionTarget } from '../contract/motion.js';
import { ARTIFACT_PROTOCOL_VERSION } from '../contract/version.js';
import { parseArtifactValue } from './schema.js';

export class ArtifactError extends Error {
  override readonly name = 'ArtifactError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

/** Maximum number of nested bundles (root counts as level 1). */
export const MAX_BUNDLE_DEPTH = 16;

/**
 * Float slack for relation-label cross-checks. `anchorLength` is derived from
 * the same arc-length walk that produced `relation.length`, so anything beyond
 * rounding noise is a real inconsistency, not a rendering preference.
 */
const LABEL_EPSILON = 1e-6;

/** Pretty JSON with canonical bytes: sorted keys, no -0, no unsafe values. */
export function serializeArtifact(artifact: NodeArtifact): string {
  return JSON.stringify(canonicalizeJson(artifact), null, 2);
}

export function artifactHash(artifact: NodeArtifact): string {
  return createHash('sha256').update(stableStringify(artifact), 'utf8').digest('hex');
}

/**
 * Identity of a whole published bundle, children included. Use this (not the
 * top artifact hash) when authenticating a bundle file: swapping a child
 * artifact must change the authenticated value.
 */
export function bundleHash(bundle: ArtifactBundle): string {
  return createHash('sha256').update(stableStringify(bundle), 'utf8').digest('hex');
}

/**
 * Identity of a node's public contract. Parents hash the mapped boundary only,
 * so recompiling a child with different internals (but the same public
 * boundary) keeps the parent artifact byte-identical.
 */
export function boundaryHash(boundary: PublicNodeBoundary): string {
  return createHash('sha256').update(stableStringify(boundary), 'utf8').digest('hex');
}

function error(code: string, path: string, message: string, detail?: string): Diagnostic {
  return diagnostic({ code, phase: 'boundary', path, message, ...(detail !== undefined ? { detail } : {}) });
}

function protocolVersionOf(value: unknown): string | undefined {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return undefined;
  const version = (value as Record<string, unknown>).protocolVersion;
  return typeof version === 'string' ? version : undefined;
}

/**
 * Full leaf validation: strict ABI shape (unknown fields and embedded children
 * rejected) plus cross-field invariants and boundary hash verification.
 */
export function validateArtifact(value: unknown): Diagnostic[] {
  // Version is checked before the shape so a genuine old artifact reports an
  // explicit unsupported-version error even though it lacks the new fields.
  const declaredVersion = protocolVersionOf(value);
  const versionDiagnostics = declaredVersion !== undefined && declaredVersion !== ARTIFACT_PROTOCOL_VERSION
    ? [error(
      'ARTIFACT_UNSUPPORTED_VERSION',
      '$.protocolVersion',
      `Unsupported artifact protocol version "${declaredVersion}".`,
      `This compiler publishes "${ARTIFACT_PROTOCOL_VERSION}"; recompile the artifact.`,
    )]
    : [];
  const parsed = parseArtifactValue(value);
  if (parsed.value === undefined) return [...versionDiagnostics, ...parsed.diagnostics];
  const artifact = parsed.value;
  const diagnostics: Diagnostic[] = [...versionDiagnostics, ...parsed.diagnostics];

  if (artifact.boundary.frameDomain.frameCount !== artifact.temporal.frameCount) {
    diagnostics.push(error(
      'ARTIFACT_BOUNDARY_MISMATCH',
      '$.boundary.frameDomain',
      'Boundary frame domain does not match the temporal plan.',
    ));
  }

  const frameCount = artifact.temporal.frameCount;
  for (const [name, window] of Object.entries(artifact.boundary.events)) {
    if (window.start > window.end || window.end > frameCount) {
      diagnostics.push(error(
        'ARTIFACT_BOUNDARY_EVENT_INVALID',
        `$.boundary.events.${name}`,
        `Boundary event "${name}" is not a valid frame window.`,
      ));
    }
  }

  for (const [name, window] of Object.entries(artifact.temporal.windows)) {
    if (window.start >= window.end || window.end > frameCount) {
      diagnostics.push(error(
        'ARTIFACT_TEMPORAL_WINDOW_INVALID',
        `$.temporal.windows.${name}`,
        `Temporal window "${name}" must be a non-empty frame range inside the domain.`,
      ));
    }
  }
  for (const [name, instant] of Object.entries(artifact.temporal.instants)) {
    if (instant > frameCount) {
      diagnostics.push(error(
        'ARTIFACT_TEMPORAL_INSTANT_INVALID',
        `$.temporal.instants.${name}`,
        `Temporal instant "${name}" is outside the frame domain.`,
      ));
    }
  }

  if (artifact.motion.frameCount !== frameCount) {
    diagnostics.push(error(
      'ARTIFACT_MOTION_INVALID',
      '$.motion.frameCount',
      'Motion plan frame count does not match the temporal plan.',
    ));
  }
  const targets = new Set<string>();
  const elementIds = new Set(artifact.scene.elements.map((element) => element.id));
  const instanceIds = new Set(artifact.scene.instances.map((instance) => instance.id));
  const relationIds = new Set(artifact.scene.relations.map((relation) => relation.id));
  for (const [index, track] of artifact.motion.tracks.entries()) {
    if (targets.has(track.target)) {
      diagnostics.push(error('ARTIFACT_MOTION_INVALID', `$.motion.tracks[${index}].target`, `Duplicate motion track for "${track.target}".`));
    }
    targets.add(track.target);

    // A track must name a real scene object and a property that object can
    // actually animate. Otherwise a backend would silently ignore the track.
    const parsed = parseMotionTarget(track.target);
    if (parsed === undefined) {
      diagnostics.push(error(
        'ARTIFACT_MOTION_TARGET_INVALID',
        `$.motion.tracks[${index}].target`,
        `Track target "${track.target}" must end with a published motion property.`,
      ));
    } else if (parsed.property === 'opacity') {
      if (!elementIds.has(parsed.base) && !instanceIds.has(parsed.base)) {
        diagnostics.push(error(
          'ARTIFACT_MOTION_TARGET_MISSING',
          `$.motion.tracks[${index}].target`,
          `Opacity track target "${parsed.base}" is not a scene element or instance.`,
        ));
      }
    } else if (parsed.property === 'progress') {
      if (!relationIds.has(parsed.base)) {
        diagnostics.push(error(
          'ARTIFACT_MOTION_TARGET_MISSING',
          `$.motion.tracks[${index}].target`,
          `Progress track target "${parsed.base}" is not a scene relation.`,
        ));
      }
    } else if (relationIds.has(parsed.base)) {
      diagnostics.push(error(
        'ARTIFACT_MOTION_TARGET_INVALID',
        `$.motion.tracks[${index}].target`,
        `Transform track target "${parsed.base}" is a relation; relation motion is progress only.`,
      ));
    } else if (!elementIds.has(parsed.base) && !instanceIds.has(parsed.base)) {
      diagnostics.push(error(
        'ARTIFACT_MOTION_TARGET_MISSING',
        `$.motion.tracks[${index}].target`,
        `Transform track target "${parsed.base}" is not a scene element or instance.`,
      ));
    }

    let previous = -1;
    for (const key of track.keys) {
      if (key.frame <= previous || key.frame > frameCount) {
        diagnostics.push(error(
          'ARTIFACT_MOTION_INVALID',
          `$.motion.tracks[${index}].keys`,
          `Track "${track.target}" keys must be strictly increasing and inside [0, ${frameCount}].`,
        ));
        break;
      }
      if (!Number.isFinite(key.value)) {
        diagnostics.push(error(
          'ARTIFACT_MOTION_INVALID',
          `$.motion.tracks[${index}].keys`,
          `Track "${track.target}" contains a non-finite value.`,
        ));
      }
      if (parsed !== undefined && (parsed.property === 'opacity' || parsed.property === 'progress')
        && (key.value < 0 || key.value > 1)) {
        diagnostics.push(error(
          'ARTIFACT_MOTION_INVALID',
          `$.motion.tracks[${index}].keys`,
          `Track "${track.target}" values must stay within [0, 1].`,
        ));
      }
      if (parsed !== undefined && (parsed.property === 'scaleX' || parsed.property === 'scaleY')
        && key.value <= 0) {
        diagnostics.push(error(
          'ARTIFACT_MOTION_INVALID',
          `$.motion.tracks[${index}].keys`,
          `Track "${track.target}" must keep a positive scale; received ${key.value}.`,
        ));
      }
      previous = key.frame;
    }
  }

  for (const [index, instance] of artifact.scene.instances.entries()) {
    const expected = boundaryHash(instance.boundary);
    if (instance.boundaryHash !== expected) {
      diagnostics.push(error(
        'ARTIFACT_BOUNDARY_HASH_MISMATCH',
        `$.scene.instances[${index}].boundaryHash`,
        `Instance "${instance.id}" boundary hash does not match its boundary.`,
        `Expected ${expected}, received ${instance.boundaryHash}.`,
      ));
    }
  }

  // A label is drawn geometry, so it must obey the same visibility contract as
  // every other frame: inside the viewport and anchored on its own connector.
  const viewport = artifact.scene.viewport;
  const partIds = new Set<string>();
  for (const [index, relation] of artifact.scene.relations.entries()) {
    for (const [partIndex, part] of (relation.parts ?? []).entries()) {
      const partPath = `$.scene.relations[${index}].parts[${partIndex}]`;
      if (partIds.has(part.id)) {
        diagnostics.push(error(
          'ARTIFACT_RELATION_PART_DUPLICATE',
          `${partPath}.id`,
          `Relation part id "${part.id}" is duplicated in the scene.`,
        ));
      }
      partIds.add(part.id);
      if (part.type === 'region' || part.type === 'text') {
        const frame = part.frame;
        if (frame.x < 0
          || frame.y < 0
          || frame.x + frame.width > viewport.width
          || frame.y + frame.height > viewport.height) {
          diagnostics.push(error(
            'ARTIFACT_RELATION_PART_INVALID',
            `${partPath}.frame`,
            `Relation part "${part.id}" frame is outside the viewport.`,
          ));
        }
      }
      if (part.type === 'text' && part.text.trim().length === 0) {
        diagnostics.push(error(
          'ARTIFACT_RELATION_PART_INVALID',
          `${partPath}.text`,
          `Relation text part "${part.id}" cannot be empty.`,
        ));
      }
    }
    const label = relation.label;
    if (label === undefined) continue;
    const path = `$.scene.relations[${index}].label`;
    if (label.frame.x < 0
      || label.frame.y < 0
      || label.frame.x + label.frame.width > viewport.width
      || label.frame.y + label.frame.height > viewport.height) {
      diagnostics.push(error(
        'ARTIFACT_LABEL_INVALID',
        `${path}.frame`,
        `Relation label "${relation.id}" frame is outside the viewport.`,
      ));
    }
    if (label.anchorLength > relation.length + LABEL_EPSILON) {
      diagnostics.push(error(
        'ARTIFACT_LABEL_INVALID',
        `${path}.anchorLength`,
        `Relation label "${relation.id}" anchors past the end of its connector.`,
        `Anchor ${label.anchorLength}, connector length ${relation.length}.`,
      ));
    }
  }

  // Published assets are the only legal keys for image/video content. Unique
  // asset ids and a closed reference set keep the artifact self-contained.
  const publishedAssetIds = new Set<string>();
  for (const [index, asset] of artifact.assets.entries()) {
    if (publishedAssetIds.has(asset.assetId)) {
      diagnostics.push(error(
        'ARTIFACT_ASSET_INVALID',
        `$.assets[${index}].assetId`,
        `Asset "${asset.assetId}" is published more than once.`,
      ));
    }
    publishedAssetIds.add(asset.assetId);
  }
  for (const [index, element] of artifact.scene.elements.entries()) {
    const content = element.content;
    if (content?.type !== 'image' && content?.type !== 'video') continue;
    if (!publishedAssetIds.has(content.assetId)) {
      diagnostics.push(error(
        'ARTIFACT_ASSET_INVALID',
        `$.scene.elements[${index}].content.assetId`,
        `Element "${element.id}" references asset "${content.assetId}" that is not published in artifact.assets.`,
      ));
    }
  }

  return diagnostics;
}

function prefixPath(path: string, prefix: string): string {
  if (path === '$') return prefix;
  return path.startsWith('$') ? `${prefix}${path.slice(1)}` : `${prefix}.${path}`;
}

/**
 * Recursive bundle validation: every node is a valid leaf artifact, every
 * bundle carries exactly one child bundle per scene instance (in order), and
 * nesting depth is bounded so a hostile input cannot exhaust the stack.
 */
export function validateBundle(value: unknown): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];

  const visit = (node: unknown, path: string, depth: number): void => {
    if (depth > MAX_BUNDLE_DEPTH) {
      diagnostics.push(error('ARTIFACT_BUNDLE_TOO_DEEP', path, `Artifact bundle nesting exceeds the maximum depth of ${MAX_BUNDLE_DEPTH}.`));
      return;
    }
    if (node === null || typeof node !== 'object' || Array.isArray(node)) {
      diagnostics.push(error('ARTIFACT_INVALID', path, 'Artifact bundle must be a plain object with artifact and children.'));
      return;
    }

    const bundle = node as Record<string, unknown>;
    diagnostics.push(...validateArtifact(bundle.artifact).map((item) => ({
      ...item,
      path: prefixPath(item.path, `${path}.artifact`),
    })));

    const children = bundle.children;
    if (!Array.isArray(children)) {
      diagnostics.push(error('ARTIFACT_INVALID', `${path}.children`, 'children must be an array.'));
      return;
    }

    const artifact = bundle.artifact as { scene?: { instances?: unknown } } | undefined;
    const instances = artifact?.scene !== undefined && Array.isArray(artifact.scene.instances)
      ? artifact.scene.instances as unknown[]
      : undefined;
    if (instances !== undefined && children.length !== instances.length) {
      diagnostics.push(error(
        'ARTIFACT_BUNDLE_INSTANCE_COUNT',
        `${path}.children`,
        `Bundle carries ${children.length} child bundle(s) but artifact.scene.instances declares ${instances.length}.`,
      ));
    }

    children.forEach((child, index) => {
      const childPath = `${path}.children[${index}]`;
      const instance = instances?.[index];
      const childArtifact = child !== null && typeof child === 'object' ? (child as Record<string, unknown>).artifact : undefined;
      const childNodeId = childArtifact !== null && typeof childArtifact === 'object'
        ? (childArtifact as Record<string, unknown>).nodeId
        : undefined;
      const instanceId = instance !== null && typeof instance === 'object'
        ? (instance as Record<string, unknown>).id
        : undefined;
      if (typeof childNodeId === 'string' && typeof instanceId === 'string' && childNodeId !== instanceId) {
        diagnostics.push(error(
          'ARTIFACT_BUNDLE_INSTANCE_MISMATCH',
          childPath,
          `Child artifact nodeId "${childNodeId}" does not match scene instance id "${instanceId}".`,
        ));
      }
      visit(child, childPath, depth + 1);
    });
  };

  visit(value, '$', 1);
  return diagnostics;
}

export function serializeBundle(bundle: ArtifactBundle): string {
  return JSON.stringify(canonicalizeJson(bundle), null, 2);
}

function parseJson(text: string, what: string): unknown {
  try {
    return JSON.parse(text);
  } catch (cause) {
    throw new ArtifactError(
      'ARTIFACT_INVALID_JSON',
      `${what} text is not valid JSON: ${cause instanceof Error ? cause.message : String(cause)}`,
    );
  }
}

function throwFirst(diagnostics: Diagnostic[]): void {
  const first = diagnostics.find((item) => item.severity === 'error');
  if (first !== undefined) throw new ArtifactError(first.code, first.message);
}

export function parseBundle(text: string): ArtifactBundle {
  const parsed = parseJson(text, 'Artifact bundle');
  throwFirst(validateBundle(parsed));
  return canonicalizeJson(parsed) as unknown as ArtifactBundle;
}

export function parseArtifact(text: string): NodeArtifact {
  const parsed = parseJson(text, 'Artifact');
  throwFirst(validateArtifact(parsed));
  return canonicalizeJson(parsed) as unknown as NodeArtifact;
}
