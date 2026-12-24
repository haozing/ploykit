import type { MotionPlan, MotionSample } from '../../contract/motion.js';
import { MOTION_TRANSFORM_PROPERTIES, parseMotionTarget, sampleMotionPlan } from '../../contract/motion.js';
import type { ResolvedScene } from '../../contract/node.js';
import type { SpatialFrame } from '../../contract/spatial.js';
import { unionFrames } from '../geometry/frames.js';

/**
 * Motion envelope from actual transform tracks.
 *
 * Only translate/scale/rotation can move a frame outside its laid-out box.
 * Opacity and relation-progress tracks cannot, so an opacity-only scene keeps
 * the content bounds and never reports a false overshoot. Translate/scale are
 * linear, but rotation is interpolated as an angle while the rotated AABB is
 * trigonometric, so intermediate frames can exceed both endpoints; rotation
 * targets therefore also sample the critical interior frames.
 */
export function computeMotionEnvelope(scene: ResolvedScene, plan: MotionPlan): SpatialFrame {
  const frames: SpatialFrame[] = [
    ...scene.elements.map((element) => element.frame),
    ...scene.instances.map((instance) => instance.frame),
    ...scene.relations.map((relation) => relation.bbox),
    ...scene.relations.flatMap((relation) => (relation.label !== undefined ? [relation.label.frame] : [])),
  ];

  const keyFramesByTarget = new Map<string, Set<number>>();
  for (const track of plan.tracks) {
    const parsed = parseMotionTarget(track.target);
    if (parsed === undefined) continue;
    if (!(MOTION_TRANSFORM_PROPERTIES as readonly string[]).includes(parsed.property)) continue;
    const framesForTarget = keyFramesByTarget.get(parsed.base) ?? new Set<number>();
    for (const key of track.keys) framesForTarget.add(key.frame);
    keyFramesByTarget.set(parsed.base, framesForTarget);
  }

  for (const [target, keyFrames] of keyFramesByTarget) {
    const frame = targetFrame(scene, target);
    if (frame === undefined) continue;
    for (const sampleFrame of candidateFrames(plan, target, frame, keyFrames)) {
      frames.push(transformFrame(frame, sampleMotionPlan(plan, target, sampleFrame)));
    }
  }

  return unionFrames(frames) ?? {
    x: 0,
    y: 0,
    width: scene.viewport.width,
    height: scene.viewport.height,
  };
}

/**
 * Frames whose transform sample must be measured: every key frame, plus for
 * rotation tracks the interior integer frames (short spans) or frames near
 * the analytic AABB extrema (long spans).
 */
function candidateFrames(
  plan: MotionPlan,
  target: string,
  frame: SpatialFrame,
  keyFrames: ReadonlySet<number>,
): number[] {
  const keys = [...keyFrames].sort((left, right) => left - right);
  const rotationTracks = plan.tracks.filter((track) => {
    const parsed = parseMotionTarget(track.target);
    return parsed !== undefined && parsed.base === target && parsed.property === 'rotation';
  });
  if (rotationTracks.length === 0) return keys;

  const frames = new Set<number>(keys);
  const addWindow = (from: number, to: number): void => {
    for (const candidate of [Math.floor(from), Math.ceil(from), Math.floor(to), Math.ceil(to)]) {
      if (Number.isSafeInteger(candidate)) frames.add(candidate);
    }
  };
  const width = Math.max(1e-6, frame.width);
  const height = Math.max(1e-6, frame.height);
  // Critical angles of W(θ)=w|cosθ|+h|sinθ| and H(θ)=w|sinθ|+h|cosθ| repeat
  // every 180 degrees.
  const criticalDegrees = [
    (Math.atan2(height, width) * 180) / Math.PI,
    (Math.atan2(width, height) * 180) / Math.PI,
  ];
  for (const track of rotationTracks) {
    for (let index = 1; index < track.keys.length; index += 1) {
      const left = track.keys[index - 1];
      const right = track.keys[index];
      if (left === undefined || right === undefined) continue;
      const span = right.frame - left.frame;
      if (span <= 0) continue;
      if (span <= 360) {
        for (let sample = left.frame; sample <= right.frame; sample += 1) frames.add(sample);
        continue;
      }
      const low = Math.min(left.value, right.value);
      const high = Math.max(left.value, right.value);
      for (const base of criticalDegrees) {
        for (let turn = -8; turn <= 8; turn += 1) {
          const angle = base + turn * 180;
          if (angle < low || angle > high) continue;
          const progress = (angle - left.value) / (right.value - left.value);
          if (!Number.isFinite(progress) || progress < 0 || progress > 1) continue;
          const frameNumber = left.frame + progress * span;
          addWindow(frameNumber - 1, frameNumber + 1);
        }
      }
      for (let step = 0; step <= 32; step += 1) {
        frames.add(Math.round(left.frame + (span * step) / 32));
      }
    }
  }
  return [...frames].sort((left, right) => left - right);
}

function targetFrame(scene: ResolvedScene, target: string): SpatialFrame | undefined {
  const element = scene.elements.find((candidate) => candidate.id === target);
  if (element !== undefined) return element.frame;
  const instance = scene.instances.find((candidate) => candidate.id === target);
  if (instance !== undefined) return instance.frame;
  const relation = scene.relations.find((candidate) => candidate.id === target);
  if (relation !== undefined) return relation.bbox;
  return undefined;
}

/** Conservative axis-aligned box after scale + rotation around the frame center. */
function transformFrame(frame: SpatialFrame, sample: MotionSample): SpatialFrame {
  const centerX = frame.x + frame.width / 2 + sample.translateX;
  const centerY = frame.y + frame.height / 2 + sample.translateY;
  const width = frame.width * Math.abs(sample.scaleX);
  const height = frame.height * Math.abs(sample.scaleY);
  const radians = (sample.rotation * Math.PI) / 180;
  const cosine = Math.abs(Math.cos(radians));
  const sine = Math.abs(Math.sin(radians));
  const rotatedWidth = width * cosine + height * sine;
  const rotatedHeight = width * sine + height * cosine;
  return {
    x: centerX - rotatedWidth / 2,
    y: centerY - rotatedHeight / 2,
    width: rotatedWidth,
    height: rotatedHeight,
  };
}

/** One motion target whose transformed box leaves the viewport at some key. */
export interface MotionEnvelopeOffender {
  /** Scene element / instance / relation id the track animates. */
  target: string;
  /** First key frame at which the target leaves the viewport. */
  frame: number;
  /** How far the box sticks out on each side, in pixels (0 = inside). */
  overflow: { left: number; top: number; right: number; bottom: number };
}

/**
 * The targets responsible for an envelope that exceeds the viewport, with the
 * side and amount of each overshoot.
 *
 * `computeMotionEnvelope` only returns the union, so a "clipped" diagnostic on
 * its own cannot say WHAT to fix: an author (human or agent) told "motion
 * overshoot extends past the viewport" cannot tell whether to enlarge the
 * slot, drop the overshooting preset, or shrink the element. This walks the
 * same samples and names them. Deterministic: targets in plan order, each
 * reported at its first offending key.
 */
export function findMotionEnvelopeOffenders(
  scene: ResolvedScene,
  plan: MotionPlan,
  viewport: SpatialFrame,
): MotionEnvelopeOffender[] {
  const keyFramesByTarget = new Map<string, number[]>();
  for (const track of plan.tracks) {
    const parsed = parseMotionTarget(track.target);
    if (parsed === undefined) continue;
    if (!(MOTION_TRANSFORM_PROPERTIES as readonly string[]).includes(parsed.property)) continue;
    const list = keyFramesByTarget.get(parsed.base) ?? [];
    for (const key of track.keys) list.push(key.frame);
    keyFramesByTarget.set(parsed.base, list);
  }

  const offenders: MotionEnvelopeOffender[] = [];
  for (const [target, keyFrames] of keyFramesByTarget) {
    const frame = targetFrame(scene, target);
    if (frame === undefined) continue;
    const unique = candidateFrames(plan, target, frame, new Set(keyFrames));
    for (const keyFrame of unique) {
      const box = transformFrame(frame, sampleMotionPlan(plan, target, keyFrame));
      const overflow = {
        left: Math.max(0, viewport.x - box.x),
        top: Math.max(0, viewport.y - box.y),
        right: Math.max(0, box.x + box.width - (viewport.x + viewport.width)),
        bottom: Math.max(0, box.y + box.height - (viewport.y + viewport.height)),
      };
      if (Math.max(overflow.left, overflow.top, overflow.right, overflow.bottom) > 1e-6) {
        offenders.push({ target, frame: keyFrame, overflow });
        break;
      }
    }
  }
  return offenders;
}
