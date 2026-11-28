import { describe, expect, it } from 'vitest';

import { createDefaultStyleExpander } from '../src/algorithms.js';
import {
  DEFAULT_MOTION_ACCESSIBILITY,
  createPopInPreset,
  createSlideInPreset,
} from '../src/solver/motion/transform.js';
import { createPulsePreset } from '../src/solver/motion/emphasis.js';

const styleOutcome = createDefaultStyleExpander()({
  styleRef: { name: 'default', version: '1' },
  motionMood: 'normal',
});
if (!styleOutcome.ok) throw new Error('default style failed to expand');
const style = styleOutcome.value;
const frameRate = { numerator: 30, denominator: 1 };
const reducePolicy = {
  maxFlashPulses: 2,
  minPulseFrames: 6,
  maxScale: 1.1,
  reducedMotion: 'reduce' as const,
};

describe('motion accessibility policy', () => {
  it('publishes conservative defaults', () => {
    expect(DEFAULT_MOTION_ACCESSIBILITY).toEqual({
      maxFlashPulses: 2,
      minPulseFrames: 3,
      maxScale: 1.25,
      reducedMotion: 'allow',
    });
  });

  it('degrades pop and slide to a pure fade under reduced motion', () => {
    for (const preset of [createPopInPreset(reducePolicy), createSlideInPreset(reducePolicy)]) {
      const result = preset.compile({
        target: 'panel',
        window: { start: 0, end: 30 },
        frameRate,
        style,
      });
      expect(result.ok).toBe(true);
      if (!result.ok) continue;
      expect(result.value.tracks.map((track) => track.target)).toEqual(['panel.opacity']);
    }
  });

  it('turns pulse into a still state under reduced motion', () => {
    const result = createPulsePreset(reducePolicy).compile({
      target: 'panel',
      window: { start: 0, end: 30 },
      frameRate,
      style,
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.value.tracks).toHaveLength(1);
    expect(result.value.tracks[0]?.keys.every((key) => key.value === 1)).toBe(true);
  });

  it('enforces the minimum pulse window', () => {
    const result = createPulsePreset({ ...reducePolicy, reducedMotion: 'allow' }).compile({
      target: 'panel',
      window: { start: 0, end: 4 },
      frameRate,
      style,
    });
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('MOTION_WINDOW_TOO_SHORT');
    }
  });

  it('honors a reduced-motion degradation declared by the style', () => {
    const reducedStyle = {
      ...style,
      degradations: [
        { capability: 'affine-transform' as const, strategy: 'static-fallback' as const, detail: 'test degradation' },
      ],
    };
    const slide = createSlideInPreset().compile({
      target: 'panel',
      window: { start: 0, end: 30 },
      frameRate,
      style: reducedStyle,
    });
    expect(slide.ok).toBe(true);
    if (!slide.ok) return;
    expect(slide.value.tracks.map((track) => track.target)).toEqual(['panel.opacity']);

    const pulse = createPulsePreset().compile({
      target: 'panel',
      window: { start: 0, end: 30 },
      frameRate,
      style: reducedStyle,
    });
    expect(pulse.ok).toBe(true);
    if (!pulse.ok) return;
    expect(pulse.value.tracks).toHaveLength(1);
    expect(pulse.value.tracks[0]?.keys.every((key) => key.value === 1)).toBe(true);
  });
});
