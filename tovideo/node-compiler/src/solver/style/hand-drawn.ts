import type { ExpandedStyle } from '../../contract/style.js';
import { LINE_BOIL_ALGORITHM } from '../../contract/vocabulary.js';
import type { StyleExpander } from '../../registry/contracts.js';
import { paceFor } from './pace.js';

/**
 * `hand-drawn@v1`: ink on paper, rough polylines and optional line boil.
 *
 * Three things stay separate (concept doc §5.3):
 * - static hand-drawn look: tokens + rough geometry baked by the solver;
 * - entrance style: draw / stroke order, chosen by motion presets;
 * - dynamic texture: line boil, declared as a backend capability.
 */
function handDrawnExpander(handFont: string): StyleExpander {
  return ({ styleRef, motionMood }) => {
    const pace = paceFor(motionMood);
    const value: ExpandedStyle = {
      ref: { name: styleRef.name, version: styleRef.version },
      profile: {
        visual: { palette: 'ink', typography: 'hand', stroke: 'rough', texture: 'paper' },
        motion: { easing: 'smooth', pace: motionMood, entrance: 'draw', texture: 'line-boil' },
      },
      tokens: {
        colors: {
          text: '#1f1f1f',
          stroke: '#1f1f1f',
          accent: '#e8590c',
          surface: '#fffdf5',
          background: '#fffdf5',
          muted: '#6b6b6b',
        },
        fonts: {
          sans: 'Inter, system-ui, sans-serif',
          serif: 'Georgia, serif',
          mono: 'ui-monospace, SFMono-Regular, monospace',
          hand: handFont,
        },
        textStyles: {
          display: { font: 'hand', fontSize: 52, lineHeight: 1.2 },
          title: { font: 'hand', fontSize: 34, lineHeight: 1.3 },
          body: { font: 'hand', fontSize: 26, lineHeight: 1.45 },
          label: { font: 'hand', fontSize: 22, lineHeight: 1.4 },
          caption: { font: 'hand', fontSize: 18, lineHeight: 1.4 },
        },
        layout: {
          blockHeight: 120,
          sizeScale: { small: 0.25, medium: 0.375, large: 0.5 },
        },
        spacing: { tight: 12, normal: 20, loose: 40 },
        radius: { none: 0, card: 16, pill: 999 },
        strokeWidth: { hairline: 1.5, regular: 3, bold: 6 },
      },
      spatial: {
        pathScore: {
          lengthWeight: 1,
          bendPenalty: 22,
          safeMargin: 10,
          minConnectorLength: 2,
        },
        overshoot: 8,
        obstaclePadding: 10,
      },
      motion: {
        fadeFrames: pace.fadeFrames,
        // Hand-drawn strokes read slower than clean vector lines.
        drawPixelsPerSecond: Math.round(pace.drawPixelsPerSecond * 0.8),
        minFrames: pace.minFrames,
        maxFrames: pace.maxFrames,
        flash: { pulses: 1, peak: 0.9, minPulseFrames: 4 },
      },
      effects: {
        roughPath: { amplitude: 2.5, segments: 10 },
        lineBoil: { algorithm: LINE_BOIL_ALGORITHM, amplitude: 1.2, cadence: 3 },
      },
      capabilities: ['rough-path', 'stroke-draw', 'line-boil'],
      degradations: [{
        capability: 'line-boil',
        strategy: 'static-fallback',
        detail: 'Without line-boil the backend keeps the static rough path, which is still deterministic.',
      }],
    };
    return { ok: true, value, diagnostics: [] };
  };
}

/** `hand-drawn@v1`: the original Latin-led sketch style. */
export function createHandDrawnStyleExpander(): StyleExpander {
  return handDrawnExpander('"Segoe Print", "Comic Sans MS", cursive');
}

/**
 * `hand-drawn-zh@v1`: same ink/paper/rough-path system, but the handwriting
 * stack starts with Chinese kai fonts so CJK copy actually reads handwritten.
 * Additive: `hand-drawn@v1` keeps its original bytes.
 */
export function createHandDrawnZhStyleExpander(): StyleExpander {
  return handDrawnExpander('"KaiTi", "楷体", "STKaiti", "Segoe Print", "Comic Sans MS", cursive');
}
