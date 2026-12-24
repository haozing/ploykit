import { describe, expect, it } from 'vitest';

import {
  createDefaultTransitionRegistry,
  createVideoCompiler,
  transitionTarget,
  validateVideoArtifact,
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
  createTestNodeCompiler,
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

  it('rejects a non-cut zero-overlap transition and adjacent overlaps that consume a middle scene', () => {
    expect(() => solveGlobalTimeline({
      scenes: [{ id: 'a', frameCount: 20 }, { id: 'b', frameCount: 20 }],
      transitions: [{ id: 'zero', from: 'a', to: 'b', preset: 'crossfade', version: 'v1', overlapFrames: 0 }],
    })).toThrow(/positive overlap/u);

    expect(() => solveGlobalTimeline({
      scenes: [
        { id: 'a', frameCount: 100 },
        { id: 'b', frameCount: 40 },
        { id: 'c', frameCount: 100 },
      ],
      transitions: [
        { id: 'ab', from: 'a', to: 'b', preset: 'crossfade', version: 'v1', overlapFrames: 20 },
        { id: 'bc', from: 'b', to: 'c', preset: 'crossfade', version: 'v1', overlapFrames: 20 },
      ],
    })).toThrow(/at least one exclusive frame/u);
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
    expect(result.artifact.frameCount).toBe(65);
    expect(result.artifact.scenes.map((scene) => scene.window)).toEqual([
      { start: 0, end: 30 },
      { start: 20, end: 65 },
    ]);
    expect(result.artifact.transitions[0]).toMatchObject({
      id: 'fade',
      preset: 'crossfade',
      version: 'v1',
      window: { start: 20, end: 30 },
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
    expect(result.artifact.frameCount).toBe(116);
    expect(result.artifact.captions[0]?.window).toEqual({ start: 20, end: 50 });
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

  it('keeps default overlaps on a short middle scene from consuming its exclusive frames', async () => {
    const result = await createTestVideoCompiler().compile({
      specVersion: '1',
      videoId: 'short-middle',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('a', 100) },
        { id: 'b', node: createSequentialSceneNode('b', 40) },
        { id: 'c', node: createSequentialSceneNode('c', 100) },
      ],
      transitions: [
        { id: 'ab', from: 'a', to: 'b', preset: 'crossfade' },
        { id: 'bc', from: 'b', to: 'c', preset: 'crossfade' },
      ],
    }, createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const [ab, bc] = result.artifact.transitions;
    const middle = result.artifact.scenes[1];
    expect(ab?.window.end).toBeLessThan(bc?.window.start ?? Number.POSITIVE_INFINITY);
    expect(middle?.window.end).toBeGreaterThan(middle?.window.start ?? 0);
    const exclusiveFrames = (bc?.window.start ?? 0) - (ab?.window.end ?? 0);
    expect(exclusiveFrames).toBeGreaterThan(0);
    expect(validateVideoArtifact(result.artifact)).toEqual([]);
  });

  it('rejects adjacent custom overlaps that leave the middle scene no exclusive frames', async () => {
    const registry = createDefaultTransitionRegistry();
    registry.register({
      name: 'wide',
      version: 'v1',
      overlapFrames: () => 30,
      compile: createCrossfadeTransition().compile,
    });
    const compiler = createVideoCompiler({
      services: { node: createTestNodeCompiler(), transitions: registry },
    });
    const result = await compiler.compile({
      specVersion: '1',
      videoId: 'wide-overlap',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('a', 100) },
        { id: 'b', node: createSequentialSceneNode('b', 40) },
        { id: 'c', node: createSequentialSceneNode('c', 100) },
      ],
      transitions: [
        { id: 'ab', from: 'a', to: 'b', preset: 'wide' },
        { id: 'bc', from: 'b', to: 'c', preset: 'wide' },
      ],
    }, createVideoTestContext());
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('VIDEO_TRANSITION_TOO_LONG');
    }
  });

  it('drops a non-cut transition whose default overlap resolves to zero', async () => {
    const result = await createTestVideoCompiler().compile({
      specVersion: '1',
      videoId: 'tiny-scene',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('a', 2) },
        { id: 'b', node: createSequentialSceneNode('b', 30) },
      ],
      transitions: [{ id: 'ab', from: 'a', to: 'b', preset: 'crossfade' }],
    }, createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.frameCount).toBe(32);
    expect(result.artifact.transitions).toEqual([]);
    expect(validateVideoArtifact(result.artifact)).toEqual([]);
  });

  it('rejects an artifact whose adjacent transition windows overlap', async () => {
    const result = await createTestVideoCompiler().compile({
      specVersion: '1',
      videoId: 'overlapping-windows',
      scenes: [
        { id: 'a', node: createSequentialSceneNode('a', 100) },
        { id: 'b', node: createSequentialSceneNode('b', 40) },
        { id: 'c', node: createSequentialSceneNode('c', 100) },
      ],
      transitions: [
        { id: 'ab', from: 'a', to: 'b', preset: 'crossfade' },
        { id: 'bc', from: 'b', to: 'c', preset: 'crossfade' },
      ],
    }, createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const tampered = JSON.parse(JSON.stringify(result.artifact)) as typeof result.artifact;
    const ab = tampered.transitions[0];
    const bc = tampered.transitions[1];
    if (ab === undefined || bc === undefined) throw new Error('missing transitions');
    // Extend the second transition backwards into the first transition's window
    // and shift the third scene window to keep the scene-start invariant.
    const newStart = ab.window.end - 5;
    bc.window.start = newStart;
    tampered.scenes[2]!.window = { start: newStart, end: newStart + 100 };
    tampered.frameCount = newStart + 100;
    const codes = validateVideoArtifact(tampered).map((item) => item.code);
    expect(codes).toContain('VIDEO_ARTIFACT_TRANSITION_INVALID');
  });
});
