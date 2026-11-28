import { describe, expect, it } from 'vitest';

import {
  createDefaultStyleExpander,
  createDrawPreset,
  createFadeInPreset,
  type ExpandedStyle,
} from '../src/algorithms.js';

const FRAME_RATE = { numerator: 30, denominator: 1 };

function defaultStyle(): ExpandedStyle {
  const outcome = createDefaultStyleExpander()({
    styleRef: { name: 'default', version: '1' },
    motionMood: 'normal',
  });
  if (!outcome.ok) throw new Error('default style must expand');
  return outcome.value;
}

const STYLE = defaultStyle();
const FADE = createFadeInPreset();
const DRAW = createDrawPreset();

describe('motion: fade-in@v1', () => {
  it('估计值与风格 pace 一致，并受 intent 上下界约束', () => {
    expect(FADE.estimate({ target: 'a', frameRate: FRAME_RATE, style: STYLE })).toEqual({
      minFrames: 4,
      desiredFrames: 12,
      maxFrames: 42,
    });
    expect(FADE.estimate({ target: 'a', frameRate: FRAME_RATE, style: STYLE, maxFrames: 8 })).toEqual({
      minFrames: 4,
      desiredFrames: 8,
      maxFrames: 8,
    });
  });

  it('编译出 opacity 轨道，关键帧落在窗口边界并显式 hold', () => {
    const outcome = FADE.compile({
      target: 'a',
      window: { start: 10, end: 22 },
      frameRate: FRAME_RATE,
      style: STYLE,
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.tracks).toEqual([{
      target: 'a.opacity',
      keys: [{ frame: 10, value: 0 }, { frame: 22, value: 1 }],
      before: 'hold',
      after: 'hold',
      easing: 'linear',
    }]);
  });

  it('窗口短于最小帧数时报错', () => {
    const outcome = FADE.compile({
      target: 'a',
      window: { start: 0, end: 3 },
      frameRate: FRAME_RATE,
      style: STYLE,
    });
    expect(outcome.ok).toBe(false);
    if (outcome.ok) return;
    expect(outcome.errors[0]?.code).toBe('MOTION_WINDOW_TOO_SHORT');
  });

  it('窗口被压缩时仍成功但留下降级诊断', () => {
    const outcome = FADE.compile({
      target: 'a',
      window: { start: 0, end: 8 },
      frameRate: FRAME_RATE,
      style: STYLE,
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.diagnostics.map((item) => item.code)).toContain('MOTION_COMPRESSED');
    expect(outcome.value.diagnostics[0]?.degraded).toBe(true);
  });
});

describe('motion: draw@v1', () => {
  it('时长由路径长度估计：160px @ 320px/s @ 30fps = 15 帧', () => {
    expect(DRAW.estimate({ target: 'flow', frameRate: FRAME_RATE, style: STYLE, pathLength: 160 })).toEqual({
      minFrames: 4,
      desiredFrames: 15,
      maxFrames: 42,
    });
  });

  it('超长路径被最大帧数截断', () => {
    expect(DRAW.estimate({ target: 'flow', frameRate: FRAME_RATE, style: STYLE, pathLength: 10000 }).desiredFrames).toBe(42);
  });

  it('编译出 progress 轨道并声明手绘描边能力', () => {
    const input = {
      target: 'flow',
      window: { start: 12, end: 27 },
      frameRate: FRAME_RATE,
      style: STYLE,
      pathLength: 160,
    };
    const outcome = DRAW.compile(input);
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.tracks[0]).toEqual({
      target: 'flow.progress',
      keys: [{ frame: 12, value: 0 }, { frame: 27, value: 1 }],
      before: 'hold',
      after: 'hold',
      easing: 'linear',
    });
    expect(DRAW.capabilities(input)).toEqual(['svg-path', 'stroke-draw']);
  });

  it('压缩时保留诊断', () => {
    const outcome = DRAW.compile({
      target: 'flow',
      window: { start: 0, end: 8 },
      frameRate: FRAME_RATE,
      style: STYLE,
      pathLength: 160,
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.diagnostics.map((item) => item.code)).toContain('MOTION_COMPRESSED');
  });
});
