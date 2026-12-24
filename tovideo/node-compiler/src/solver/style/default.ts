import type { ExpandedStyle, MotionMood } from '../../contract/style.js';
import type { StyleExpander } from '../../registry/contracts.js';
import { paceFor } from './pace.js';

/**
 * `default@v1`: clean studio tokens. Style expands before measurement because
 * typography defaults and spatial policy are solve inputs, not render skins.
 */
export function createDefaultStyleExpander(): StyleExpander {
  return ({ styleRef, motionMood }) => {
    const pace = paceFor(motionMood);
    const value: ExpandedStyle = {
      ref: { name: styleRef.name, version: styleRef.version },
      profile: {
        visual: { palette: 'studio', typography: 'sans', stroke: 'clean', texture: 'none' },
        motion: { easing: 'smooth', pace: motionMood, entrance: 'fade', texture: 'stable' },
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
        spacing: { tight: 8, normal: 16, loose: 32 },
        radius: { none: 0, card: 12, pill: 999 },
        strokeWidth: { hairline: 1, regular: 2, bold: 4 },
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
        fadeFrames: pace.fadeFrames,
        drawPixelsPerSecond: pace.drawPixelsPerSecond,
        minFrames: pace.minFrames,
        maxFrames: pace.maxFrames,
        flash: { pulses: 2, peak: 1, minPulseFrames: 4 },
      },
      effects: {},
      capabilities: [],
      degradations: [],
    };
    return { ok: true, value, diagnostics: [] };
  };
}

/** Kept for callers that want the raw pace table without a style ref. */
export function defaultPace(mood: MotionMood) {
  return paceFor(mood);
}
