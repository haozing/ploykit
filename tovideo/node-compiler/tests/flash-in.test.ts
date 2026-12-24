import { describe, expect, it } from 'vitest';

import type { MotionFragment } from '../src/contract/motion.js';
import type { ExpandedStyle } from '../src/contract/style.js';
import { createFlashInPreset } from '../src/solver/motion/flash-in.js';

const FRAME_RATE = { numerator: 30, denominator: 1 };
const FLASH = createFlashInPreset();
const TARGET = 'card';

interface FlashOptions {
  pulses?: number;
  peak?: number;
  minPulseFrames?: number;
}

/** Minimal `ExpandedStyle` fixture; only the motion block is relevant here. */
function makeStyle(options: FlashOptions = {}): ExpandedStyle {
  return {
    ref: { name: 'fixture', version: '1' },
    profile: {
      visual: { palette: 'studio', typography: 'sans', stroke: 'clean', texture: 'none' },
      motion: { easing: 'smooth', pace: 'normal', entrance: 'fade', texture: 'stable' },
    },
    tokens: {
      colors: {
        text: '#1f2933',
        stroke: '#52606d',
        accent: '#3e7bfa',
        surface: '#f5f7fa',
        background: '#ffffff',
        muted: '#9aa5b1',
      },
      fonts: {
        sans: 'Inter, system-ui, sans-serif',
        serif: 'Georgia, serif',
        mono: 'ui-monospace, SFMono-Regular, monospace',
        hand: '"Segoe Print", "Comic Sans MS", cursive',
      },
      textStyles: {
        display: { font: 'sans', fontSize: 48, lineHeight: 1.2 },
        title: { font: 'sans', fontSize: 32, lineHeight: 1.3 },
        body: { font: 'sans', fontSize: 24, lineHeight: 1.4 },
        label: { font: 'sans', fontSize: 20, lineHeight: 1.4 },
        caption: { font: 'sans', fontSize: 16, lineHeight: 1.4 },
      },
      layout: {
        blockHeight: 120,
        sizeScale: { small: 0.25, medium: 0.375, large: 0.5 },
      },
    },
    spatial: {
      pathScore: {
        lengthWeight: 1,
        bendPenalty: 24,
        safeMargin: 8,
        minConnectorLength: 2,
      },
      overshoot: 4,
      obstaclePadding: 6,
    },
    motion: {
      fadeFrames: 12,
      drawPixelsPerSecond: 320,
      minFrames: 4,
      maxFrames: 42,
      flash: {
        pulses: options.pulses ?? 2,
        peak: options.peak ?? 1,
        minPulseFrames: options.minPulseFrames ?? 4,
      },
    },
    effects: {},
    capabilities: [],
    degradations: [],
  };
}

function compile(window: { start: number; end: number }, style: ExpandedStyle = makeStyle()) {
  return FLASH.compile({ target: TARGET, window, frameRate: FRAME_RATE, style });
}

function successfulFragment(outcome: ReturnType<typeof compile>): MotionFragment {
  if (!outcome.ok) {
    throw new Error(`expected a compiled fragment, got ${outcome.errors.map((error) => error.code).join(', ')}`);
  }
  return outcome.value;
}

describe('flash-in@v1: estimate', () => {
  it('stays within min/max and grows with the requested pulse count', () => {
    const none = FLASH.estimate({ target: TARGET, frameRate: FRAME_RATE, style: makeStyle({ pulses: 0 }) });
    const two = FLASH.estimate({ target: TARGET, frameRate: FRAME_RATE, style: makeStyle({ pulses: 2 }) });
    const many = FLASH.estimate({ target: TARGET, frameRate: FRAME_RATE, style: makeStyle({ pulses: 10 }) });

    expect(none).toEqual({ minFrames: 4, desiredFrames: 12, maxFrames: 42 });
    expect(two.desiredFrames).toBe(20);
    expect(many.desiredFrames).toBe(42);
    expect(none.desiredFrames).toBeLessThan(two.desiredFrames);
    expect(two.desiredFrames).toBeLessThan(many.desiredFrames);

    for (const extent of [none, two, many]) {
      expect(extent.desiredFrames).toBeGreaterThanOrEqual(extent.minFrames);
      expect(extent.desiredFrames).toBeLessThanOrEqual(extent.maxFrames);
    }
  });

  it('respects the intent frame bounds', () => {
    const extent = FLASH.estimate({
      target: TARGET,
      frameRate: FRAME_RATE,
      style: makeStyle({ pulses: 2 }),
      maxFrames: 8,
    });
    expect(extent).toEqual({ minFrames: 4, desiredFrames: 8, maxFrames: 8 });
  });
});

describe('flash-in@v1: compile', () => {
  it('emits two visible rises (the last held to the end) over [0, 90)', () => {
    const fragment = successfulFragment(compile({ start: 0, end: 90 }));

    expect(fragment.diagnostics).toEqual([]);
    expect(fragment.tracks).toEqual([{
      target: `${TARGET}.opacity`,
      keys: [
        { frame: 0, value: 0 },
        { frame: 23, value: 1 },
        { frame: 45, value: 0 },
        { frame: 68, value: 1 },
        { frame: 90, value: 1 },
      ],
      before: 'hold',
      after: 'hold',
      easing: 'linear',
    }]);
  });

  it('keeps keys strictly ascending and is deterministic across calls', () => {
    const first = successfulFragment(compile({ start: 10, end: 100 }));
    const second = successfulFragment(compile({ start: 10, end: 100 }));
    expect(second).toEqual(first);

    const keys = first.tracks[0]?.keys ?? [];
    expect(keys.length).toBeGreaterThan(2);
    for (let index = 1; index < keys.length; index += 1) {
      const previous = keys[index - 1];
      const current = keys[index];
      if (previous === undefined || current === undefined) throw new Error('unexpected sparse keys');
      expect(current.frame).toBeGreaterThan(previous.frame);
    }
    expect(keys[0]).toEqual({ frame: 10, value: 0 });
    expect(keys[keys.length - 1]).toEqual({ frame: 100, value: 1 });
  });

  it('reduces pulses for a short window and still ends visible', () => {
    const fragment = successfulFragment(compile({ start: 0, end: 6 }));
    const track = fragment.tracks[0];
    expect(track?.after).toBe('hold');
    expect(track?.keys).toEqual([{ frame: 0, value: 0 }, { frame: 3, value: 1 }, { frame: 6, value: 1 }]);

    const compressed = fragment.diagnostics.find((item) => item.code === 'MOTION_COMPRESSED');
    expect(compressed).toBeDefined();
    expect(compressed?.severity).toBe('warning');
    expect(compressed?.degraded).toBe(true);
    expect(compressed?.ref).toBe(TARGET);
    expect(compressed?.path).toBe(`$.motion.tracks.${TARGET}`);
    expect(compressed?.detail).toContain('emitted 1');
  });

  it('rejects a window shorter than the style minimum', () => {
    const outcome = compile({ start: 0, end: 3 });
    expect(outcome.ok).toBe(false);
    if (outcome.ok) return;
    expect(outcome.errors).toHaveLength(1);
    expect(outcome.errors[0]).toMatchObject({
      code: 'MOTION_WINDOW_TOO_SHORT',
      phase: 'motion',
      severity: 'error',
      path: `$.motion.tracks.${TARGET}`,
      ref: TARGET,
    });
  });

  it('keeps visible rises at or below three per second in every 1s window', () => {
    const style = makeStyle({ pulses: 10, peak: 0.4 });
    const fragment = successfulFragment(compile({ start: 0, end: 90 }, style));
    const keys = fragment.tracks[0]?.keys ?? [];
    const rising = keys.filter((key, index) => index > 0 && key.value > (keys[index - 1]?.value ?? key.value));

    expect(rising.length).toBe(9);
    expect(rising.length).toBeLessThan(10);
    expect(rising.length).toBeLessThanOrEqual(9);
    expect(keys[keys.length - 1]).toEqual({ frame: 90, value: 1 });
    expect(fragment.diagnostics.map((item) => item.code)).toContain('MOTION_COMPRESSED');
    // Every rising edge is at least ceil(fps / 3) frames after the previous one,
    // so any half-open 1s window (30 frames at 30fps) contains at most 3.
    for (let index = 1; index < rising.length; index += 1) {
      expect((rising[index]?.frame ?? 0) - (rising[index - 1]?.frame ?? 0)).toBeGreaterThanOrEqual(10);
    }
    for (let windowStart = 0; windowStart <= 60; windowStart += 1) {
      const inWindow = rising.filter(
        (key) => key.frame >= windowStart && key.frame < windowStart + 30,
      );
      expect(inWindow.length).toBeLessThanOrEqual(3);
    }

    // A 1s window at the ceiling likewise emits at most three rising edges.
    const oneSecond = successfulFragment(compile({ start: 0, end: 30 }, style));
    const oneSecondKeys = oneSecond.tracks[0]?.keys ?? [];
    const oneSecondRises = oneSecondKeys.filter(
      (key, index) => index > 0 && key.value > (oneSecondKeys[index - 1]?.value ?? key.value),
    );
    expect(oneSecondRises.length).toBeLessThanOrEqual(3);
    expect(oneSecondKeys[oneSecondKeys.length - 1]).toEqual({ frame: 30, value: 1 });
  });
});
