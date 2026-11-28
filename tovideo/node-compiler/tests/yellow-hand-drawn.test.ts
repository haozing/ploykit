import { describe, expect, it } from 'vitest';

import type { Outcome } from '../src/contract/diagnostics.js';
import type { ExpandedStyle, MotionMood, StyleRef } from '../src/contract/style.js';
import { createHandDrawnStyleExpander } from '../src/solver/style/hand-drawn.js';
import { createYellowHandDrawnStyleExpander } from '../src/solver/style/yellow-hand-drawn.js';

const YELLOW_REF: StyleRef = { name: 'yellow-hand-drawn', version: 'v1' };

function unwrap(result: Outcome<ExpandedStyle>): ExpandedStyle {
  if (!result.ok) {
    throw new Error(`expected ok, got ${result.errors.map((error) => error.code).join(', ')}`);
  }
  return result.value;
}

function expandYellow(motionMood: MotionMood = 'normal', styleRef: StyleRef = YELLOW_REF): ExpandedStyle {
  return unwrap(createYellowHandDrawnStyleExpander()({ styleRef, motionMood }));
}

function expandHandDrawn(motionMood: MotionMood = 'normal'): ExpandedStyle {
  return unwrap(createHandDrawnStyleExpander()({
    styleRef: { name: 'hand-drawn', version: 'v1' },
    motionMood,
  }));
}

describe('style: yellow-hand-drawn@v1', () => {
  it('回显输入 ref（不硬编码版本）并展开视觉/动效 profile', () => {
    const style = expandYellow('normal', { name: 'yellow-hand-drawn', version: 'v7' });

    expect(style.ref).toEqual({ name: 'yellow-hand-drawn', version: 'v7' });
    expect(style.profile).toEqual({
      visual: { palette: 'yellow-ink', typography: 'hand', stroke: 'rough', texture: 'paper' },
      motion: { easing: 'smooth', pace: 'normal', entrance: 'draw', texture: 'line-boil' },
    });
  });

  it('使用精确的黄色调色板与手写字体，sizeScale 保持 small < medium < large', () => {
    const style = expandYellow();

    expect(style.tokens.colors).toEqual({
      text: '#2b2b18',
      stroke: '#3f3a16',
      accent: '#f2b705',
      surface: '#fff7cc',
      background: '#fffdf0',
      muted: '#8a7f4d',
    });
    expect(style.tokens.fonts).toEqual({
      sans: 'Inter, system-ui, sans-serif',
      serif: 'Georgia, serif',
      mono: 'ui-monospace, SFMono-Regular, monospace',
      hand: '"Segoe Print", "Comic Sans MS", cursive',
    });
    for (const role of Object.values(style.tokens.textStyles)) {
      expect(role.font).toBe('hand');
    }

    const { small, medium, large } = style.tokens.layout.sizeScale;
    expect(small).toBeLessThan(medium);
    expect(medium).toBeLessThan(large);
    expect(style.tokens.layout.blockHeight).toBe(120);
  });

  it('展开粗糙路径/line boil 参数、能力声明与 line-boil 降级策略', () => {
    const style = expandYellow();

    expect(style.spatial).toEqual({
      pathScore: {
        lengthWeight: 1,
        bendPenalty: 22,
        safeMargin: 12,
        minConnectorLength: 2,
      },
      overshoot: 8,
      obstaclePadding: 12,
    });
    expect(style.effects).toEqual({
      roughPath: { amplitude: 2.8, segments: 10 },
      lineBoil: { algorithm: 'boil-polyline@v1', amplitude: 1.2, cadence: 3 },
    });
    expect(style.capabilities).toEqual(['rough-path', 'stroke-draw', 'line-boil']);

    const lineBoil = style.degradations.find((rule) => rule.capability === 'line-boil');
    expect(lineBoil).toBeDefined();
    if (!lineBoil) return;
    expect(lineBoil.strategy).toBe('static-fallback');
    expect(lineBoil.detail.length).toBeGreaterThan(0);
  });

  it('calm 与 lively 通过 pace 改变 fade/min/max 帧数', () => {
    const calm = expandYellow('calm');
    const lively = expandYellow('lively');

    expect(calm.profile.motion.pace).toBe('calm');
    expect(lively.profile.motion.pace).toBe('lively');

    expect(calm.motion.fadeFrames).toBe(18);
    expect(calm.motion.minFrames).toBe(6);
    expect(calm.motion.maxFrames).toBe(54);
    expect(lively.motion.fadeFrames).toBe(8);
    expect(lively.motion.minFrames).toBe(3);
    expect(lively.motion.maxFrames).toBe(30);

    expect(calm.motion.fadeFrames).toBeGreaterThan(lively.motion.fadeFrames);
    expect(calm.motion.minFrames).toBeGreaterThan(lively.motion.minFrames);
    expect(calm.motion.maxFrames).toBeGreaterThan(lively.motion.maxFrames);
    expect(calm.motion.drawPixelsPerSecond).toBe(192);
    expect(lively.motion.drawPixelsPerSecond).toBe(336);

    expect(calm.motion.flash).toEqual({ pulses: 2, peak: 1, minPulseFrames: 4 });
  });

  it('重复调用产生深度相等的确定结果', () => {
    expect(expandYellow('calm')).toEqual(expandYellow('calm'));
    expect(expandYellow('lively')).toEqual(expandYellow('lively'));
  });

  it('与 hand-drawn 不同：accent 与 background 使用黄色系取值', () => {
    const yellow = expandYellow();
    const handDrawn = expandHandDrawn();

    expect(yellow.tokens.colors.accent).not.toBe(handDrawn.tokens.colors.accent);
    expect(yellow.tokens.colors.background).not.toBe(handDrawn.tokens.colors.background);
    expect(yellow.profile.visual.palette).not.toBe(handDrawn.profile.visual.palette);
  });
});
