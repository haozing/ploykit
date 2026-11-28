import { describe, expect, it } from 'vitest';

import {
  createTimelineDagResolver,
  type InstantIntent,
  type MediaExtentIntent,
  type MotionExtent,
  type TemporalExtent,
  type TimelineEndIntent,
  type WindowIntent,
} from '../src/algorithms.js';

const FRAME_RATE = { numerator: 30, denominator: 1 };

interface ResolveOptions {
  windows?: WindowIntent[];
  instants?: InstantIntent[];
  mediaExtents?: MediaExtentIntent[];
  extents?: Record<string, TemporalExtent>;
  motions?: Record<string, MotionExtent>;
  end?: TimelineEndIntent;
  quantize?: 'round' | 'floor' | 'ceil' | 'error';
}

function resolve(options: ResolveOptions = {}) {
  return createTimelineDagResolver()({
    spec: {
      windows: options.windows ?? [],
      instants: options.instants ?? [],
      extents: options.mediaExtents ?? [],
      ...(options.end !== undefined ? { end: options.end } : {}),
      quantize: options.quantize ?? 'round',
    },
    frameRate: FRAME_RATE,
    extents: options.extents ?? {},
    motions: options.motions ?? {},
  });
}

describe('temporal: timeline-dag@v1', () => {
  it('解析窗口依赖链并默认 frameCount 为最大终点', () => {
    const outcome = resolve({
      windows: [
        { id: 'a', from: 0, for: { frames: 10 } },
        { id: 'b', from: 'a.end', for: { frames: 5 } },
      ],
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.windows.a).toEqual({ start: 0, end: 10 });
    expect(outcome.value.windows.b).toEqual({ start: 10, end: 15 });
    expect(outcome.value.frameCount).toBe(15);
  });

  it('until + for 反推起点', () => {
    const outcome = resolve({ windows: [{ id: 'w', until: 20, for: { frames: 5 } }] });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.windows.w).toEqual({ start: 15, end: 20 });
  });

  it('from + until 与 from + for 都成立', () => {
    const outcome = resolve({
      windows: [
        { id: 'a', from: 5, until: 10 },
        { id: 'b', from: 10, for: { frames: 3 } },
      ],
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.windows.a).toEqual({ start: 5, end: 10 });
    expect(outcome.value.windows.b).toEqual({ start: 10, end: 13 });
  });

  it('秒按 round/floor/ceil/error 量化到整数帧', () => {
    const round = resolve({ windows: [{ id: 'w', from: 0, for: { seconds: { numerator: 1, denominator: 7 } } }] });
    expect(round.ok && round.value.windows.w).toEqual({ start: 0, end: 4 });

    const floor = resolve({ windows: [{ id: 'w', from: 0, for: { seconds: { numerator: 1, denominator: 7 } } }], quantize: 'floor' });
    expect(floor.ok && floor.value.windows.w).toEqual({ start: 0, end: 4 });

    const ceil = resolve({ windows: [{ id: 'w', from: 0, for: { seconds: { numerator: 1, denominator: 7 } } }], quantize: 'ceil' });
    expect(ceil.ok && ceil.value.windows.w).toEqual({ start: 0, end: 5 });

    const error = resolve({ windows: [{ id: 'w', from: 0, for: { seconds: { numerator: 1, denominator: 7 } } }], quantize: 'error' });
    expect(error.ok).toBe(false);
    if (error.ok) return;
    expect(error.errors[0]?.code).toBe('NON_EXACT_FRAME_DURATION');

    const exact = resolve({ windows: [{ id: 'w', from: 0, for: { seconds: { numerator: 1, denominator: 3 } } }], quantize: 'error' });
    expect(exact.ok && exact.value.windows.w).toEqual({ start: 0, end: 10 });
  });

  it('检测时间依赖环', () => {
    const outcome = resolve({
      windows: [
        { id: 'a', from: 'b.end', for: { frames: 1 } },
        { id: 'b', from: 'a.end', for: { frames: 1 } },
      ],
    });
    expect(outcome.ok).toBe(false);
    if (outcome.ok) return;
    expect(outcome.errors[0]?.code).toBe('TEMPORAL_CYCLE');
  });

  it('未知引用与空窗口返回明确错误', () => {
    const unknown = resolve({ windows: [{ id: 'w', from: 'ghost.end', for: { frames: 1 } }] });
    expect(unknown.ok).toBe(false);
    if (!unknown.ok) expect(unknown.errors[0]?.code).toBe('UNKNOWN_REFERENCE');

    const empty = resolve({ windows: [{ id: 'w', from: 5, for: { frames: 0 } }] });
    expect(empty.ok).toBe(false);
    if (!empty.ok) expect(empty.errors[0]?.code).toBe('EMPTY_WINDOW');
  });

  it('end 支持 latest/earliest 与显式帧', () => {
    const latest = resolve({
      windows: [
        { id: 'a', from: 0, for: { frames: 10 } },
        { id: 'b', from: 0, for: { frames: 20 } },
      ],
      end: { op: 'latest', refs: ['a.end', 'b.end'] },
    });
    expect(latest.ok && latest.value.frameCount).toBe(20);

    const earliest = resolve({
      windows: [{ id: 'w', from: { op: 'earliest', refs: [5, 10] }, for: { frames: 2 } }],
    });
    expect(earliest.ok && earliest.value.windows.w).toEqual({ start: 5, end: 7 });

    const explicit = resolve({ windows: [{ id: 'a', from: 0, for: { frames: 10 } }], end: 90 });
    expect(explicit.ok && explicit.value.frameCount).toBe(90);
  });

  it('发布全部命名窗口，即使它们与 end 无关', () => {
    const outcome = resolve({
      windows: [
        { id: 'used', from: 0, for: { frames: 10 } },
        { id: 'unused', from: 2, for: { frames: 2 } },
      ],
      end: 10,
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(Object.keys(outcome.value.windows).sort()).toEqual(['unused', 'used']);
    expect(outcome.value.windows.unused).toEqual({ start: 2, end: 4 });
  });

  it('extent 与 motion 可以作为窗口时长', () => {
    const outcome = resolve({
      windows: [
        { id: 'media', from: 0, for: { extent: 'voice.extent' } },
        { id: 'motion-window', from: 'media.end', for: { motion: 'draw' } },
      ],
      extents: { 'voice.extent': { frames: 48 } },
      motions: { draw: { minFrames: 4, desiredFrames: 12, maxFrames: 42 } },
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.windows.media).toEqual({ start: 0, end: 48 });
    expect(outcome.value.windows['motion-window']).toEqual({ start: 48, end: 60 });
  });

  it('instant 支持 base + offsetFrames 与 latest', () => {
    const outcome = resolve({
      windows: [{ id: 'voice', from: 0, for: { frames: 96 } }],
      instants: [
        { id: 'claim', at: { base: 'voice.end', offsetFrames: -12 } },
        { id: 'summary', at: { op: 'latest', refs: ['claim', 'voice.start'] } },
      ],
      end: 96,
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.instants.claim).toBe(84);
    expect(outcome.value.instants.summary).toBe(84);
  });

  it('拒绝超出时间线的窗口', () => {
    const outcome = resolve({ windows: [{ id: 'w', from: 0, for: { frames: 20 } }], end: 10 });
    expect(outcome.ok).toBe(false);
    if (outcome.ok) return;
    expect(outcome.errors[0]?.code).toBe('INSTANT_OUT_OF_RANGE');
  });
});
