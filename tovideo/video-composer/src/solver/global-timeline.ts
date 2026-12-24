import type { TemporalWindow } from 'semantic-node-compiler';

export class VideoTimelineError extends Error {
  override readonly name = 'VideoTimelineError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

export interface GlobalSceneInput {
  id: string;
  frameCount: number;
}

export interface GlobalTransitionInput {
  id: string;
  from: string;
  to: string;
  preset: string;
  version: string;
  overlapFrames: number;
}

export interface SolvedTransition extends GlobalTransitionInput {
  window: TemporalWindow;
}

export interface SolvedGlobalTimeline {
  frameCount: number;
  scenes: Array<{ id: string; window: TemporalWindow }>;
  transitions: SolvedTransition[];
}

/**
 * Sequential scenes minus every transition overlap. The adapter never adds
 * duration back: `frameCount` here is the only global duration source.
 */
export function solveGlobalTimeline(input: {
  scenes: readonly GlobalSceneInput[];
  transitions?: readonly GlobalTransitionInput[];
}): SolvedGlobalTimeline {
  const scenes = input.scenes;
  if (scenes.length === 0) {
    throw new VideoTimelineError('VIDEO_TIMELINE_EMPTY', 'A video timeline requires at least one scene.');
  }
  const byId = new Map<string, number>();
  for (const [index, scene] of scenes.entries()) {
    if (!Number.isSafeInteger(scene.frameCount) || scene.frameCount <= 0) {
      throw new VideoTimelineError('VIDEO_SCENE_FRAME_COUNT_INVALID', `Scene "${scene.id}" has an invalid frame count.`);
    }
    if (byId.has(scene.id)) {
      throw new VideoTimelineError('VIDEO_SCENE_ID_DUPLICATE', `Scene id "${scene.id}" is duplicated.`);
    }
    byId.set(scene.id, index);
  }

  const transitions = input.transitions ?? [];
  const byBoundary = new Map<number, GlobalTransitionInput>();
  const transitionIds = new Set<string>();
  for (const transition of transitions) {
    if (transitionIds.has(transition.id)) {
      throw new VideoTimelineError('VIDEO_TRANSITION_DUPLICATE', `Transition id "${transition.id}" is duplicated.`);
    }
    transitionIds.add(transition.id);
    const fromIndex = byId.get(transition.from);
    const toIndex = byId.get(transition.to);
    if (fromIndex === undefined || toIndex === undefined) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_ENDPOINT_MISSING',
        `Transition "${transition.id}" references an unknown scene.`,
      );
    }
    if (toIndex !== fromIndex + 1) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_NON_ADJACENT',
        `Transition "${transition.id}" must connect adjacent scenes (${transition.from} -> ${transition.to}).`,
      );
    }
    if (byBoundary.has(fromIndex)) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_DUPLICATE',
        `More than one transition starts at scene "${transition.from}".`,
      );
    }
    const overlap = transition.overlapFrames;
    if (!Number.isSafeInteger(overlap) || overlap < 0) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_OVERLAP_INVALID',
        `Transition "${transition.id}" overlap must be a non-negative integer.`,
      );
    }
    if (transition.preset === 'cut' && overlap !== 0) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_OVERLAP_INVALID',
        `Cut transition "${transition.id}" must have zero overlap.`,
      );
    }
    if (transition.preset !== 'cut' && overlap === 0) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_OVERLAP_INVALID',
        `Transition "${transition.id}" uses preset "${transition.preset}" and needs a positive overlap; `
        + 'a zero-overlap boundary is a cut transition.',
      );
    }
    const fromFrames = scenes[fromIndex]?.frameCount ?? 0;
    const toFrames = scenes[toIndex]?.frameCount ?? 0;
    if (overlap >= fromFrames || overlap >= toFrames) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_TOO_LONG',
        `Transition "${transition.id}" overlap ${overlap} must be smaller than both scene durations `
        + `(${fromFrames}, ${toFrames}).`,
      );
    }
    byBoundary.set(fromIndex, transition);
  }

  // A middle scene hosts both its incoming and outgoing transition. Their
  // windows are [scene.start, previous.end) and [next.start, scene.end); if
  // the two overlaps sum to the whole scene there is no frame left that shows
  // the scene on its own, and the transition windows themselves overlap.
  for (let index = 1; index < scenes.length - 1; index += 1) {
    const scene = scenes[index];
    const incoming = byBoundary.get(index - 1);
    const outgoing = byBoundary.get(index);
    if (scene === undefined || incoming === undefined || outgoing === undefined) continue;
    const sum = incoming.overlapFrames + outgoing.overlapFrames;
    if (sum >= scene.frameCount) {
      throw new VideoTimelineError(
        'VIDEO_TRANSITION_TOO_LONG',
        `Adjacent transitions "${incoming.id}" and "${outgoing.id}" overlap ${sum} frames, `
        + `consuming scene "${scene.id}" (${scene.frameCount} frames); `
        + 'they must leave at least one exclusive frame.',
      );
    }
  }

  const solvedScenes: Array<{ id: string; window: TemporalWindow }> = [];
  let cursor = 0;
  let previousEnd = 0;
  for (const [index, scene] of scenes.entries()) {
    const overlap = index === 0 ? 0 : (byBoundary.get(index - 1)?.overlapFrames ?? 0);
    const start = index === 0 ? 0 : previousEnd - overlap;
    if (start < 0) {
      throw new VideoTimelineError('VIDEO_TIMELINE_INVALID', `Scene "${scene.id}" starts before frame 0.`);
    }
    const end = start + scene.frameCount;
    if (!Number.isSafeInteger(end)) {
      throw new VideoTimelineError('VIDEO_FRAME_COUNT_OVERFLOW', 'Global frame count exceeds the safe integer domain.');
    }
    solvedScenes.push({ id: scene.id, window: { start, end } });
    previousEnd = end;
    cursor = end;
  }

  const solvedTransitions: SolvedTransition[] = transitions.map((transition) => {
    const fromIndex = byId.get(transition.from) as number;
    const fromWindow = solvedScenes[fromIndex]?.window;
    const toWindow = solvedScenes[fromIndex + 1]?.window;
    if (fromWindow === undefined || toWindow === undefined) {
      throw new VideoTimelineError('VIDEO_TIMELINE_INVALID', `Transition "${transition.id}" lost its scene window.`);
    }
    return {
      ...transition,
      window: { start: toWindow.start, end: fromWindow.end },
    };
  });

  return { frameCount: cursor, scenes: solvedScenes, transitions: solvedTransitions };
}
