import { describe, expect, it } from 'vitest';

import type { NodeIntent } from 'semantic-node-compiler';

import type { CaptionProvider, NarrationCue, VideoIntent } from '../src/index.js';
import {
  CAPTION_MAX_LINES,
  layoutCaptionLines,
  parseVideoArtifact,
  serializeVideoArtifact,
  validateCaptionCues,
  validateVideoArtifact,
} from '../src/index.js';
import {
  createTestVideoCompiler,
  createVideoTestContext,
} from '../src/testing.js';

function captionVideo(): VideoIntent {
  const node: NodeIntent = {
    specVersion: '5',
    nodeId: 'problem',
    children: [{ id: 'title', type: 'text', text: '先定位问题', textStyle: 'title' }],
    timeline: { end: { op: 'latest', refs: ['narration.end'] } },
  };
  return {
    specVersion: '1',
    videoId: 'caption-video',
    scenes: [{ id: 'problem', node, narrationAsset: 'voice-problem' }],
  };
}

const TRANSCRIBED = '先定位问题，再解释机制！'; // deliberately different from any cue

describe('caption provider contract', () => {
  it('passes maxLines=2 and keeps narration text, ids and windows identical', async () => {
    const seen: Array<{ maxLines: number; cues: NarrationCue[] }> = [];
    const provider: CaptionProvider = {
      version: 'test-captions@1',
      segment(input) {
        seen.push(input);
        return {
          ok: true,
          value: input.cues.map((cue) => ({
            id: cue.id,
            text: cue.text,
            window: { start: cue.window.start, end: cue.window.end },
          })),
          diagnostics: [],
        };
      },
    };
    const result = await createTestVideoCompiler({ captions: provider }).compile(
      captionVideo(),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(seen).toHaveLength(1);
    expect(seen[0]?.maxLines).toBe(2);
    expect(CAPTION_MAX_LINES).toBe(2);
    expect(result.artifact.captions.map((cue) => cue.text)).toEqual(
      seen[0]?.cues.map((cue) => cue.text),
    );
    expect(result.artifact.provenance.providerVersions.captions).toBe('test-captions@1');
  });

  it('rejects retranscription', async () => {
    const provider: CaptionProvider = {
      segment(input) {
        return {
          ok: true,
          value: input.cues.map((cue) => ({
            ...cue,
            text: `${TRANSCRIBED}${cue.text}`,
            window: { start: cue.window.start, end: cue.window.end },
          })),
          diagnostics: [],
        };
      },
    };
    const result = await createTestVideoCompiler({ captions: provider }).compile(
      captionVideo(),
      createVideoTestContext(),
    );
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('VIDEO_CAPTION_RETRANSCRIBED');
    }
  });

  it('rejects dropped cues and shifted windows', async () => {
    const dropped: CaptionProvider = {
      segment(input) {
        return { ok: true, value: input.cues.slice(0, 1), diagnostics: [] };
      },
    };
    const shifted: CaptionProvider = {
      segment(input) {
        return {
          ok: true,
          value: input.cues.map((cue) => ({
            ...cue,
            window: { start: cue.window.start + 1, end: cue.window.end + 1 },
          })),
          diagnostics: [],
        };
      },
    };
    const droppedResult = await createTestVideoCompiler({ captions: dropped }).compile(
      captionVideo(), createVideoTestContext(),
    );
    expect(droppedResult.ok).toBe(false);
    if (!droppedResult.ok) {
      expect(droppedResult.errors.map((item) => item.code)).toContain('VIDEO_CAPTION_INVALID');
    }
    const shiftedResult = await createTestVideoCompiler({ captions: shifted }).compile(
      captionVideo(), createVideoTestContext(),
    );
    expect(shiftedResult.ok).toBe(false);
    if (!shiftedResult.ok) {
      expect(shiftedResult.errors.map((item) => item.code)).toContain('VIDEO_CAPTION_WINDOW_MISMATCH');
    }
  });

  it('turns a malformed provider return into a stable diagnostic instead of throwing', async () => {
    const provider = {
      segment(): unknown {
        return { ok: true, value: 'not-an-array', diagnostics: [] };
      },
    } as unknown as CaptionProvider;
    const result = await createTestVideoCompiler({ captions: provider }).compile(
      captionVideo(), createVideoTestContext(),
    );
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('VIDEO_CAPTION_INVALID');
    }
  });
});

describe('caption timing and serialization', () => {
  it('preserves CJK punctuation and digits without rewriting', async () => {
    const result = await createTestVideoCompiler().compile(
      captionVideo(), createVideoTestContext(),
    );
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.captions.map((cue) => cue.text)).toEqual([
      '复杂概念也可以被看懂。',
      '先定位问题，再解释机制。',
      '最后用证据收束结论。',
    ]);
  });

  it('publication is deterministic and survives a JSON round trip', async () => {
    const first = await createTestVideoCompiler().compile(captionVideo(), createVideoTestContext());
    const second = await createTestVideoCompiler().compile(captionVideo(), createVideoTestContext());
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(serializeVideoArtifact(first.artifact)).toBe(serializeVideoArtifact(second.artifact));
    const restored = parseVideoArtifact(serializeVideoArtifact(first.artifact));
    expect(restored.captions).toEqual(first.artifact.captions);
    expect(validateVideoArtifact(restored)).toEqual([]);
  });

  it('validateCaptionCues rejects overlap, out-of-range windows and duplicate ids', () => {
    const cues: NarrationCue[] = [
      { id: 'a', text: '一', window: { start: 0, end: 30 } },
      { id: 'a', text: '二', window: { start: 20, end: 40 } },
      { id: 'ok', text: '三', window: { start: 50, end: 80 } },
    ];
    const codes = validateCaptionCues(cues, 96).map((item) => item.code);
    expect(codes).toContain('VIDEO_CAPTION_INVALID');
    expect(codes).toContain('VIDEO_CAPTION_OVERLAP');

    expect(validateCaptionCues([
      { id: 'late', text: 'x', window: { start: 90, end: 100 } },
    ], 96).map((item) => item.code)).toContain('VIDEO_CAPTION_INVALID');
  });
});

describe('caption line layout', () => {
  it('breaks long CJK text at punctuation and clamps to two lines without rewriting', () => {
    const text = '先定位问题，再解释机制，最后用证据收束结论。2026 年的 GPT-4o 演示包含三个步骤。';
    const lines = layoutCaptionLines(text, { maxLines: 2, maxColumns: 18 });
    expect(lines.length).toBeLessThanOrEqual(2);
    expect(lines.join('')).toContain('2026');
    expect(lines.join('')).toContain('GPT-4o');
    expect(lines.join('').replace(/\s+/gu, '')).toBe(text.replace(/\s+/gu, ''));
  });

  it('keeps a short sentence on one line and preserves proper nouns', () => {
    expect(layoutCaptionLines('使用 GPT-4o。', { maxLines: 2, maxColumns: 40 })).toEqual(['使用 GPT-4o。']);
    expect(layoutCaptionLines('复杂概念也可以被看懂。', { maxLines: 2, maxColumns: 12 }))
      .toEqual(['复杂概念也可以被看懂。']);
  });
});
