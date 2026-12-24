import { describe, expect, it } from 'vitest';

import type { NodeIntent } from 'semantic-node-compiler';

import type {
  NarrationCue,
  NarrationProvider,
  NarrationSnapshot,
  VideoIntent,
} from '../src/index.js';
import {
  createVideoCompiler,
  mapNarrationCues,
  validateNarrationSnapshot,
  withNarrationExtent,
} from '../src/index.js';
import {
  createFakeNarrationProvider,
  createTestNodeCompiler,
  createTestVideoCompiler,
  createVideoTestContext,
  FAKE_NARRATION_CUES,
  FAKE_NARRATION_FRAME_COUNT,
} from '../src/testing.js';

function voiceSceneNode(end: NodeIntent['timeline'] = {
  end: { op: 'latest', refs: ['narration.end'] },
}): NodeIntent {
  return {
    specVersion: '5',
    nodeId: 'problem',
    children: [{ id: 'title', type: 'text', text: '先定位问题', textStyle: 'title' }],
    timeline: end,
  };
}

function voiceVideo(
  scenes: Array<{ id: string; node: NodeIntent; narrationAsset?: string }>,
): VideoIntent {
  return { specVersion: '1', videoId: 'voice-video', scenes };
}

function compileWith(provider: NarrationProvider | null, sceneNode: NodeIntent = voiceSceneNode()) {
  return createTestVideoCompiler({ narration: provider }).compile(
    voiceVideo([{ id: 'problem', node: sceneNode, narrationAsset: 'voice-problem' }]),
    createVideoTestContext(),
  );
}

describe('narration extent injection', () => {
  it('adds the frozen narration extent and one named window per cue without mutating the node', () => {
    const snapshot: NarrationSnapshot = {
      assetId: 'voice-problem',
      hash: 'sha256:voice',
      frameCount: 96,
      cues: [{ id: 'first', text: '先定位问题', window: { start: 0, end: 30 } }],
    };
    const base: NodeIntent = { specVersion: '5', nodeId: 'problem', children: [] };
    const withVoice = withNarrationExtent(base, snapshot);
    expect(withVoice.timeline?.extents).toContainEqual({
      id: 'narration',
      frameRate: { numerator: 30, denominator: 1 },
      frameCount: 96,
    });
    expect(withVoice.timeline?.windows).toContainEqual({
      id: 'narration.cue.first',
      from: 0,
      until: 30,
    });
    expect(base.timeline).toBeUndefined();
  });

  it('uses the video frame rate when the compiler injects the extent', () => {
    const captured: Array<{ assetId: string; frameRate: unknown }> = [];
    const provider = createFakeNarrationProvider();
    const wrapped: NarrationProvider = {
      ...(provider.version !== undefined ? { version: provider.version } : {}),
      async prepare(input) {
        captured.push({ assetId: input.assetId, frameRate: input.frameRate });
        return provider.prepare(input);
      },
    };
    return createTestVideoCompiler({ narration: wrapped }).compile(
      voiceVideo([{ id: 'problem', node: voiceSceneNode(), narrationAsset: 'voice-problem' }]),
      createVideoTestContext({ frameRate: { numerator: 24, denominator: 1 } }),
    ).then((result) => {
      expect(result.ok).toBe(true);
      expect(captured).toHaveLength(1);
      expect(captured[0]?.frameRate).toEqual({ numerator: 24, denominator: 1 });
    });
  });

  it('maps local cue windows into global frames', () => {
    const cues: NarrationCue[] = [
      { id: 'first', text: '先定位问题', window: { start: 0, end: 30 } },
      { id: 'second', text: '再解释机制', window: { start: 30, end: 64 } },
    ];
    expect(mapNarrationCues(cues, 12)).toEqual([
      { id: 'first', text: '先定位问题', window: { start: 12, end: 42 } },
      { id: 'second', text: '再解释机制', window: { start: 42, end: 76 } },
    ]);
  });
});

describe('narration provider integration', () => {
  it('compiles a narration-length scene and publishes captions and audio asset metadata', async () => {
    const result = await createTestVideoCompiler().compile(
      voiceVideo([{ id: 'problem', node: voiceSceneNode(), narrationAsset: 'voice-problem' }]),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.frameCount).toBe(FAKE_NARRATION_FRAME_COUNT);
    expect(result.artifact.scenes[0]?.window).toEqual({ start: 0, end: 96 });
    expect(result.artifact.captions.map((cue) => cue.id)).toEqual(['hook', 'detail', 'close']);
    expect(result.artifact.captions[0]?.window).toEqual({ start: 0, end: 30 });
    expect(result.artifact.captions.at(-1)?.window).toEqual({ start: 64, end: 96 });
    expect(result.artifact.assets).toContainEqual({
      assetId: 'voice-problem',
      mimeType: 'audio/wav',
      hash: 'sha256:fake-narration:voice-problem:96:0',
    });
    expect(result.artifact.provenance.providerVersions).toEqual({
      narration: 'fake-narration@1',
      captions: 'fake-captions@1',
    });
    expect(JSON.parse(JSON.stringify(result.artifact))).toEqual(result.artifact);
  });

  it('prepares one snapshot per asset and reuses it across scenes', async () => {
    let calls = 0;
    const fake = createFakeNarrationProvider();
    const provider: NarrationProvider = {
      ...(fake.version !== undefined ? { version: fake.version } : {}),
      async prepare(input) {
        calls += 1;
        return fake.prepare(input);
      },
    };
    const result = await createTestVideoCompiler({ narration: provider }).compile(
      voiceVideo([
        { id: 'first', node: voiceSceneNode(), narrationAsset: 'voice-shared' },
        { id: 'second', node: voiceSceneNode(), narrationAsset: 'voice-shared' },
      ]),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(calls).toBe(1);
    expect(result.artifact.frameCount).toBe(192);
    expect(result.artifact.scenes.map((scene) => scene.window)).toEqual([
      { start: 0, end: 96 },
      { start: 96, end: 192 },
    ]);
    expect(result.artifact.captions[3]?.window).toEqual({ start: 96, end: 126 });
    expect(result.artifact.assets.filter((asset) => asset.assetId === 'voice-shared')).toHaveLength(1);
  });

  it('shifts captions by the preceding scene length', async () => {
    const result = await createTestVideoCompiler().compile(
      voiceVideo([
        { id: 'intro', node: { specVersion: '5', nodeId: 'intro', children: [], timeline: { end: 30 } } },
        { id: 'problem', node: voiceSceneNode(), narrationAsset: 'voice-problem' },
      ]),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.scenes[1]?.window).toEqual({ start: 30, end: 126 });
    expect(result.artifact.captions[0]?.window).toEqual({ start: 30, end: 60 });
    expect(result.artifact.captions.at(-1)?.window).toEqual({ start: 94, end: 126 });
  });

  it('requires a narration provider and rejects unknown assets', async () => {
    const missing = await compileWith(null);
    expect(missing.ok).toBe(false);
    if (!missing.ok) {
      expect(missing.errors.map((item) => item.code)).toContain('VIDEO_NARRATION_PROVIDER_MISSING');
    }
    const unknown = await compileWith(createFakeNarrationProvider({ assets: {} }));
    expect(unknown.ok).toBe(false);
    if (!unknown.ok) {
      expect(unknown.errors.map((item) => item.code)).toContain('VIDEO_NARRATION_ASSET_UNKNOWN');
    }
  });

  it('changes the asset snapshot hash when the narration hash changes', async () => {
    const first = await compileWith(createFakeNarrationProvider({ hashSalt: 'a' }));
    const second = await compileWith(createFakeNarrationProvider({ hashSalt: 'b' }));
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(first.artifact.provenance.assetSnapshotHash)
      .not.toBe(second.artifact.provenance.assetSnapshotHash);
  });

  it('maps a real temporal cycle to VIDEO_TIMING_CYCLE', async () => {
    const cyclic: NodeIntent = {
      specVersion: '5',
      nodeId: 'cyclic',
      children: [{ id: 'title', type: 'text', text: 'cycle', textStyle: 'title' }],
      timeline: {
        windows: [
          { id: 'a', from: 'b.end', until: 10 },
          { id: 'b', from: 'a.end', until: 20 },
        ],
        end: 20,
      },
    };
    const result = await compileWith(createFakeNarrationProvider(), cyclic);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('VIDEO_TIMING_CYCLE');
    }
  });
});

describe('narration snapshot validation', () => {
  function snapshot(overrides: Partial<NarrationSnapshot> = {}): NarrationSnapshot {
    return {
      assetId: 'voice-problem',
      hash: 'sha256:voice',
      frameCount: 96,
      cues: [{ id: 'first', text: '先定位问题', window: { start: 0, end: 30 } }],
      ...overrides,
    };
  }

  it('accepts gaps but rejects overlap, out-of-bounds, bad ids and duplicates', () => {
    expect(validateNarrationSnapshot(snapshot({
      cues: [
        { id: 'first', text: '第一句', window: { start: 0, end: 30 } },
        { id: 'second', text: '第二句', window: { start: 40, end: 70 } },
      ],
    }))).toEqual([]);

    expect(validateNarrationSnapshot(snapshot({
      cues: [
        { id: 'first', text: '第一句', window: { start: 0, end: 40 } },
        { id: 'second', text: '第二句', window: { start: 30, end: 70 } },
      ],
    })).map((item) => item.code)).toContain('VIDEO_NARRATION_CUE_OVERLAP');

    expect(validateNarrationSnapshot(snapshot({
      cues: [{ id: 'first', text: '第一句', window: { start: 0, end: 120 } }],
    })).map((item) => item.code)).toContain('VIDEO_NARRATION_CUE_OUT_OF_BOUNDS');

    expect(validateNarrationSnapshot(snapshot({
      cues: [{ id: 'First.Cue', text: '第一句', window: { start: 0, end: 30 } }],
    })).map((item) => item.code)).toContain('VIDEO_NARRATION_CUE_ID_INVALID');

    expect(validateNarrationSnapshot(snapshot({
      cues: [
        { id: 'same', text: '一', window: { start: 0, end: 20 } },
        { id: 'same', text: '二', window: { start: 20, end: 40 } },
      ],
    })).map((item) => item.code)).toContain('VIDEO_NARRATION_CUE_DUPLICATE');
  });

  it('rejects a malformed provider snapshot at compile time', async () => {
    const provider: NarrationProvider = {
      async prepare() {
        return {
          ok: true,
          value: snapshot({
            cues: [{ id: 'Bad Cue', text: 'x', window: { start: 0, end: 30 } }],
          }),
          diagnostics: [],
        };
      },
    };
    const result = await compileWith(provider);
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('VIDEO_NARRATION_CUE_ID_INVALID');
    }
  });

  it('keeps the fixture cue texts available for stable assertions', () => {
    expect(FAKE_NARRATION_CUES.map((cue) => cue.text)).toEqual([
      '复杂概念也可以被看懂。',
      '先定位问题，再解释机制。',
      '最后用证据收束结论。',
    ]);
  });
});

describe('narration composition root', () => {
  it('does not require providers for scenes without narration', async () => {
    const compiler = createVideoCompiler({
      services: { node: createTestNodeCompiler() },
    });
    const result = await compiler.compile(
      voiceVideo([{ id: 'plain', node: { specVersion: '5', nodeId: 'plain', timeline: { end: 30 } } }]),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.artifact.captions).toEqual([]);
      expect(result.artifact.assets).toEqual([]);
      expect(result.artifact.provenance.providerVersions).toEqual({});
    }
  });
});
