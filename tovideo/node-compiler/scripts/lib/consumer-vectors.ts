import { createHash } from 'node:crypto';

import type { ArtifactBundle } from '../../src/contract/artifact.js';
import { MOTION_DEFAULTS, parseMotionTarget, sampleMotionTrack } from '../../src/contract/motion.js';
import type { MotionProperty, MotionSample } from '../../src/contract/motion.js';
import { stableStringify } from '../../src/contract/json.js';
import { bundleHash } from '../../src/artifact/snapshot.js';
import { CONSUMER_PROFILE } from './node-package.js';

/**
 * Consumer golden vectors (component-system plan Task 21).
 *
 * Tooling under scripts/: one vector per selected frame carries the exact
 * semantic state a browser consumer must reconstruct: every MotionTrack sample,
 * element/instance transform state and relation draw progress. Pixel values are
 * deliberately absent; semantics are the hard contract.
 */

export interface ConsumerVectorTrack {
  target: string;
  property: MotionProperty;
  value: number;
}

export interface ConsumerVectorElement {
  id: string;
  frame: { x: number; y: number; width: number; height: number };
  opacity: number;
  translateX: number;
  translateY: number;
  scaleX: number;
  scaleY: number;
  rotation: number;
  progress: number;
}

export interface ConsumerVectorInstance extends ConsumerVectorElement {
  childIndex: number;
  definition: { name: string; version: string };
  frameOffset: number;
  boundaryHash: string;
}

export interface ConsumerVectorRelation {
  id: string;
  from: { ref: string; anchor: string };
  to: { ref: string; anchor: string };
  fromAnchor: string;
  toAnchor: string;
  progress: number;
}

export interface ConsumerVector {
  frame: number;
  nodeId: string;
  elements: ConsumerVectorElement[];
  instances: ConsumerVectorInstance[];
  relations: ConsumerVectorRelation[];
  tracks: ConsumerVectorTrack[];
}

export interface ConsumerVectorSet {
  consumerProfile: typeof CONSUMER_PROFILE;
  artifactProtocol: '9';
  bundleHash: string;
  vectorSetHash: string;
  frameCount: number;
  frames: number[];
  vectors: ConsumerVector[];
}

function sha256(text: string): string {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

function round6(value: number): number {
  const rounded = Math.round(value * 1e6) / 1e6;
  return Object.is(rounded, -0) ? 0 : rounded;
}

function finite(value: number | undefined, fallback: number): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback;
}

function stateOf(
  id: string,
  values: ReadonlyMap<string, number>,
): Pick<MotionSample, 'opacity' | 'progress' | 'translateX' | 'translateY' | 'scaleX' | 'scaleY' | 'rotation'> {
  return {
    opacity: finite(values.get(`${id}.opacity`), MOTION_DEFAULTS.opacity),
    progress: finite(values.get(`${id}.progress`), MOTION_DEFAULTS.progress),
    translateX: finite(values.get(`${id}.translateX`), MOTION_DEFAULTS.translateX),
    translateY: finite(values.get(`${id}.translateY`), MOTION_DEFAULTS.translateY),
    scaleX: finite(values.get(`${id}.scaleX`), MOTION_DEFAULTS.scaleX),
    scaleY: finite(values.get(`${id}.scaleY`), MOTION_DEFAULTS.scaleY),
    rotation: finite(values.get(`${id}.rotation`), MOTION_DEFAULTS.rotation),
  };
}

/** Frame domain is `[0, frameCount - 1]`; event windows are clamped into it. */
function selectedFrames(bundle: ArtifactBundle): number[] {
  const artifact = bundle.artifact;
  const last = artifact.temporal.frameCount - 1;
  const mid = Math.floor(last / 2);
  const frames = new Set<number>([0, mid, last]);
  for (const window of Object.values(artifact.boundary.events)) {
    for (const edge of [window.start, window.end]) {
      frames.add(Math.max(0, Math.min(last, edge)));
    }
  }
  for (const track of artifact.motion.tracks) {
    for (const key of track.keys) {
      if (key.frame >= 0 && key.frame <= last) frames.add(key.frame);
    }
  }
  return [...frames].sort((left, right) => left - right);
}

function vectorAt(bundle: ArtifactBundle, frame: number): ConsumerVector {
  const artifact = bundle.artifact;
  const values = new Map<string, number>();
  const tracks: ConsumerVectorTrack[] = [];
  for (const track of artifact.motion.tracks) {
    const value = round6(sampleMotionTrack(track, frame));
    values.set(track.target, value);
    const parsed = parseMotionTarget(track.target);
    if (parsed !== undefined) tracks.push({ target: track.target, property: parsed.property, value });
  }
  return {
    frame,
    nodeId: artifact.nodeId,
    elements: artifact.scene.elements.map((element) => ({
      id: element.id,
      frame: { ...element.frame },
      ...stateOf(element.id, values),
    })),
    instances: artifact.scene.instances.map((instance, childIndex) => ({
      id: instance.id,
      childIndex,
      definition: { ...instance.definition },
      frame: { ...instance.frame },
      frameOffset: instance.frameOffset,
      boundaryHash: instance.boundaryHash,
      ...stateOf(instance.id, values),
    })),
    relations: artifact.scene.relations.map((relation) => ({
      id: relation.id,
      from: { ...relation.from },
      to: { ...relation.to },
      fromAnchor: relation.from.anchor,
      toAnchor: relation.to.anchor,
      progress: finite(values.get(`${relation.id}.progress`), MOTION_DEFAULTS.progress),
    })),
    tracks,
  };
}

/**
 * Deterministic vector set for one bundle. Exporting twice must produce the
 * same `vectorSetHash`; the Go/browser consumer compares these values with
 * property-specific tolerances, never pixel bytes.
 */
export function buildConsumerVectorSet(bundle: ArtifactBundle): ConsumerVectorSet {
  const frames = selectedFrames(bundle);
  const vectors = frames.map((frame) => vectorAt(bundle, frame));
  const vectorSetHash = sha256(stableStringify(vectors));
  return {
    consumerProfile: CONSUMER_PROFILE,
    artifactProtocol: '9',
    bundleHash: bundleHash(bundle),
    vectorSetHash,
    frameCount: bundle.artifact.temporal.frameCount,
    frames,
    vectors,
  };
}
