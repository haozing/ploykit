import type { Diagnostic } from '../../contract/diagnostics.js';
import type { MotionPlan } from '../../contract/motion.js';
import {
  MOTION_TRANSFORM_PROPERTIES,
  parseMotionTarget,
} from '../../contract/motion.js';

export interface ValidateMotionPlanInput {
  plan: MotionPlan;
  frameCount: number;
  elementIds: readonly string[];
  instanceIds: readonly string[];
  relationIds: readonly string[];
}

function error(code: string, path: string, message: string, ref?: string): Diagnostic {
  return {
    code,
    phase: 'motion',
    severity: 'error',
    path,
    ...(ref !== undefined ? { ref } : {}),
    message,
  };
}

function isTransformProperty(property: string): boolean {
  return (MOTION_TRANSFORM_PROPERTIES as readonly string[]).includes(property);
}

/**
 * Validates the dynamic half of the motion plan after spatial resolution.
 * Layout has already decided every static frame; this only answers whether the
 * tracks can be executed by a backend without re-laying out the scene.
 *
 * `opacity` targets an element or a black-box instance; `progress` targets a
 * relation; transform properties target a positioned element or instance.
 * Relation geometry is not transformable: a connector's motion is its
 * progress track.
 */
export function validateMotionPlan(input: ValidateMotionPlanInput): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const elements = new Set(input.elementIds);
  const instances = new Set(input.instanceIds);
  const relations = new Set(input.relationIds);

  for (const track of input.plan.tracks) {
    const path = `$.motion.tracks.${track.target}`;
    const parsed = parseMotionTarget(track.target);
    if (parsed === undefined) {
      diagnostics.push(error(
        'MOTION_TARGET_PROPERTY_UNKNOWN',
        path,
        `Track target "${track.target}" does not name a motion property.`,
        track.target,
      ));
      continue;
    }
    const { base, property } = parsed;
    const transform = isTransformProperty(property);

    if (property === 'progress') {
      if (!relations.has(base) && !elements.has(base) && !instances.has(base)) {
        diagnostics.push(error(
          'MOTION_TARGET_MISSING',
          path,
          `Progress track target "${base}" is not a resolved relation, element or instance.`,
          track.target,
        ));
      }
    } else if (transform) {
      if (relations.has(base)) {
        diagnostics.push(error(
          'MOTION_TARGET_KIND',
          path,
          `Transform track target "${base}" is a relation; relation motion is progress only.`,
          track.target,
        ));
      } else if (!elements.has(base) && !instances.has(base)) {
        diagnostics.push(error(
          'MOTION_TARGET_MISSING',
          path,
          `Transform track target "${base}" is not a scene element or instance.`,
          track.target,
        ));
      }
    } else if (!elements.has(base) && !instances.has(base)) {
      diagnostics.push(error(
        'MOTION_TARGET_MISSING',
        path,
        `Opacity track target "${base}" is not a scene element or instance.`,
        track.target,
      ));
    }

    let previous = Number.NEGATIVE_INFINITY;
    for (const key of track.keys) {
      if (!Number.isSafeInteger(key.frame)) {
        diagnostics.push(error(
          'MOTION_INVALID_KEY',
          path,
          `Track "${track.target}" contains a non-integer keyframe.`,
          track.target,
        ));
        break;
      }
      if (key.frame < 0 || key.frame >= input.frameCount) {
        diagnostics.push(error(
          'MOTION_KEY_OUT_OF_RANGE',
          path,
          `Keyframe ${key.frame} is outside [0, ${input.frameCount - 1}].`,
          track.target,
        ));
      }
      if (key.frame <= previous) {
        diagnostics.push(error(
          'MOTION_KEYS_UNORDERED',
          path,
          `Keyframes for "${track.target}" must be strictly increasing.`,
          track.target,
        ));
        break;
      }
      previous = key.frame;
      if (!Number.isFinite(key.value)) {
        diagnostics.push(error(
          'MOTION_INVALID_KEY',
          path,
          `Track "${track.target}" contains a non-finite value.`,
          track.target,
        ));
        continue;
      }
      if ((property === 'scaleX' || property === 'scaleY') && key.value <= 0) {
        diagnostics.push(error(
          'MOTION_SCALE_INVALID',
          path,
          `Track "${track.target}" must keep a positive scale; received ${key.value}.`,
          track.target,
        ));
      }
      if ((property === 'opacity' || property === 'progress') && (key.value < 0 || key.value > 1)) {
        diagnostics.push(error(
          'MOTION_VALUE_RANGE',
          path,
          `Track "${track.target}" values must stay within [0, 1].`,
          track.target,
        ));
      }
    }
  }

  return diagnostics;
}
