import type { TemporalWindow } from 'semantic-node-compiler';

import type { ReviewedFrame } from './types.js';

/** The minimal artifact surface needed to plan observation frames. */
export interface ObservationSource {
  boundary: { events: Record<string, TemporalWindow> };
  temporal: { frameCount: number };
}

/** Motion bars use a fixed, coarse sample count inside the entrance window. */
export const MOTION_STRIP_SAMPLE_COUNT = 10;
/** Below this many frames the entrance window is too short for a strip. */
export const MIN_ENTER_WINDOW_FRAMES = 8;

function frameCountOf(source: ObservationSource): number {
  const value = Math.floor(source.temporal.frameCount);
  return Number.isFinite(value) && value > 0 ? value : 1;
}

function clampFrame(value: number, last: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.max(0, Math.min(last, Math.round(value)));
}

/** Evenly spaced integer frames over an inclusive range, de-duplicated. */
export function evenFrames(lo: number, hi: number, count: number): number[] {
  if (!Number.isFinite(lo) || !Number.isFinite(hi) || !Number.isFinite(count)) return [];
  if (count <= 0 || hi < lo) return [];
  if (count <= 1 || hi === lo) return [lo];
  const steps = Math.min(count, hi - lo + 1);
  const seen = new Set<number>();
  for (let index = 0; index < steps; index += 1) {
    const value = Math.round(lo + (index * (hi - lo)) / (steps - 1));
    seen.add(Math.max(lo, Math.min(hi, value)));
  }
  return [...seen].sort((a, b) => a - b);
}

/**
 * Key frames: the public `enter` boundaries, the peak of `emphasis`, the end of
 * `complete`, plus a 0 / 1/4 / 1/2 / 3/4 / last fallback spread. Missing
 * events simply contribute nothing; the fallback keeps the sheet useful, and
 * frames are de-duplicated so a short timeline cannot repeat a panel.
 */
export function selectKeyframes(source: ObservationSource): ReviewedFrame[] {
  const frameCount = frameCountOf(source);
  const last = frameCount - 1;
  const events = source.boundary.events;
  const candidates: ReviewedFrame[] = [];

  const enter = events.enter;
  if (enter !== undefined) {
    candidates.push({ label: 'enter.start', frame: clampFrame(enter.start, last) });
    candidates.push({ label: 'enter.end', frame: clampFrame(enter.end - 1, last) });
  }
  const emphasis = events.emphasis;
  if (emphasis !== undefined) {
    candidates.push({
      label: 'emphasis',
      frame: clampFrame(Math.floor((emphasis.start + emphasis.end - 1) / 2), last),
    });
  }
  const complete = events.complete;
  if (complete !== undefined) {
    candidates.push({ label: 'complete', frame: clampFrame(complete.end - 1, last) });
  }

  // The last frame is always part of the observation.
  candidates.push({ label: 'last', frame: last });

  // If any named window is absent, fill the sheet with the fallback spread.
  if (enter === undefined || emphasis === undefined || complete === undefined) {
    candidates.push(
      { label: 'start', frame: 0 },
      // Prefer the honest "last" label when a short timeline collapses neighbours.
      { label: 'last', frame: last },
      { label: 'quarter', frame: clampFrame(last / 4, last) },
      { label: 'half', frame: clampFrame(last / 2, last) },
      { label: 'three-quarter', frame: clampFrame((last * 3) / 4, last) },
    );
  }

  const byFrame = new Map<number, string>();
  for (const candidate of candidates) {
    if (!byFrame.has(candidate.frame)) byFrame.set(candidate.frame, candidate.label);
  }
  return [...byFrame.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([frame, label]) => ({ label, frame }));
}

/**
 * Motion strip frames: 10 samples evenly inside the public `enter` window. A
 * window shorter than eight frames (or a missing enter event) falls back to an
 * even sample over the whole timeline.
 */
export function selectMotionStripFrames(source: ObservationSource): ReviewedFrame[] {
  const frameCount = frameCountOf(source);
  const last = frameCount - 1;
  const enter = source.boundary.events.enter;

  let lo = 0;
  let hi = last;
  if (enter !== undefined && enter.end - enter.start >= MIN_ENTER_WINDOW_FRAMES) {
    const windowLo = clampFrame(enter.start, last);
    const windowHi = clampFrame(enter.end - 1, last);
    if (windowHi > windowLo) {
      lo = windowLo;
      hi = windowHi;
    }
  }

  return evenFrames(lo, hi, MOTION_STRIP_SAMPLE_COUNT).map((frame, index) => ({
    label: `motion.${index + 1}`,
    frame,
  }));
}
