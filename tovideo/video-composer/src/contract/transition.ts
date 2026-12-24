import type { MotionFragment, Outcome, Rational, TemporalWindow } from 'semantic-node-compiler';

/** Caller-facing transition between two adjacent scenes. */
export interface TransitionIntent {
  id: string;
  from: string;
  to: string;
  preset: string;
  version?: string;
}

/**
 * The minimum overlap budget for a transition. Overlap is expressed in whole
 * frames and must stay smaller than both adjacent scene durations.
 */
export interface TransitionPreset {
  name: string;
  version: string;
  overlapFrames(input: { fromFrames: number; toFrames: number; frameRate: Rational }): number;
  compile(input: {
    from: string;
    to: string;
    window: TemporalWindow;
    frameRate: Rational;
  }): Outcome<MotionFragment>;
}

export const TRANSITION_TARGET_PROPERTY = 'opacity' as const;

/** Target a transition motion fragment addresses, e.g. `scene.hook`. */
export function transitionTarget(sceneId: string, property: 'opacity' | 'translateX' | 'progress'): string {
  return `scene.${sceneId}.${property}`;
}
