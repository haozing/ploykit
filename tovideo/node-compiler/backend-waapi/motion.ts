/**
 * Pure WAAPI keyframe construction for transform motion.
 *
 * This module contains no DOM access: the browser floor plan imports it and
 * the node-side tests exercise the exact same interpolation. Keyframe times
 * cover the union of every key that affects the target plus the plan
 * boundaries, so a keyframe pair never spans a protocol key (which would make
 * linear interpolation disagree with `sampleMotionPlan`).
 */

import {
  MOTION_DEFAULTS,
  MOTION_TRANSFORM_PROPERTIES,
  composeMotionTransform,
  parseMotionTarget,
  sampleMotionPlan,
  type MotionPlan,
  type MotionSample,
} from '../dist/contract/motion.js';

export interface TransformKeyframe {
  /** Protocol frame (0 .. frameCount). */
  frame: number;
  /** frame / frameCount, the WAAPI offset. */
  offset: number;
  /** Canonical node-coordinate CSS transform string. */
  transform: string;
  /** Full sampled state at this frame, used for exact interpolation. */
  sample: MotionSample;
}

const TRANSFORM_PROPERTIES: ReadonlySet<string> = new Set(MOTION_TRANSFORM_PROPERTIES);

function targetFrames(plan: MotionPlan, target: string, frameCount: number): number[] | null {
  const frames = new Set<number>([0, frameCount]);
  let hasTransform = false;
  for (const track of plan.tracks) {
    const parsed = parseMotionTarget(track.target);
    if (parsed === undefined || parsed.base !== target) continue;
    if (TRANSFORM_PROPERTIES.has(parsed.property)) hasTransform = true;
    for (const key of track.keys) {
      if (Number.isSafeInteger(key.frame) && key.frame >= 0 && key.frame <= frameCount) {
        frames.add(key.frame);
      }
    }
  }
  if (!hasTransform) return null;
  return [...frames].sort((left, right) => left - right);
}

function isIdentity(sample: MotionSample): boolean {
  return sample.translateX === 0
    && sample.translateY === 0
    && sample.rotation === 0
    && sample.scaleX === 1
    && sample.scaleY === 1;
}

/**
 * Builds WAAPI keyframes for `target` over the whole node timeline. Returns
 * `null` when the target has no transform track, or every sampled transform is
 * the identity (no animation is needed).
 */
export function transformKeyframes(
  plan: MotionPlan,
  target: string,
  frameCount: number,
  center: { x: number; y: number },
): TransformKeyframe[] | null {
  if (!(frameCount > 0)) return null;
  const frames = targetFrames(plan, target, frameCount);
  if (frames === null) return null;

  const keyframes: TransformKeyframe[] = frames.map((frame) => {
    const sample = sampleMotionPlan(plan, target, frame);
    return {
      frame,
      offset: frame / frameCount,
      transform: composeMotionTransform(sample, center, 'css'),
      sample,
    };
  });
  if (keyframes.every((keyframe) => isIdentity(keyframe.sample))) return null;
  return keyframes;
}

function interpolateNumber(left: number, right: number, ratio: number): number {
  if (left === right) return left;
  return left + (right - left) * ratio;
}

/**
 * Samples the keyframes at an arbitrary frame using the same piecewise-linear
 * arithmetic as `sampleMotionPlan`. Out-of-range frames hold the terminal
 * state, matching the protocol's `before/after = hold` rule.
 */
export function interpolateTransformKeyframes(
  keyframes: readonly TransformKeyframe[],
  frame: number,
): MotionSample {
  if (keyframes.length === 0) {
    throw new Error('Cannot interpolate an empty transform keyframe list.');
  }
  const first = keyframes[0];
  const last = keyframes[keyframes.length - 1];
  if (first === undefined) throw new Error('Missing first transform keyframe.');
  if (last === undefined) throw new Error('Missing last transform keyframe.');
  if (frame <= first.frame) return { ...first.sample };
  if (frame >= last.frame) return { ...last.sample };

  for (let index = 1; index < keyframes.length; index += 1) {
    const left = keyframes[index - 1];
    const right = keyframes[index];
    if (left === undefined || right === undefined) break;
    if (frame <= right.frame) {
      const span = right.frame - left.frame;
      if (span <= 0) return { ...right.sample };
      const ratio = (frame - left.frame) / span;
      const sample: MotionSample = {
        opacity: interpolateNumber(left.sample.opacity, right.sample.opacity, ratio),
        progress: interpolateNumber(left.sample.progress, right.sample.progress, ratio),
        translateX: interpolateNumber(left.sample.translateX, right.sample.translateX, ratio),
        translateY: interpolateNumber(left.sample.translateY, right.sample.translateY, ratio),
        scaleX: interpolateNumber(left.sample.scaleX, right.sample.scaleX, ratio),
        scaleY: interpolateNumber(left.sample.scaleY, right.sample.scaleY, ratio),
        rotation: interpolateNumber(left.sample.rotation, right.sample.rotation, ratio),
      };
      for (const property of Object.keys(MOTION_DEFAULTS) as Array<keyof MotionSample>) {
        if (!Number.isFinite(sample[property])) {
          throw new Error(`Transform keyframe interpolation produced a non-finite ${property}.`);
        }
      }
      return sample;
    }
  }
  return { ...last.sample };
}
