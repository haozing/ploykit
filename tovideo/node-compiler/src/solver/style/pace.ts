import type { MotionMood } from '../../contract/style.js';

export interface Pace {
  fadeFrames: number;
  drawPixelsPerSecond: number;
  minFrames: number;
  maxFrames: number;
}

/** Pace presets shared by all style expanders. */
export const PACES: Record<MotionMood, Pace> = {
  calm: { fadeFrames: 18, drawPixelsPerSecond: 240, minFrames: 6, maxFrames: 54 },
  normal: { fadeFrames: 12, drawPixelsPerSecond: 320, minFrames: 4, maxFrames: 42 },
  lively: { fadeFrames: 8, drawPixelsPerSecond: 420, minFrames: 3, maxFrames: 30 },
};

export function paceFor(mood: MotionMood): Pace {
  return PACES[mood];
}
