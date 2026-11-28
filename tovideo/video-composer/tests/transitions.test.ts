import { describe, expect, it } from 'vitest';

import {
  createDefaultTransitionRegistry,
  transitionTarget,
} from '../src/index.js';
import {
  createCrossfadeTransition,
  createCutTransition,
  createSlideTransition,
  createWipeTransition,
} from '../src/registry/default-transitions.js';
import { solveGlobalTimeline, VideoTimelineError } from '../src/solver/global-timeline.js';
import {
  createSequentialSceneNode,
  createTestVideoCompiler,
  createVideoTestContext,
} from '../src/testing.js';
import type { VideoIntent } from '../src/index.js';

describe('transition presets', () => {
  it('registers the first required set', () => {
    const registry = createDefaultTransitionRegistry();
    expect(registry.entries().map((preset) => preset.name)).toEqual([
      'crossfade', 'cut', 'slide', 'wipe',
    ]);
    expect(registry.get('crossfade').version).toBe('v1');
  });

  it('cut has zero overlap and compiles no motion', () => {
    const cut = createCutTransition();
    expect(cut.overlapFrames({ fromFrames: 40, toFrames: 60, frameRate: { numerator: 30, denominator: 1 } })).toBe(0);
    const compiled = cut.compile({
      from: 'a',
      to: 'b',
      window: { start: 10, end: 40 },
      frameRate: { numerator: 30, denominator: 1 },
    });
    expect(compiled.ok).toBe(true);
    if (compiled.ok) expect(compiled.value.tracks).toEqual([]);
  });

  it('crossfade, slide and wipe compile the documented targets', () => {
    const window = { start: 10, end: 40 };
    const frameRate = { numerator: 30, denominator: 1 };
    const crossfade = createCrossfadeTransition().compile({ from: 'a', to: 'b', window, frameRate });
    expect(crossfade.ok && crossfade.value.tracks.map((track) => track.target)).toEqual([
      transitionTarget('a', 'opacity'),
      transitionTarget('b', 'opacity'),
    ]);
    const slide = createSlideTransition().compile({ from: 'a', to: 'b', window, frameRate });
    expect(slide.ok && slide.value.tracks).toHaveLength(2);
    if (slide.ok) expect(slide.value.tracks[0]?.target).toBe(transitionTarget('a', 'translateX'));
    const wipe = createWipeTransition().compile({ from: 'a', to: 'b', window, frameRate });
    expect(wipe.ok && wipe.value.tracks).toHaveLength(1);
    if (wipe.ok) expect(wipe.value.tracks[0]?.target).toBe(transitionTarget('b', 'progress'));
  });

  it('default overlaps stay positive and smaller than both scenes', () => {
    for (const preset of [createCrossfadeTransition(), createSlideTransition(), createWipeTransition()]) {
      const overlap = preset.overlapFrames({
        fromFrames: 40,
        toFrames: 60,
        frameRate: { numerator: 30, denominator: 1 },
      });
      expect(overlap).toBeGreaterThan(0);
      expect(overlap).toBeLessThan(40);
      expect(overlap).toBeLessThan(60);
    }
  });
});

describe('global timeline', () => {
  it('subtracts the transition overlap from the total frame count', () => {
    const solved = solveGlobalTimeline({
      scenes: [{ id: 'a', frameCount: 40 }, { id: 'b', frameCount: 60 }],
      transitions: [{ id: 't', from: 'a', to: 'b', preset: 'crossfade', version: 'v1', overlapFrames: 30 }],
    });
    expect(solved.frameCount).toBe(70);
    expect(solved.scenes).toEqual([
      { id: 'a', window: { start: 0, end: 40 } },
      { id: 'b', window: { start: 10, end: 70 } },
    ]);
    expect(solved.transitions[0]?.window).toEqual({ start: 10, end: 40 });
  });

  it('supports consecutive transitions without double-counting duration', () => {
    const solved = solveGlobalTimeline({
      scenes: [
        { id: 'a', frameCount: 30 },
        { id: 'b', frameCount: 40 },
        { id: 'c', frameCount: 50 },
      ],
      transitions: [
        { id: 'ab', from: 'a', to: 'b', preset: 'crossfade', version: 'v1', overlapFrames: 10 },
        { id: 'bc', from: 'b', to: 'c', preset: 'cut', version: 'v1', overlapFrames: 0 },
      ],
    });
    expect(solved.frameCount).toBe(110);
    expect(solved.scenes.map((scene) => scene.window)).toEqual([
      { start: 0, end: 30 },
      { start: 20, end: 60 },
      { start: 60, end: 110 },
    ]);
  });

  it('rejects non-adjacent, duplicated, cut-with-overlap and too-long transitions', () => {
    const scenes = [
      { id: 'a', frameCount: 10 },
      { id: 'b', frameCount: 20 },
      { id: 'c', frameCount: 30 },
    ];
    expect(() => solveGlobalTimeline({
      scenes,
      transitions: [{ id: 'ac', from: 'a', to: 'c', preset: 'crossfade', version: 'v1', overlapFrames: 5 }],
    })).toThrow(VideoTimelineError);
    expect(() => solveGlobalTimeline({
      scenes,
      transitions: [{ id: 'cut', from: 'a', to: 'b', preset: 'cut', version: 'v1', overlapFrames: 4 }],
    })).toThrow(/zero overlap/u);
    expect(() => solveGlobalTimeline({
      scenes,
      transitions: [{ id: 'long', from: 'a', to: 'b', preset: 'crossfade', version: 'v1', overlapFrames: 10 }],
    })).toThrow(/smaller than both/u);
  });
});

describe('video compiler: transitions', () => {
  function twoSceneVideo(transitions: VideoIntent['transitions']): VideoIntent {
    return {
      specVersion: '1',
      videoId: 'transition-video',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('a', 30) },
        { id: 'b', node: createSequentialSceneNode('b', 45) },
      ],
      ...(transitions !== undefined ? { transitions } : {}),
    };
  }

  it('applies a crossfade overlap to windows, frameCount and the transition motion', async () => {
    const result = await createTestVideoCompiler().compile(
      twoSceneVideo([{ id: 'fade', from: 'a', to: 'b', preset: 'crossfade' }]),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.frameCount).toBe(60);
    expect(result.artifact.scenes.map((scene) => scene.window)).toEqual([
      { start: 0, end: 30 },
      { start: 15, end: 60 },
    ]);
    expect(result.artifact.transitions[0]).toMatchObject({
      id: 'fade',
      preset: 'crossfade',
      version: 'v1',
      window: { start: 15, end: 30 },
    });
    expect(result.artifact.transitions[0]?.motion.tracks).toHaveLength(2);
  });

  it('publishes a zero-overlap cut as an empty-window transition', async () => {
    const result = await createTestVideoCompiler().compile(
      twoSceneVideo([{ id: 'cut', from: 'a', to: 'b', preset: 'cut' }]),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.frameCount).toBe(75);
    expect(result.artifact.transitions[0]?.window).toEqual({ start: 30, end: 30 });
    expect(result.artifact.transitions[0]?.motion.tracks).toEqual([]);
  });

  it('shifts captions when the incoming scene starts earlier', async () => {
    const result = await createTestVideoCompiler().compile({
      specVersion: '1',
      videoId: 'caption-transition',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('a', 30) },
        {
          id: 'b',
          node: {
            specVersion: '5',
            nodeId: 'b',
            children: [{ id: 'title', type: 'text', text: '旁白', textStyle: 'title' }],
            timeline: { end: { op: 'latest', refs: ['narration.end'] } },
          },
          narrationAsset: 'voice-b',
        },
      ],
      transitions: [{ id: 'fade', from: 'a', to: 'b', preset: 'crossfade' }],
    }, createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.frameCount).toBe(111);
    expect(result.artifact.captions[0]?.window).toEqual({ start: 15, end: 45 });
  });

  it('rejects a non-adjacent transition through the public compiler', async () => {
    const result = await createTestVideoCompiler().compile({
      specVersion: '1',
      videoId: 'bad-transition',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('a', 30) },
        { id: 'b', node: createSequentialSceneNode('b', 30) },
        { id: 'c', node: createSequentialSceneNode('c', 30) },
      ],
      transitions: [{ id: 'ac', from: 'a', to: 'c', preset: 'crossfade' }],
    }, createVideoTestContext());
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('VIDEO_TRANSITION_NON_ADJACENT');
    }
  });
});
