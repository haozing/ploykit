import type { MotionFragment, MotionTrack, Outcome, TemporalWindow } from 'semantic-node-compiler';

import type { TransitionPreset } from '../contract/transition.js';
import { transitionTarget } from '../contract/transition.js';
import { TransitionPresetRegistry } from './transitions.js';

function track(
  target: string,
  window: TemporalWindow,
  fromValue: number,
  toValue: number,
): MotionTrack {
  return {
    target,
    keys: [
      { frame: window.start, value: fromValue },
      { frame: window.end, value: toValue },
    ],
    before: 'hold',
    after: 'hold',
    easing: 'linear',
  };
}

function fragment(tracks: MotionTrack[]): Outcome<MotionFragment> {
  return { ok: true, value: { tracks, diagnostics: [] }, diagnostics: [] };
}

function defaultOverlap(fromFrames: number, toFrames: number): number {
  const shorter = Math.min(fromFrames, toFrames);
  // A middle scene can carry one transition on each side. Keeping each default
  // within a third of the shorter neighbor bounds their sum at two thirds, so
  // the middle scene always keeps at least a third of its frames exclusive
  // instead of being consumed entirely by two back-to-back transitions.
  return Math.max(0, Math.min(30, Math.floor(shorter / 3)));
}

export function createCutTransition(): TransitionPreset {
  return {
    name: 'cut',
    version: 'v1',
    overlapFrames: () => 0,
    compile: () => fragment([]),
  };
}

export function createCrossfadeTransition(): TransitionPreset {
  return {
    name: 'crossfade',
    version: 'v1',
    overlapFrames: ({ fromFrames, toFrames }) => defaultOverlap(fromFrames, toFrames),
    compile: ({ from, to, window }) => fragment([
      track(transitionTarget(from, 'opacity'), window, 1, 0),
      track(transitionTarget(to, 'opacity'), window, 0, 1),
    ]),
  };
}

export function createSlideTransition(): TransitionPreset {
  return {
    name: 'slide',
    version: 'v1',
    overlapFrames: ({ fromFrames, toFrames }) => defaultOverlap(fromFrames, toFrames),
    compile: ({ from, to, window }) => fragment([
      // Values are fractions of the viewport width; the adapter maps them to px.
      track(transitionTarget(from, 'translateX'), window, 0, -1),
      track(transitionTarget(to, 'translateX'), window, 1, 0),
    ]),
  };
}

export function createWipeTransition(): TransitionPreset {
  return {
    name: 'wipe',
    version: 'v1',
    overlapFrames: ({ fromFrames, toFrames }) => defaultOverlap(fromFrames, toFrames),
    compile: ({ to, window }) => fragment([
      track(transitionTarget(to, 'progress'), window, 0, 1),
    ]),
  };
}

/** The first set required by the plan; match-cut and shader transitions are later. */
export function createDefaultTransitionRegistry(): TransitionPresetRegistry {
  const registry = new TransitionPresetRegistry();
  registry.register(createCutTransition());
  registry.register(createCrossfadeTransition());
  registry.register(createWipeTransition());
  registry.register(createSlideTransition());
  return registry;
}
