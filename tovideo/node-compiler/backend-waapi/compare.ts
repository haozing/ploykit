/**
 * CLI: compare the WAAPI backend against the SVG/resvg reference backend.
 *
 *   tsx compare.ts --waapi out/artifact --track-a ../renderer/out/artifact \
 *                  [--artifact ../examples/out/artifact.json] [--out report.json]
 *
 * Two independent verdicts:
 *
 *   1. SEMANTIC (hard): the DOM geometry, computed opacity, reconstructed
 *      relation progress and recursive instance mapping must match the
 *      artifact protocol / linear interpolation expectations. Any failure
 *      exits non-zero.
 *   2. PIXEL (informational): per-frame MAE / max channel delta / share of
 *      pixels above 32. Both sides are alpha-composited over white because the
 *      reference PNGs are transparent while the WAAPI page paints white.
 *      Font fallback and rasterizer antialiasing legitimately differ, so pixel
 *      numbers never fail the command — they are reported with region
 *      attribution instead.
 */

import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';

import { PNG } from 'pngjs';

import {
  artifactHash,
  bundleHash,
  parseArtifact,
  parseBundle,
  type ArtifactBundle,
  type NodeArtifact,
} from '../dist/artifacts.js';
import type { MotionTrack } from '../dist/index.js';
import {
  MOTION_TRANSFORM_PROPERTIES,
  parseMotionTarget,
  sampleMotionPlan,
} from '../dist/index.js';
import type { Inspection, InspectedNode, RectLike } from './types.js';
import type { StabilityReport, WaapiManifest } from './render.js';
import { transformKeyframes } from './motion.js';

const PIXEL_DIFF_THRESHOLD = 32;
const GEOMETRY_TOLERANCE_PX = 1;
const TRANSFORM_SCALE_TOLERANCE = 0.01;
const TRANSFORM_ROTATION_TOLERANCE_DEG = 0.5;
const OPACITY_TOLERANCE = 1e-6;
const PROGRESS_TOLERANCE = 1e-3;

interface SemanticFile {
  frames: Array<{ frame: number; file: string; inspection: Inspection }>;
}

type CheckCategory =
  | 'geometry'
  | 'opacity'
  | 'progress'
  | 'label'
  | 'instance-geometry'
  | 'instance-opacity'
  | 'instance-mapping'
  | 'structure'
  | 'waapi';

interface SemanticCheck {
  frame: number;
  node: string;
  kind: 'element' | 'relation' | 'instance' | 'node' | 'waapi';
  id: string;
  field: string;
  category: CheckCategory;
  expected: unknown;
  actual: unknown;
  error: number | null;
  tolerance: number | null;
  pass: boolean;
}

interface PixelFrameResult {
  frame: number;
  waapiFile: string;
  trackAFile: string;
  width: number;
  height: number;
  mae: number;
  maxDiff: number;
  changedPixels: number;
  changedRatio: number;
  diffOver32: number;
  diffOver32Ratio: number;
  diffBBox: RectLike | null;
  textRegion: { pixels: number; diffOver32: number; ratio: number } | null;
  outsideText: { pixels: number; diffOver32: number; ratio: number };
}

interface Report {
  waapiDir: string;
  trackADir: string;
  artifactPath: string;
  inputKind: 'artifact' | 'bundle';
  artifactHash: string;
  bundleHash: string | null;
  trackAManifest: {
    artifactHash: string | null;
    bundleHash: string | null;
    frameCount: number | null;
    fps: number | null;
  };
  browser: WaapiManifest['browser'];
  fps: number;
  frameCount: number;
  sampledFrames: number[];
  pixel: {
    informationalOnly: true;
    compositedOver: '#ffffff';
    threshold: number;
    frames: PixelFrameResult[];
    summary: {
      frames: number;
      meanMae: number;
      maxDiff: number;
      changedRatio: number;
      diffOver32Ratio: number;
      textDiffOver32Ratio: number | null;
      outsideDiffOver32Ratio: number;
    };
  };
  semantic: {
    passed: boolean;
    total: number;
    passedCount: number;
    failedCount: number;
    byCategory: Record<string, { total: number; passed: number; failed: number; maxError: number | null }>;
    failures: SemanticCheck[];
    checks: SemanticCheck[];
  };
  stability: StabilityReport | null;
  result: {
    semanticPassed: boolean;
    pixelFailuresAreHard: false;
  };
}

interface ExpectedNode {
  path: string;
  artifact: NodeArtifact;
  localFrame: number;
}

interface TextRect extends RectLike {}

function isBundleJson(value: unknown): boolean {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return false;
  const record = value as Record<string, unknown>;
  return record.artifact !== undefined && record.children !== undefined;
}

async function loadInput(artifactPath: string): Promise<{
  kind: 'artifact' | 'bundle';
  bundle: ArtifactBundle;
  artifactHash: string;
  bundleHash: string | null;
}> {
  const text = await readFile(artifactPath, 'utf8');
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (cause) {
    throw new Error(
      `${artifactPath} is not valid JSON: ${cause instanceof Error ? cause.message : String(cause)}`,
    );
  }
  if (isBundleJson(parsed)) {
    const bundle = parseBundle(text);
    return {
      kind: 'bundle',
      bundle,
      artifactHash: artifactHash(bundle.artifact),
      bundleHash: bundleHash(bundle),
    };
  }
  const artifact = parseArtifact(text);
  return {
    kind: 'artifact',
    bundle: { artifact, children: [] },
    artifactHash: artifactHash(artifact),
    bundleHash: null,
  };
}

/**
 * Exact protocol hold semantics, identical to the reference backend:
 * before/after the key range the terminal value holds, between keys the value
 * interpolates linearly.
 */
function sampleTrack(track: MotionTrack, frame: number): number {
  const keys = track.keys;
  if (keys.length === 0) return 0;
  const first = keys[0];
  const last = keys[keys.length - 1];
  if (first === undefined) return 0;
  if (last === undefined) return first.value;
  if (frame <= first.frame) return first.value;
  if (frame >= last.frame) return last.value;
  for (let index = 1; index < keys.length; index += 1) {
    const right = keys[index];
    const left = keys[index - 1];
    if (left === undefined || right === undefined) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      const progress = span === 0 ? 1 : (frame - left.frame) / span;
      return left.value + (right.value - left.value) * progress;
    }
  }
  return last.value;
}

function trackValue(artifact: NodeArtifact, ref: string, property: 'opacity' | 'progress', frame: number): number {
  const target = `${ref}.${property}`;
  const track = artifact.motion.tracks.find((candidate) => candidate.target === target);
  return track === undefined ? 1 : sampleTrack(track, frame);
}

function collectExpectedNodes(
  bundle: ArtifactBundle,
  path: string,
  localFrame: number,
  out: ExpectedNode[],
): void {
  out.push({ path, artifact: bundle.artifact, localFrame });
  for (const [index, instance] of bundle.artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) {
      throw new Error(`Bundle ${bundle.artifact.nodeId}: instance ${instance.id} has no child bundle`);
    }
    const rawLocal = localFrame - instance.frameOffset;
    if (rawLocal < 0) continue;
    const clamped = Math.min(rawLocal, Math.max(0, child.artifact.temporal.frameCount - 1));
    collectExpectedNodes(child, `${path}/${instance.id}`, clamped, out);
  }
}

function collectTrackCount(bundle: ArtifactBundle): { total: number; animated: number } {
  let total = 0;
  let animated = 0;
  const visit = (node: ArtifactBundle): void => {
    const transformTargets = new Set<string>();
    for (const track of node.artifact.motion.tracks) {
      total += 1;
      if (track.keys.length === 0) continue;
      const parsed = parseMotionTarget(track.target);
      if (parsed !== undefined
        && (MOTION_TRANSFORM_PROPERTIES as readonly string[]).includes(parsed.property)) {
        // Five transform tracks on one target become one WAAPI animation.
        transformTargets.add(parsed.base);
        continue;
      }
      animated += 1;
    }
    for (const target of transformTargets) {
      const keyframes = transformKeyframes(
        node.artifact.motion,
        target,
        node.artifact.temporal.frameCount,
        { x: 0, y: 0 },
      );
      if (keyframes !== null) animated += 1;
    }
    for (const child of node.children) visit(child);
  };
  visit(bundle);
  return { total, animated };
}

function elementHasTransform(artifact: NodeArtifact, id: string): boolean {
  return artifact.motion.tracks.some((track) => {
    const parsed = parseMotionTarget(track.target);
    return parsed !== undefined
      && parsed.base === id
      && (MOTION_TRANSFORM_PROPERTIES as readonly string[]).includes(parsed.property);
  });
}

function collectTextRects(
  bundle: ArtifactBundle,
  localFrame: number,
  originX: number,
  originY: number,
  out: TextRect[],
): void {
  for (const element of bundle.artifact.scene.elements) {
    if (element.kind !== 'text') continue;
    out.push({
      x: originX + element.frame.x,
      y: originY + element.frame.y,
      width: element.frame.width,
      height: element.frame.height,
    });
  }
  for (const [index, instance] of bundle.artifact.scene.instances.entries()) {
    const child = bundle.children[index];
    if (child === undefined) continue;
    const rawLocal = localFrame - instance.frameOffset;
    if (rawLocal < 0) continue;
    const clamped = Math.min(rawLocal, Math.max(0, child.artifact.temporal.frameCount - 1));
    collectTextRects(
      child,
      clamped,
      originX + instance.frame.x,
      originY + instance.frame.y,
      out,
    );
  }
}

function inAnyRect(rects: readonly TextRect[], x: number, y: number): boolean {
  const cx = x + 0.5;
  const cy = y + 0.5;
  for (const rect of rects) {
    if (cx >= rect.x && cx < rect.x + rect.width && cy >= rect.y && cy < rect.y + rect.height) {
      return true;
    }
  }
  return false;
}

/** Alpha-composites one RGB channel of the pixel at `pixelIndex` over white. */
function compositeChannel(data: Uint8Array, pixelIndex: number, channelOffset: 0 | 1 | 2): number {
  const alpha = data[pixelIndex + 3]! / 255;
  return data[pixelIndex + channelOffset]! * alpha + 255 * (1 - alpha);
}

function comparePixels(
  frame: number,
  waapiFile: string,
  trackAFile: string,
  waapiBuffer: Buffer,
  trackABuffer: Buffer,
  textRects: readonly TextRect[],
): PixelFrameResult {
  const waapi = PNG.sync.read(waapiBuffer);
  const trackA = PNG.sync.read(trackABuffer);
  if (waapi.width !== trackA.width || waapi.height !== trackA.height) {
    throw new Error(
      `frame ${frame}: WAAPI ${waapi.width}x${waapi.height} vs Track A ${trackA.width}x${trackA.height}`,
    );
  }
  const width = waapi.width;
  const height = waapi.height;
  const totalPixels = width * height;

  let sumAbs = 0;
  let maxDiff = 0;
  let changedPixels = 0;
  let diffOver32 = 0;
  let textPixels = 0;
  let textDiffOver32 = 0;
  let bbox: { minX: number; minY: number; maxX: number; maxY: number } | null = null;

  for (let y = 0; y < height; y += 1) {
    for (let x = 0; x < width; x += 1) {
      const index = (y * width + x) * 4;
      const dr = Math.abs(compositeChannel(waapi.data, index, 0) - compositeChannel(trackA.data, index, 0));
      const dg = Math.abs(compositeChannel(waapi.data, index, 1) - compositeChannel(trackA.data, index, 1));
      const db = Math.abs(compositeChannel(waapi.data, index, 2) - compositeChannel(trackA.data, index, 2));
      sumAbs += dr + dg + db;
      const diff = Math.max(dr, dg, db);
      if (diff > maxDiff) maxDiff = diff;
      if (diff > 0) changedPixels += 1;
      if (diff > PIXEL_DIFF_THRESHOLD) {
        diffOver32 += 1;
        if (bbox === null) {
          bbox = { minX: x, minY: y, maxX: x, maxY: y };
        } else {
          if (x < bbox.minX) bbox.minX = x;
          if (y < bbox.minY) bbox.minY = y;
          if (x > bbox.maxX) bbox.maxX = x;
          if (y > bbox.maxY) bbox.maxY = y;
        }
        if (textRects.length > 0 && inAnyRect(textRects, x, y)) textDiffOver32 += 1;
      }
      if (textRects.length > 0 && inAnyRect(textRects, x, y)) textPixels += 1;
    }
  }

  const outsideTextPixels = totalPixels - textPixels;
  return {
    frame,
    waapiFile,
    trackAFile,
    width,
    height,
    mae: sumAbs / (totalPixels * 3),
    maxDiff: Math.round(maxDiff * 1000) / 1000,
    changedPixels,
    changedRatio: changedPixels / totalPixels,
    diffOver32,
    diffOver32Ratio: diffOver32 / totalPixels,
    diffBBox:
      bbox === null
        ? null
        : {
            x: bbox.minX,
            y: bbox.minY,
            width: bbox.maxX - bbox.minX + 1,
            height: bbox.maxY - bbox.minY + 1,
          },
    textRegion:
      textRects.length === 0
        ? null
        : {
            pixels: textPixels,
            diffOver32: textDiffOver32,
            ratio: textPixels === 0 ? 0 : textDiffOver32 / textPixels,
          },
    outsideText: {
      pixels: outsideTextPixels,
      diffOver32: diffOver32 - textDiffOver32,
      ratio: outsideTextPixels === 0 ? 0 : (diffOver32 - textDiffOver32) / outsideTextPixels,
    },
  };
}

function pushNumberCheck(
  checks: SemanticCheck[],
  frame: number,
  node: string,
  kind: SemanticCheck['kind'],
  id: string,
  field: string,
  category: CheckCategory,
  expected: number,
  actual: number,
  tolerance: number,
): void {
  const error = Math.abs(expected - actual);
  checks.push({
    frame,
    node,
    kind,
    id,
    field,
    category,
    expected,
    actual,
    error: Number.isFinite(error) ? error : null,
    tolerance,
    pass: Number.isFinite(error) && error <= tolerance + 1e-12,
  });
}

function pushEqualityCheck(
  checks: SemanticCheck[],
  frame: number,
  node: string,
  kind: SemanticCheck['kind'],
  id: string,
  field: string,
  category: CheckCategory,
  expected: unknown,
  actual: unknown,
  pass: boolean,
): void {
  checks.push({
    frame,
    node,
    kind,
    id,
    field,
    category,
    expected,
    actual,
    error: null,
    tolerance: null,
    pass,
  });
}

function verifySemantics(
  bundle: ArtifactBundle,
  semantic: SemanticFile,
  frames: number[],
): SemanticCheck[] {
  const checks: SemanticCheck[] = [];
  const semanticByFrame = new Map(semantic.frames.map((entry) => [entry.frame, entry.inspection]));

  for (const frame of frames) {
    const inspection = semanticByFrame.get(frame);
    if (inspection === undefined) {
      pushEqualityCheck(
        checks,
        frame,
        bundle.artifact.nodeId,
        'node',
        'semantic',
        'framePresent',
        'structure',
        true,
        false,
        false,
      );
      continue;
    }

    const expectedNodes: ExpectedNode[] = [];
    collectExpectedNodes(bundle, bundle.artifact.nodeId, frame, expectedNodes);
    const actualByPath = new Map<string, InspectedNode>(
      inspection.nodes.map((node) => [node.path, node]),
    );

    pushNumberCheck(
      checks,
      frame,
      bundle.artifact.nodeId,
      'waapi',
      'animations',
      'count',
      'waapi',
      collectTrackCount(bundle).animated,
      inspection.animations.count,
      0,
    );
    pushNumberCheck(
      checks,
      frame,
      bundle.artifact.nodeId,
      'waapi',
      'animations',
      'paused',
      'waapi',
      inspection.animations.count,
      inspection.animations.paused,
      0,
    );

    const expectedPaths = new Set(expectedNodes.map((node) => node.path));
    for (const path of expectedPaths) {
      pushEqualityCheck(
        checks,
        frame,
        path,
        'node',
        path,
        'present',
        'structure',
        true,
        actualByPath.has(path),
        actualByPath.has(path),
      );
    }
    for (const actual of inspection.nodes) {
      if (!expectedPaths.has(actual.path)) {
        pushEqualityCheck(
          checks,
          frame,
          actual.path,
          'node',
          actual.path,
          'unexpectedNode',
          'structure',
          false,
          true,
          false,
        );
      }
    }

    for (const expected of expectedNodes) {
      const actual = actualByPath.get(expected.path);
      if (actual === undefined) continue;
      const artifact = expected.artifact;
      const localFrame = expected.localFrame;

      pushEqualityCheck(
        checks,
        frame,
        expected.path,
        'node',
        expected.path,
        'hidden',
        'structure',
        false,
        actual.hidden,
        actual.hidden === false,
      );
      pushNumberCheck(
        checks,
        frame,
        expected.path,
        'node',
        expected.path,
        'localFrame',
        'structure',
        localFrame,
        actual.localFrame,
        0,
      );

      const expectedElementIds = artifact.scene.elements.map((element) => element.id).sort();
      const actualElementIds = actual.elements.map((element) => element.id).sort();
      pushEqualityCheck(
        checks,
        frame,
        expected.path,
        'node',
        expected.path,
        'elementIds',
        'structure',
        expectedElementIds,
        actualElementIds,
        JSON.stringify(expectedElementIds) === JSON.stringify(actualElementIds),
      );

      const actualElements = new Map(actual.elements.map((element) => [element.id, element]));
      for (const element of artifact.scene.elements) {
        const measured = actualElements.get(element.id);
        if (measured === undefined) {
          pushEqualityCheck(
            checks, frame, expected.path, 'element', element.id, 'present', 'structure',
            true, false, false,
          );
          continue;
        }
        pushEqualityCheck(
          checks,
          frame,
          expected.path,
          'element',
          element.id,
          'kind',
          'structure',
          element.kind,
          measured.kind,
          element.kind === measured.kind,
        );
        // A transformed wrapper's measured border box is the transformed
        // AABB, not the artifact's static frame. The protocol-level checks are
        // the decomposed transform values; the static rect is only compared
        // when no transform track targets this element.
        if (!elementHasTransform(artifact, element.id)) {
          const tolerance = GEOMETRY_TOLERANCE_PX;
          const frameFields: Array<[keyof RectLike, number]> = [
            ['x', element.frame.x],
            ['y', element.frame.y],
            ['width', element.frame.width],
            ['height', element.frame.height],
          ];
          for (const [field, expectedValue] of frameFields) {
            pushNumberCheck(
              checks,
              frame,
              expected.path,
              'element',
              element.id,
              `rect.${field}`,
              'geometry',
              expectedValue,
              measured.rect[field],
              tolerance,
            );
          }
        } else {
          const expectedTransform = sampleMotionPlan(artifact.motion, element.id, localFrame);
          const transformFields: Array<[keyof typeof measured.transform, number, number]> = [
            ['translateX', expectedTransform.translateX, GEOMETRY_TOLERANCE_PX],
            ['translateY', expectedTransform.translateY, GEOMETRY_TOLERANCE_PX],
            ['scaleX', expectedTransform.scaleX, TRANSFORM_SCALE_TOLERANCE],
            ['scaleY', expectedTransform.scaleY, TRANSFORM_SCALE_TOLERANCE],
            ['rotation', expectedTransform.rotation, TRANSFORM_ROTATION_TOLERANCE_DEG],
          ];
          for (const [field, expectedValue, tolerance] of transformFields) {
            pushNumberCheck(
              checks,
              frame,
              expected.path,
              'element',
              element.id,
              `transform.${field}`,
              'geometry',
              expectedValue,
              measured.transform[field],
              tolerance,
            );
          }
        }
        pushNumberCheck(
          checks,
          frame,
          expected.path,
          'element',
          element.id,
          'opacity',
          'opacity',
          trackValue(artifact, element.id, 'opacity', localFrame),
          measured.opacity,
          OPACITY_TOLERANCE,
        );
      }

      const expectedRelationIds = artifact.scene.relations.map((relation) => relation.id).sort();
      const actualRelationIds = actual.relations.map((relation) => relation.id).sort();
      pushEqualityCheck(
        checks,
        frame,
        expected.path,
        'node',
        expected.path,
        'relationIds',
        'structure',
        expectedRelationIds,
        actualRelationIds,
        JSON.stringify(expectedRelationIds) === JSON.stringify(actualRelationIds),
      );
      const actualRelations = new Map(actual.relations.map((relation) => [relation.id, relation]));
      for (const relation of artifact.scene.relations) {
        const measured = actualRelations.get(relation.id);
        if (measured === undefined) {
          pushEqualityCheck(
            checks, frame, expected.path, 'relation', relation.id, 'present', 'structure',
            true, false, false,
          );
          continue;
        }
        pushNumberCheck(
          checks,
          frame,
          expected.path,
          'relation',
          relation.id,
          'progress',
          'progress',
          trackValue(artifact, relation.id, 'progress', localFrame),
          measured.progress,
          PROGRESS_TOLERANCE,
        );
        for (const field of ['strokePattern', 'markerEnd', 'crossing'] as const) {
          pushEqualityCheck(
            checks,
            frame,
            expected.path,
            'relation',
            relation.id,
            field,
            'structure',
            relation[field],
            measured[field],
            relation[field] === measured[field],
          );
        }

        // A label is drawn geometry: its presence, frame and reveal state all
        // follow from the artifact protocol. The reveal rule is
        // `progress * relation.length >= anchorLength`.
        const expectedLabel = relation.label;
        const actualLabel = measured.label;
        const labelPresent = expectedLabel !== undefined;
        pushEqualityCheck(
          checks,
          frame,
          expected.path,
          'relation',
          relation.id,
          'label.present',
          'label',
          labelPresent,
          actualLabel !== undefined,
          labelPresent === (actualLabel !== undefined),
        );
        if (expectedLabel !== undefined && actualLabel !== undefined) {
          const progress = trackValue(artifact, relation.id, 'progress', localFrame);
          const expectedVisible = progress * relation.length >= expectedLabel.anchorLength - 1e-9;
          pushEqualityCheck(
            checks,
            frame,
            expected.path,
            'relation',
            relation.id,
            'label.visible',
            'label',
            expectedVisible,
            actualLabel.visible,
            expectedVisible === actualLabel.visible,
          );
          const labelFrameFields: Array<[keyof RectLike, number]> = [
            ['x', expectedLabel.frame.x],
            ['y', expectedLabel.frame.y],
            ['width', expectedLabel.frame.width],
            ['height', expectedLabel.frame.height],
          ];
          for (const [field, expectedValue] of labelFrameFields) {
            pushNumberCheck(
              checks,
              frame,
              expected.path,
              'relation',
              relation.id,
              `label.frame.${field}`,
              'label',
              expectedValue,
              actualLabel.frame[field],
              GEOMETRY_TOLERANCE_PX,
            );
          }
        }
      }

      const expectedInstanceIds = artifact.scene.instances.map((instance) => instance.id).sort();
      const actualInstanceIds = actual.instances.map((instance) => instance.id).sort();
      pushEqualityCheck(
        checks,
        frame,
        expected.path,
        'node',
        expected.path,
        'instanceIds',
        'structure',
        expectedInstanceIds,
        actualInstanceIds,
        JSON.stringify(expectedInstanceIds) === JSON.stringify(actualInstanceIds),
      );
      const actualInstances = new Map(actual.instances.map((instance) => [instance.id, instance]));
      for (const instance of artifact.scene.instances) {
        const measured = actualInstances.get(instance.id);
        if (measured === undefined) {
          pushEqualityCheck(
            checks, frame, expected.path, 'instance', instance.id, 'present', 'structure',
            true, false, false,
          );
          continue;
        }
        if (!elementHasTransform(artifact, instance.id)) {
          const instanceFrameFields: Array<[keyof RectLike, number]> = [
            ['x', instance.frame.x],
            ['y', instance.frame.y],
            ['width', instance.frame.width],
            ['height', instance.frame.height],
          ];
          for (const [field, expectedValue] of instanceFrameFields) {
            pushNumberCheck(
              checks,
              frame,
              expected.path,
              'instance',
              instance.id,
              `rect.${field}`,
              'instance-geometry',
              expectedValue,
              measured.rect[field],
              GEOMETRY_TOLERANCE_PX,
            );
          }
        } else {
          const expectedTransform = sampleMotionPlan(artifact.motion, instance.id, localFrame);
          const transformFields: Array<[keyof typeof measured.transform, number, number]> = [
            ['translateX', expectedTransform.translateX, GEOMETRY_TOLERANCE_PX],
            ['translateY', expectedTransform.translateY, GEOMETRY_TOLERANCE_PX],
            ['scaleX', expectedTransform.scaleX, TRANSFORM_SCALE_TOLERANCE],
            ['scaleY', expectedTransform.scaleY, TRANSFORM_SCALE_TOLERANCE],
            ['rotation', expectedTransform.rotation, TRANSFORM_ROTATION_TOLERANCE_DEG],
          ];
          for (const [field, expectedValue, tolerance] of transformFields) {
            pushNumberCheck(
              checks,
              frame,
              expected.path,
              'instance',
              instance.id,
              `transform.${field}`,
              'instance-geometry',
              expectedValue,
              measured.transform[field],
              tolerance,
            );
          }
        }
        pushNumberCheck(
          checks,
          frame,
          expected.path,
          'instance',
          instance.id,
          'opacity',
          'instance-opacity',
          trackValue(artifact, instance.id, 'opacity', localFrame),
          measured.opacity,
          OPACITY_TOLERANCE,
        );
        const expectedLocalFrame = localFrame - instance.frameOffset;
        pushNumberCheck(
          checks,
          frame,
          expected.path,
          'instance',
          instance.id,
          'localFrame',
          'instance-mapping',
          expectedLocalFrame,
          measured.localFrame,
          0,
        );
        const expectedRendered = expectedLocalFrame >= 0;
        pushEqualityCheck(
          checks,
          frame,
          expected.path,
          'instance',
          instance.id,
          'rendered',
          'instance-mapping',
          expectedRendered,
          measured.rendered,
          expectedRendered === measured.rendered,
        );
      }
    }
  }

  return checks;
}

function categorizeCounts(checks: readonly SemanticCheck[]): Report['semantic']['byCategory'] {
  const result: Report['semantic']['byCategory'] = {};
  for (const check of checks) {
    const bucket = result[check.category] ?? { total: 0, passed: 0, failed: 0, maxError: null };
    bucket.total += 1;
    if (check.pass) bucket.passed += 1;
    else bucket.failed += 1;
    if (check.error !== null && (bucket.maxError === null || check.error > bucket.maxError)) {
      bucket.maxError = check.error;
    }
    result[check.category] = bucket;
  }
  return result;
}

function percent(value: number): string {
  return `${(value * 100).toFixed(4)}%`;
}

function number(value: number | null, digits = 4): string {
  return value === null ? 'n/a' : value.toFixed(digits);
}

function usage(): string {
  return [
    'Usage: tsx compare.ts --waapi <dir> [--track-a <dir>] [--artifact <file>] [--out <file>]',
    '',
    '  --waapi         Directory written by render.ts (manifest.json + semantic.json + frames)',
    '  --track-a       Track A PNG dir (default: ../renderer/out/artifact or composition-bundle)',
    '  --artifact      Artifact JSON (default: manifest.inputPath)',
    '  --out           report.json path (default: <waapi>/report.json)',
    '  --help, -h      Show this help',
  ].join('\n');
}

async function main(): Promise<void> {
  const { values } = parseArgs({
    options: {
      waapi: { type: 'string' },
      'track-a': { type: 'string' },
      artifact: { type: 'string' },
      out: { type: 'string' },
      help: { type: 'boolean', short: 'h', default: false },
    },
    allowPositionals: false,
  });
  if (values.help === true) {
    console.log(usage());
    return;
  }
  if (values.waapi === undefined) {
    console.error(usage());
    process.exitCode = 1;
    return;
  }

  try {
    const waapiDir = resolve(values.waapi);
    const waapiManifest = JSON.parse(
      await readFile(join(waapiDir, 'manifest.json'), 'utf8'),
    ) as WaapiManifest;
    const semantic = JSON.parse(
      await readFile(join(waapiDir, 'semantic.json'), 'utf8'),
    ) as SemanticFile;

    const defaultTrackA = waapiManifest.inputKind === 'bundle'
      ? resolve('../renderer/out/composition-bundle')
      : resolve('../renderer/out/artifact');
    const trackADir = resolve(values['track-a'] ?? defaultTrackA);
    const artifactPath = resolve(values.artifact ?? waapiManifest.inputPath);
    const outPath = resolve(values.out ?? join(waapiDir, 'report.json'));

    const input = await loadInput(artifactPath);
    if (input.artifactHash !== waapiManifest.artifactHash) {
      throw new Error(
        `Artifact hash mismatch: input ${input.artifactHash} vs WAAPI manifest ${waapiManifest.artifactHash}`,
      );
    }
    if (input.bundleHash !== waapiManifest.bundleHash) {
      throw new Error(
        `Bundle hash mismatch: input ${String(input.bundleHash)} vs WAAPI manifest ${String(waapiManifest.bundleHash)}`,
      );
    }

    const trackAManifestText = await readFile(join(trackADir, 'manifest.json'), 'utf8');
    const trackAManifest = JSON.parse(trackAManifestText) as {
      artifactHash?: string;
      bundleHash?: string | null;
      frameCount?: number;
      fps?: number;
    };
    if (trackAManifest.artifactHash !== waapiManifest.artifactHash) {
      throw new Error(
        `Track A manifest belongs to a different artifact: ${String(trackAManifest.artifactHash)} `
        + `vs ${waapiManifest.artifactHash}`,
      );
    }
    if ((trackAManifest.bundleHash ?? null) !== (waapiManifest.bundleHash ?? null)) {
      throw new Error(
        `Track A manifest belongs to a different bundle: ${String(trackAManifest.bundleHash)} `
        + `vs ${String(waapiManifest.bundleHash)}`,
      );
    }
    if (trackAManifest.frameCount !== waapiManifest.frameCount) {
      throw new Error(
        `Frame count mismatch: Track A ${String(trackAManifest.frameCount)} vs WAAPI ${waapiManifest.frameCount}`,
      );
    }
    if (typeof trackAManifest.fps === 'number' && Math.abs(trackAManifest.fps - waapiManifest.fps) > 1e-9) {
      throw new Error(
        `Frame rate mismatch: Track A ${trackAManifest.fps} vs WAAPI ${waapiManifest.fps}`,
      );
    }

    const pixelFrames: PixelFrameResult[] = [];
    for (const frame of waapiManifest.sampledFrames) {
      const name = `frame-${String(frame).padStart(4, '0')}.png`;
      const waapiBuffer = await readFile(join(waapiDir, name));
      const trackABuffer = await readFile(join(trackADir, name));
      const textRects: TextRect[] = [];
      collectTextRects(input.bundle, frame, 0, 0, textRects);
      pixelFrames.push(comparePixels(frame, join(waapiDir, name), join(trackADir, name), waapiBuffer, trackABuffer, textRects));
    }

    const checks = verifySemantics(input.bundle, semantic, waapiManifest.sampledFrames);
    const failures = checks.filter((check) => !check.pass);
    const totalPixels = pixelFrames.reduce((sum, frame) => sum + frame.width * frame.height, 0);
    const textPixels = pixelFrames.reduce((sum, frame) => sum + (frame.textRegion?.pixels ?? 0), 0);
    const textDiff = pixelFrames.reduce((sum, frame) => sum + (frame.textRegion?.diffOver32 ?? 0), 0);
    const outsidePixels = pixelFrames.reduce((sum, frame) => sum + frame.outsideText.pixels, 0);
    const outsideDiff = pixelFrames.reduce((sum, frame) => sum + frame.outsideText.diffOver32, 0);

    let stability: StabilityReport | null = null;
    if (waapiManifest.stability !== undefined) {
      stability = JSON.parse(
        await readFile(join(waapiDir, waapiManifest.stability.file), 'utf8'),
      ) as StabilityReport;
    }

    const report: Report = {
      waapiDir,
      trackADir,
      artifactPath,
      inputKind: input.kind,
      artifactHash: input.artifactHash,
      bundleHash: input.bundleHash,
      trackAManifest: {
        artifactHash: trackAManifest.artifactHash ?? null,
        bundleHash: trackAManifest.bundleHash ?? null,
        frameCount: trackAManifest.frameCount ?? null,
        fps: trackAManifest.fps ?? null,
      },
      browser: waapiManifest.browser,
      fps: waapiManifest.fps,
      frameCount: waapiManifest.frameCount,
      sampledFrames: waapiManifest.sampledFrames,
      pixel: {
        informationalOnly: true,
        compositedOver: '#ffffff',
        threshold: PIXEL_DIFF_THRESHOLD,
        frames: pixelFrames,
        summary: {
          frames: pixelFrames.length,
          meanMae:
            pixelFrames.length === 0
              ? 0
              : pixelFrames.reduce((sum, frame) => sum + frame.mae, 0) / pixelFrames.length,
          maxDiff: pixelFrames.reduce((max, frame) => Math.max(max, frame.maxDiff), 0),
          changedRatio:
            totalPixels === 0
              ? 0
              : pixelFrames.reduce((sum, frame) => sum + frame.changedPixels, 0) / totalPixels,
          diffOver32Ratio:
            totalPixels === 0
              ? 0
              : pixelFrames.reduce((sum, frame) => sum + frame.diffOver32, 0) / totalPixels,
          textDiffOver32Ratio: textPixels === 0 ? null : textDiff / textPixels,
          outsideDiffOver32Ratio: outsidePixels === 0 ? 0 : outsideDiff / outsidePixels,
        },
      },
      semantic: {
        passed: failures.length === 0 && checks.length > 0,
        total: checks.length,
        passedCount: checks.length - failures.length,
        failedCount: failures.length,
        byCategory: categorizeCounts(checks),
        failures,
        checks,
      },
      stability,
      result: {
        semanticPassed: failures.length === 0 && checks.length > 0,
        pixelFailuresAreHard: false,
      },
    };

    await mkdir(dirname(outPath), { recursive: true });
    await writeFile(outPath, `${JSON.stringify(report, null, 2)}\n`, 'utf8');

    console.log('== WAAPI (DOM/SVG + Web Animations API, msedge) vs Track A (SVG + resvg) ==');
    console.log(`artifact: ${input.kind} ${input.bundle.artifact.nodeId}  hash ${input.artifactHash.slice(0, 12)}`);
    console.log(`bundle:   ${input.bundleHash === null ? '(leaf artifact)' : input.bundleHash.slice(0, 12)}`);
    console.log(`frames:   ${waapiManifest.sampledFrames.join(', ')} of ${waapiManifest.frameCount} @ ${waapiManifest.fps} fps`);
    console.log(
      `browser:  Edge ${waapiManifest.browser.version} `
      + `(${waapiManifest.browser.launchMode}, headless=${String(waapiManifest.browser.headless)})`,
    );
    console.log(
      `WAAPI:    ${waapiManifest.waapi.animations} animations, ${waapiManifest.waapi.paused} paused, fill=both`,
    );
    console.log('');
    console.log('Pixel comparison (informational; both sides alpha-composited over #ffffff):');
    console.log('frame  MAE       max  >32 px    >32%      text>32%   outside>32%');
    for (const frame of pixelFrames) {
      console.log(
        `${String(frame.frame).padStart(5)}  ${number(frame.mae)}  ${String(frame.maxDiff).padStart(3)}  `
        + `${String(frame.diffOver32).padStart(7)}  ${percent(frame.diffOver32Ratio).padStart(9)}  `
        + `${(frame.textRegion === null ? 'n/a' : percent(frame.textRegion.ratio)).padStart(9)}  `
        + `${percent(frame.outsideText.ratio).padStart(10)}`,
      );
    }
    const summary = report.pixel.summary;
    console.log(
      `summary  MAE=${number(summary.meanMae)}  max=${summary.maxDiff}  `
      + `changed=${percent(summary.changedRatio)}  >32=${percent(summary.diffOver32Ratio)}  `
      + `text>32=${summary.textDiffOver32Ratio === null ? 'n/a' : percent(summary.textDiffOver32Ratio)}  `
      + `outside>32=${percent(summary.outsideDiffOver32Ratio)}`,
    );
    console.log('');
    console.log('Semantic assertions (hard):');
    for (const [category, bucket] of Object.entries(report.semantic.byCategory)) {
      console.log(
        `  ${category.padEnd(18)} ${String(bucket.passed).padStart(3)}/${String(bucket.total).padEnd(3)} pass`
        + (bucket.maxError === null ? '' : `  max error ${number(bucket.maxError, 7)}`),
      );
    }
    if (failures.length > 0) {
      console.log('');
      console.log(`FAILURES (${failures.length}):`);
      for (const failure of failures.slice(0, 50)) {
        console.log(
          `  frame ${failure.frame} ${failure.node} ${failure.kind}:${failure.id}.${failure.field} `
          + `expected=${JSON.stringify(failure.expected)} actual=${JSON.stringify(failure.actual)} `
          + `error=${failure.error === null ? 'n/a' : String(failure.error)} `
          + `tolerance=${failure.tolerance === null ? 'n/a' : String(failure.tolerance)}`,
        );
      }
    }
    if (stability !== null) {
      console.log('');
      console.log(
        `Stability (${stability.repeat} renders/frame): pixels=${stability.allPixelsEqual ? 'STABLE' : 'UNSTABLE'} `
        + `bytes=${stability.allBytesEqual ? 'equal' : 'differ (PNG bytes only)'} `
        + `semantic=${stability.allSemanticEqual ? 'STABLE' : 'UNSTABLE'}`,
      );
      for (const frame of stability.frames) {
        console.log(
          `  frame ${frame.frame}: diffPixels=${frame.diffPixels} maxDiff=${frame.maxDiff} `
          + `semanticEqual=${String(frame.semanticEqual)}`,
        );
      }
    }
    console.log('');
    console.log(`RESULT: ${report.semantic.passed ? 'PASS' : 'FAIL'} (${checks.length - failures.length}/${checks.length} semantic checks)`);
    console.log(`report: ${outPath}`);

    if (!report.semantic.passed) process.exitCode = 1;
  } catch (cause) {
    console.error(cause instanceof Error ? (cause.stack ?? cause.message) : String(cause));
    process.exitCode = 1;
  }
}

const invokedDirectly = process.argv[1] !== undefined
  && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;

if (invokedDirectly) {
  await main();
}
