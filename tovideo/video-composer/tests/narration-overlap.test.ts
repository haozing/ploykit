import { describe, expect, it } from 'vitest';
import type { NodeCompiler } from 'semantic-node-compiler';

import type { NarrationCue, VideoIntent } from '../src/index.js';
import { createVideoCompiler } from '../src/index.js';
import {
  createFakeCaptionProvider,
  createFakeNarrationProvider,
  createSequentialSceneNode,
  createTestNodeCompiler,
  createTestVideoCompiler,
  createVideoTestContext,
  FAKE_NARRATION_CUES,
} from '../src/testing.js';

function voiceScene(id: string) {
  return {
    id,
    node: {
      specVersion: '5' as const,
      nodeId: id,
      children: [{ id: 'title', type: 'text' as const, text: id, textStyle: 'title' as const }],
      timeline: { end: { op: 'latest' as const, refs: ['narration.end'] } },
    },
    narrationAsset: `voice-${id}`,
  };
}

function twoVoiceScenes(_assets: Record<string, { frameCount: number; cues: readonly NarrationCue[] }>): VideoIntent {
  return {
    specVersion: '1',
    videoId: 'narration-transition',
    scenes: [
      { id: 'a', node: voiceScene('a').node, narrationAsset: 'voice-a' },
      { id: 'b', node: voiceScene('b').node, narrationAsset: 'voice-b' },
    ],
    transitions: [{ id: 'ab', from: 'a', to: 'b', preset: 'crossfade' }],
  };
}

describe('narration and transition overlap', () => {
  it('rejects cues that overlap across a transition with VIDEO_NARRATION_OVERLAP', async () => {
    const result = await createTestVideoCompiler().compile(
      twoVoiceScenes({
        'voice-a': { frameCount: 96, cues: FAKE_NARRATION_CUES },
        'voice-b': { frameCount: 96, cues: FAKE_NARRATION_CUES },
      }),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(false);
    if (result.ok) return;
    const codes = result.errors.map((item) => item.code);
    expect(codes).toContain('VIDEO_NARRATION_OVERLAP');
    expect(codes).toContain('VIDEO_CAPTION_OVERLAP');
  });

  it('keeps captions aligned with their own narration clip without clamping at the next scene start', async () => {
    const result = await createTestVideoCompiler({
      narration: createFakeNarrationProvider({
        assets: {
          'voice-a': {
            frameCount: 96,
            cues: [{ id: 'a-line', text: '第一场台词', window: { start: 0, end: 66 } }],
          },
          'voice-b': {
            frameCount: 96,
            cues: [{ id: 'b-line', text: '第二场台词', window: { start: 0, end: 96 } }],
          },
        },
      }),
      captions: createFakeCaptionProvider(),
    }).compile(twoVoiceScenes({
      'voice-a': {
        frameCount: 96,
        cues: [{ id: 'a-line', text: '第一场台词', window: { start: 0, end: 66 } }],
      },
      'voice-b': {
        frameCount: 96,
        cues: [{ id: 'b-line', text: '第二场台词', window: { start: 0, end: 96 } }],
      },
    }), createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    // Default crossfade overlap on 96-frame scenes is 30 frames: scene b starts at 66.
    expect(result.artifact.scenes.map((scene) => scene.window)).toEqual([
      { start: 0, end: 96 },
      { start: 66, end: 162 },
    ]);
    expect(result.artifact.captions).toEqual([
      { id: 'a-line', text: '第一场台词', window: { start: 0, end: 66 } },
      { id: 'b-line', text: '第二场台词', window: { start: 66, end: 162 } },
    ]);
    const narration = result.artifact.audio.filter((clip) => clip.role === 'narration');
    expect(narration.map((clip) => clip.window)).toEqual([
      { start: 0, end: 96 },
      { start: 66, end: 162 },
    ]);
  });

  it('keeps a tail caption that starts inside the overlap region instead of inverting it', async () => {
    const result = await createTestVideoCompiler({
      narration: createFakeNarrationProvider({
        assets: {
          'voice-a': {
            frameCount: 100,
            cues: [{ id: 'tail', text: '尾句保留', window: { start: 80, end: 100 } }],
          },
          'voice-b': {
            frameCount: 100,
            cues: [{ id: 'after', text: '下一场开始', window: { start: 34, end: 100 } }],
          },
        },
      }),
    }).compile(twoVoiceScenes({
      'voice-a': {
        frameCount: 100,
        cues: [{ id: 'tail', text: '尾句保留', window: { start: 80, end: 100 } }],
      },
      'voice-b': {
        frameCount: 100,
        cues: [{ id: 'after', text: '下一场开始', window: { start: 34, end: 100 } }],
      },
    }), createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    // Default overlap on 100-frame scenes is 30; scene b starts at 70 and its
    // first cue starts at local 34 (global 104), just after the tail ends.
    expect(result.artifact.scenes[1]?.window).toEqual({ start: 70, end: 170 });
    expect(result.artifact.captions[0]?.window).toEqual({ start: 80, end: 100 });
  });

  it('sizes the narration clip from the snapshot frameCount, not the scene window', async () => {
    const result = await createTestVideoCompiler({
      narration: createFakeNarrationProvider({
        assets: { 'voice-a': { frameCount: 96 } },
      }),
    }).compile({
      specVersion: '1',
      videoId: 'longer-scene',
      scenes: [{
        id: 'a',
        node: createSequentialSceneNode('a', 130),
        narrationAsset: 'voice-a',
      }],
    }, createVideoTestContext());
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scenes[0]?.window).toEqual({ start: 0, end: 130 });
    const narration = result.artifact.audio.find((clip) => clip.role === 'narration');
    expect(narration?.window).toEqual({ start: 0, end: 96 });
    expect(result.artifact.captions.at(-1)?.window).toEqual({ start: 64, end: 96 });
  });

  it('reports a narration window that extends past the video instead of an opaque artifact error', async () => {
    const delegated = createTestNodeCompiler();
    const shortSceneCompiler: NodeCompiler = {
      describeCapabilities(version) {
        return delegated.describeCapabilities(version);
      },
      async compile(intent, context) {
        const result = await delegated.compile(intent, context);
        if (!result.ok) return result;
        return {
          ...result,
          artifact: {
            ...result.artifact,
            temporal: { ...result.artifact.temporal, frameCount: 50 },
          },
        };
      },
    };
    const result = await createVideoCompiler({
      services: {
        node: shortSceneCompiler,
        narration: createFakeNarrationProvider({
          assets: {
            'voice-a': {
              frameCount: 96,
              cues: [{ id: 'line', text: '短句', window: { start: 0, end: 40 } }],
            },
          },
        }),
      },
    }).compile({
      specVersion: '1',
      videoId: 'short-scene',
      scenes: [{
        id: 'a',
        node: voiceScene('a').node,
        narrationAsset: 'voice-a',
      }],
    }, createVideoTestContext());
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('VIDEO_NARRATION_WINDOW_INVALID');
  });
});
