import { describe, expect, it } from 'vitest';

import { createDefaultStyleExpander } from '../src/algorithms.js';
import { sampleMotionPlan } from '../src/index.js';
import { createFadeOutPreset, createPopInPreset, createSlideInPreset, createZoomToPreset } from '../src/solver/motion/transform.js';
import { createPulsePreset, createTypewriterPreset, createWordRevealPreset } from '../src/solver/motion/emphasis.js';

const styleOutcome = createDefaultStyleExpander()({
  styleRef: { name: 'default', version: '1' },
  motionMood: 'normal',
});
if (!styleOutcome.ok) throw new Error('default style failed to expand');
const style = styleOutcome.value;
const frameRate = { numerator: 30, denominator: 1 };

function compile(preset: ReturnType<typeof createPopInPreset>, window = { start: 0, end: 30 }) {
  const result = preset.compile({ target: 'panel', window, frameRate, style });
  if (!result.ok) throw new Error(result.errors.map((item) => item.code).join(', '));
  return result.value;
}

describe('explainer motion presets', () => {
  it('fade-out ends invisible', () => {
    const fragment = compile(createFadeOutPreset());
    const plan = { frameCount: 30, tracks: fragment.tracks };
    expect(sampleMotionPlan(plan, 'panel', 0).opacity).toBe(1);
    expect(sampleMotionPlan(plan, 'panel', 30).opacity).toBe(0);
  });

  it('slide-in returns to the static frame at the end', () => {
    const fragment = compile(createSlideInPreset());
    const sample = sampleMotionPlan({ frameCount: 30, tracks: fragment.tracks }, 'panel', 30);
    expect(sample.translateX).toBe(0);
    expect(sample.opacity).toBe(1);
  });

  it('pop-in ends at the rest pose and never exceeds the policy scale', () => {
    const fragment = compile(createPopInPreset());
    const plan = { frameCount: 30, tracks: fragment.tracks };
    const peak = Math.max(...[0, 15, 30].map((frame) => sampleMotionPlan(plan, 'panel', frame).scaleX));
    expect(peak).toBeLessThanOrEqual(1.25);
    expect(sampleMotionPlan(plan, 'panel', 30).scaleX).toBe(1);
    expect(sampleMotionPlan(plan, 'panel', 30).scaleY).toBe(1);
  });

  it('typewriter and word-reveal drive a monotonic opacity from 0 to 1', () => {
    for (const preset of [createTypewriterPreset(), createWordRevealPreset()]) {
      const fragment = compile(preset);
      const plan = { frameCount: 30, tracks: fragment.tracks };
      expect(fragment.tracks.map((track) => track.target)).toEqual(['panel.opacity']);
      const values = [0, 10, 20, 30].map((frame) => sampleMotionPlan(plan, 'panel', frame).opacity);
      expect(values).toEqual([0, 1 / 3, 2 / 3, 1]);
    }
  });

  it('pulse returns to the original scale', () => {
    const fragment = compile(createPulsePreset());
    const plan = { frameCount: 30, tracks: fragment.tracks };
    expect(sampleMotionPlan(plan, 'panel', 0).scaleX).toBe(1);
    expect(sampleMotionPlan(plan, 'panel', 15).scaleX).toBeGreaterThan(1);
    expect(sampleMotionPlan(plan, 'panel', 30).scaleX).toBe(1);
  });

  it('zoom-to respects a reduced maxScale policy', () => {
    const fragment = compile(createZoomToPreset({
      maxFlashPulses: 2,
      minPulseFrames: 3,
      maxScale: 1.05,
      reducedMotion: 'allow',
    }));
    const plan = { frameCount: 30, tracks: fragment.tracks };
    expect(sampleMotionPlan(plan, 'panel', 30).scaleX).toBe(1.05);
  });

  it('reports a too-short window instead of silently speeding up', () => {
    const result = createPopInPreset().compile({
      target: 'panel',
      window: { start: 0, end: 2 },
      frameRate,
      style,
    });
    expect(result.ok).toBe(false);
    if (!result.ok) {
      expect(result.errors.map((item) => item.code)).toContain('MOTION_WINDOW_TOO_SHORT');
    }
  });
});
