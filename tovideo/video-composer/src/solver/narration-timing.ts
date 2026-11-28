import type {
  Diagnostic,
  NodeIntent,
  Rational,
  TemporalWindow,
} from 'semantic-node-compiler';

import type { NarrationCue, NarrationSnapshot } from '../contract/timing.js';
import { NARRATION_CUE_ID_PATTERN, timingDiagnostic } from '../contract/timing.js';

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function isNonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0;
}

function isWindow(value: unknown): value is TemporalWindow {
  if (!isPlainObject(value)) return false;
  const start = value.start;
  const end = value.end;
  return Number.isSafeInteger(start)
    && Number.isSafeInteger(end)
    && (start as number) >= 0
    && (end as number) > (start as number);
}

/**
 * Strict validation of a frozen provider snapshot. Gaps (silence between
 * sentences) are legal; overlaps, out-of-range cues, duplicate ids and
 * non-integer windows are not.
 */
export function validateNarrationSnapshot(
  value: unknown,
  path = '$.narration',
): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  if (!isPlainObject(value)) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_NARRATION_INVALID',
      phase: 'context',
      path,
      message: 'Narration snapshot must be a plain object.',
    }));
    return diagnostics;
  }
  for (const key of Object.keys(value)) {
    if (!['assetId', 'hash', 'frameCount', 'cues', 'mimeType'].includes(key)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_INVALID',
        phase: 'context',
        path: `${path}.${key}`,
        message: `Unknown narration snapshot field "${key}".`,
      }));
    }
  }
  if (!isNonEmptyString(value.assetId)) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_NARRATION_INVALID',
      phase: 'context',
      path: `${path}.assetId`,
      message: 'Narration snapshot assetId must be a non-empty string.',
    }));
  }
  if (!isNonEmptyString(value.hash)) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_NARRATION_INVALID',
      phase: 'context',
      path: `${path}.hash`,
      message: 'Narration snapshot hash must be a non-empty string.',
    }));
  }
  if (!Number.isSafeInteger(value.frameCount) || (value.frameCount as number) <= 0) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_NARRATION_INVALID',
      phase: 'context',
      path: `${path}.frameCount`,
      message: 'Narration snapshot frameCount must be a positive safe integer.',
    }));
  }
  if (value.mimeType !== undefined && !isNonEmptyString(value.mimeType)) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_NARRATION_INVALID',
      phase: 'context',
      path: `${path}.mimeType`,
      message: 'Narration snapshot mimeType must be a non-empty string when present.',
    }));
  }
  if (!Array.isArray(value.cues)) {
    diagnostics.push(timingDiagnostic({
      code: 'VIDEO_NARRATION_INVALID',
      phase: 'context',
      path: `${path}.cues`,
      message: 'Narration snapshot cues must be an array.',
    }));
    return diagnostics;
  }

  const frameCount = Number.isSafeInteger(value.frameCount) ? value.frameCount as number : 0;
  const ids = new Set<string>();
  let previousEnd = 0;
  value.cues.forEach((raw, index) => {
    const cuePath = `${path}.cues[${index}]`;
    if (!isPlainObject(raw)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_INVALID',
        phase: 'context',
        path: cuePath,
        message: 'Narration cue must be a plain object.',
      }));
      return;
    }
    for (const key of Object.keys(raw)) {
      if (!['id', 'text', 'window'].includes(key)) {
        diagnostics.push(timingDiagnostic({
          code: 'VIDEO_NARRATION_INVALID',
          phase: 'context',
          path: `${cuePath}.${key}`,
          message: `Unknown narration cue field "${key}".`,
        }));
      }
    }
    if (!isNonEmptyString(raw.id) || !NARRATION_CUE_ID_PATTERN.test(raw.id)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_CUE_ID_INVALID',
        phase: 'context',
        path: `${cuePath}.id`,
        message: 'Cue id must match ^[a-z][a-z0-9-]*$ (dot-free, kebab-case).',
      }));
    } else if (ids.has(raw.id)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_CUE_DUPLICATE',
        phase: 'context',
        path: `${cuePath}.id`,
        message: `Cue id "${raw.id}" is duplicated.`,
      }));
    } else {
      ids.add(raw.id);
    }
    if (!isNonEmptyString(raw.text)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_INVALID',
        phase: 'context',
        path: `${cuePath}.text`,
        message: 'Cue text must be a non-empty string.',
      }));
    }
    if (!isWindow(raw.window)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_CUE_WINDOW_INVALID',
        phase: 'context',
        path: `${cuePath}.window`,
        message: 'Cue window must be an integer [start, end) with start >= 0 and start < end.',
      }));
      return;
    }
    const window = raw.window;
    if (window.end > frameCount) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_CUE_OUT_OF_BOUNDS',
        phase: 'context',
        path: `${cuePath}.window`,
        message: `Cue window end ${window.end} exceeds narration frameCount ${frameCount}.`,
      }));
    }
    if (window.start < previousEnd) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_NARRATION_CUE_OVERLAP',
        phase: 'context',
        path: `${cuePath}.window`,
        message: `Cue "${raw.id}" overlaps the previous cue; narration cues must be ordered and disjoint.`,
      }));
    }
    previousEnd = Math.max(previousEnd, window.end);
  });
  return diagnostics;
}

/**
 * Injects a frozen narration extent plus one named window per cue into the
 * scene timeline. Returns a fresh node; the input is never mutated. The
 * provider's duration is authoritative — nothing in this function reads the
 * scene's own timeline end.
 */
export function withNarrationExtent(
  node: NodeIntent,
  snapshot: NarrationSnapshot,
  frameRate: Rational = { numerator: 30, denominator: 1 },
): NodeIntent {
  const timeline = node.timeline ?? {};
  const extents = [...(timeline.extents ?? [])];
  const windows = [...(timeline.windows ?? [])];
  if (extents.some((extent) => extent.id === 'narration')) {
    throw new Error('VIDEO_TIMING_DUPLICATE: scene already declares a narration extent.');
  }
  extents.push({
    id: 'narration',
    frameRate: { numerator: frameRate.numerator, denominator: frameRate.denominator },
    frameCount: snapshot.frameCount,
  });
  // A window derived from the extent gives scenes a two-segment reference
  // (`narration.end`) for their own duration; cue windows stay available
  // individually as `narration.cue.<id>`.
  if (windows.some((window) => window.id === 'narration')) {
    throw new Error('VIDEO_TIMING_DUPLICATE: scene already declares window "narration".');
  }
  windows.push({ id: 'narration', from: 0, for: { extent: 'narration' } });
  for (const cue of snapshot.cues) {
    const id = `narration.cue.${cue.id}`;
    if (windows.some((window) => window.id === id)) {
      throw new Error(`VIDEO_TIMING_DUPLICATE: scene already declares window "${id}".`);
    }
    windows.push({ id, from: cue.window.start, until: cue.window.end });
  }
  return {
    ...node,
    timeline: {
      ...timeline,
      extents,
      windows,
    },
  };
}

/** Shifts local narration cue windows into the global video frame domain. */
export function mapNarrationCues(
  cues: readonly NarrationCue[],
  sceneStartFrame: number,
): NarrationCue[] {
  if (!Number.isSafeInteger(sceneStartFrame) || sceneStartFrame < 0) {
    throw new Error('sceneStartFrame must be a non-negative safe integer.');
  }
  return cues.map((cue) => ({
    id: cue.id,
    text: cue.text,
    window: {
      start: cue.window.start + sceneStartFrame,
      end: cue.window.end + sceneStartFrame,
    },
  }));
}

/** Validates already-mapped caption cues against the global frame domain. */
export function validateCaptionCues(
  cues: readonly NarrationCue[],
  videoFrameCount: number,
  path = '$.captions',
): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const ids = new Set<string>();
  let previousEnd = 0;
  cues.forEach((cue, index) => {
    const cuePath = `${path}[${index}]`;
    if (!NARRATION_CUE_ID_PATTERN.test(cue.id)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_INVALID',
        phase: 'boundary',
        path: `${cuePath}.id`,
        message: 'Caption id must match ^[a-z][a-z0-9-]*$.',
      }));
    }
    if (ids.has(cue.id)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_INVALID',
        phase: 'boundary',
        path: `${cuePath}.id`,
        message: `Caption id "${cue.id}" is duplicated.`,
      }));
    }
    ids.add(cue.id);
    if (!isNonEmptyString(cue.text)) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_INVALID',
        phase: 'boundary',
        path: `${cuePath}.text`,
        message: 'Caption text must be a non-empty string.',
      }));
    }
    if (!Number.isSafeInteger(cue.window.start)
      || !Number.isSafeInteger(cue.window.end)
      || cue.window.start < 0
      || cue.window.end <= cue.window.start
      || cue.window.end > videoFrameCount) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_INVALID',
        phase: 'boundary',
        path: `${cuePath}.window`,
        message: `Caption window must be a non-empty integer range inside [0, ${videoFrameCount}].`,
      }));
    }
    if (cue.window.start < previousEnd) {
      diagnostics.push(timingDiagnostic({
        code: 'VIDEO_CAPTION_OVERLAP',
        phase: 'boundary',
        path: `${cuePath}.window`,
        message: 'Caption cues must not overlap in the global timeline.',
      }));
    }
    previousEnd = Math.max(previousEnd, cue.window.end);
  });
  return diagnostics;
}
