import type { Diagnostic, DiagnosticPhase } from '../../contract/diagnostics.js';
import type { MotionPlan } from '../../contract/motion.js';
import type { ResolvedScene } from '../../contract/node.js';
import type { ExpandedStyle } from '../../contract/style.js';
import type { ResolvedTemporalPlan } from '../../contract/temporal.js';

export interface ValidatePlanInput {
  scene: ResolvedScene;
  temporal: ResolvedTemporalPlan;
  motion: MotionPlan;
  style: ExpandedStyle;
}

function warning(phase: DiagnosticPhase, code: string, path: string, message: string): Diagnostic {
  return { code, phase, severity: 'warning', path, message };
}

/**
 * Final invariants across the four solved plans. Hard semantic changes are not
 * repaired here; they become errors. Soft deviations become diagnostics.
 */
export function validatePlan(input: ValidatePlanInput): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const push = (item: Diagnostic): void => {
    diagnostics.push(item);
  };

  const elementIds = new Set<string>();
  for (const element of input.scene.elements) {
    if (elementIds.has(element.id)) {
      push({ code: 'DUPLICATE_ID', phase: 'spatial', severity: 'error', path: `$.scene.elements.${element.id}`, message: `Duplicate element id "${element.id}".` });
    }
    elementIds.add(element.id);
  }
  // Black-box instances are valid relation endpoints too.
  for (const instance of input.scene.instances) {
    if (elementIds.has(instance.id)) {
      push({ code: 'DUPLICATE_ID', phase: 'spatial', severity: 'error', path: `$.scene.instances.${instance.id}`, message: `Duplicate child id "${instance.id}".` });
    }
    elementIds.add(instance.id);
  }

  for (const relation of input.scene.relations) {
    if (!elementIds.has(relation.from.ref) || !elementIds.has(relation.to.ref)) {
      push({
        code: 'SPATIAL_ENDPOINT_MISSING',
        phase: 'spatial',
        severity: 'error',
        path: `$.relations.${relation.id}`,
        message: `Relation "${relation.id}" references a missing element.`,
        ref: relation.id,
      });
    }
  }

  const targets = new Set<string>();
  for (const track of input.motion.tracks) {
    if (targets.has(track.target)) {
      push({
        code: 'MOTION_DUPLICATE_TRACK',
        phase: 'motion',
        severity: 'error',
        path: `$.motion.tracks.${track.target}`,
        message: `More than one track animates "${track.target}".`,
        ref: track.target,
      });
    }
    targets.add(track.target);

    let previousFrame = Number.NEGATIVE_INFINITY;
    for (const key of track.keys) {
      if (!Number.isSafeInteger(key.frame)) {
        push({
          code: 'MOTION_INVALID_KEY',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${track.target}`,
          message: `Track "${track.target}" contains a non-integer keyframe.`,
          ref: track.target,
        });
        break;
      }
      if (key.frame < 0 || key.frame >= input.temporal.frameCount) {
        push({
          code: 'MOTION_KEY_OUT_OF_RANGE',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${track.target}`,
          message: `Keyframe ${key.frame} is outside [0, ${input.temporal.frameCount - 1}].`,
          ref: track.target,
        });
      }
      if (key.frame <= previousFrame) {
        push({
          code: 'MOTION_KEYS_UNORDERED',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${track.target}`,
          message: `Keyframes for "${track.target}" must be strictly increasing.`,
          ref: track.target,
        });
        break;
      }
      previousFrame = key.frame;
      if (!Number.isFinite(key.value)) {
        push({
          code: 'MOTION_INVALID_KEY',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${track.target}`,
          message: `Track "${track.target}" contains a non-finite value.`,
          ref: track.target,
        });
      }
      if ((track.target.endsWith('.opacity') || track.target.endsWith('.progress')) && (key.value < 0 || key.value > 1)) {
        push({
          code: 'MOTION_VALUE_RANGE',
          phase: 'motion',
          severity: 'error',
          path: `$.motion.tracks.${track.target}`,
          message: `Track "${track.target}" values must stay within [0, 1].`,
          ref: track.target,
        });
      }
    }
    if (track.before !== 'hold' || track.after !== 'hold') {
      push({
        code: 'MOTION_HOLD_REQUIRED',
        phase: 'motion',
        severity: 'error',
        path: `$.motion.tracks.${track.target}`,
        message: 'Motion tracks must declare before/after hold semantics.',
        ref: track.target,
      });
    }
    if ((track as { easing?: unknown }).easing !== 'linear') {
      push({
        code: 'MOTION_EASING_UNSUPPORTED',
        phase: 'motion',
        severity: 'error',
        path: `$.motion.tracks.${track.target}`,
        message: `Track "${track.target}" uses an unsupported interpolation curve.`,
        detail: 'Supported easing: linear.',
        ref: track.target,
      });
    }
  }

  for (const [id, window] of Object.entries(input.temporal.windows)) {
    if (window.start < 0 || window.end > input.temporal.frameCount || window.end <= window.start) {
      push({
        code: 'TEMPORAL_WINDOW_INVALID',
        phase: 'temporal',
        severity: 'error',
        path: `$.temporal.windows.${id}`,
        message: `Window "${id}" is outside the resolved frame domain.`,
        ref: id,
      });
    }
  }
  for (const [id, instant] of Object.entries(input.temporal.instants)) {
    if (instant < 0 || instant > input.temporal.frameCount) {
      push({
        code: 'TEMPORAL_INSTANT_INVALID',
        phase: 'temporal',
        severity: 'error',
        path: `$.temporal.instants.${id}`,
        message: `Instant "${id}" is outside the resolved frame domain.`,
        ref: id,
      });
    }
  }

  if (input.scene.motionEnvelope.width <= 0 || input.scene.motionEnvelope.height <= 0) {
    push(warning('spatial', 'MOTION_ENVELOPE_EMPTY', '$.scene.motionEnvelope', 'The motion envelope is empty.'));
  }

  return diagnostics;
}
