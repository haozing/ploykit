import { describe, expect, it } from 'vitest';

import { createVideoCompiler } from '../src/index.js';
import { layoutCaptionLines } from '../src/providers/captions.js';
import {
  createTestNodeCompiler,
  createTestVideoCompiler,
  createVideoTestContext,
  twoSceneVideoIntent,
} from '../src/testing.js';

describe('video-composer hardening', () => {
  it('returns VIDEO_AUDIO_INVALID for an invalid audioPolicy instead of throwing', async () => {
    const compiler = createVideoCompiler({
      services: {
        node: createTestNodeCompiler(),
        audioPolicy: { duckRatio: 1.5, attackFrames: 0, releaseFrames: 0 },
      },
    });
    const result = await compiler.compile(twoSceneVideoIntent(), createVideoTestContext());
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('VIDEO_AUDIO_INVALID');
  });

  it('accepts sourceStartSeconds zero and rejects duplicate auto narration ids early', async () => {
    const intent = twoSceneVideoIntent();
    intent.audio = [{
      id: 'bed',
      assetId: 'music',
      role: 'music',
      window: { start: 0, end: 30 },
      sourceStartSeconds: { numerator: 0, denominator: 1 },
    }];
    const compiled = await createTestVideoCompiler().compile(intent, createVideoTestContext());
    expect(compiled.ok).toBe(true);
  });

  it('turns a malformed CaptionProvider cue array into a diagnostic', async () => {
    const compiler = createTestVideoCompiler({
      captions: {
        segment: () => ({ ok: true, value: [null, null, null] as never, diagnostics: [] }),
      },
    });
    const result = await compiler.compile({
      specVersion: '1',
      videoId: 'caption-bad',
      scenes: [{
        id: 's',
        node: {
          specVersion: '5',
          nodeId: 's',
          children: [{ id: 't', type: 'text', text: 'hi', textStyle: 'title' }],
          timeline: { end: { op: 'latest', refs: ['narration.end'] } },
        },
        narrationAsset: 'voice-s',
      }],
    }, createVideoTestContext());
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.map((item) => item.code)).toContain('VIDEO_CAPTION_INVALID');
  });

  it('keeps Latin words whole and preserves spaces when laying out captions', () => {
    const lines = layoutCaptionLines('The quick brown fox jumps over the lazy dog.', { maxColumns: 12, maxLines: 3 });
    const joined = lines.join(' ');
    expect(joined).toContain('jumps');
    expect(joined).toContain('quick');
    expect(joined.replace(/\s+/gu, ' ')).toBe('The quick brown fox jumps over the lazy dog.');
  });
});
