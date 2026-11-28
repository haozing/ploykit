import type { ExpandedStyle } from '../../contract/style.js';
import { LINE_BOIL_ALGORITHM } from '../../contract/vocabulary.js';
import type { StyleExpander } from '../../registry/contracts.js';
import { paceFor } from './pace.js';

/**
 * `yellow-hand-drawn@v1`: warm yellow ink on cream paper.
 *
 * Mirrors the hand-drawn structure: rough geometry and stroke order are solve
 * inputs, while line boil stays a declared backend capability so the same
 * style degrades deterministically on simpler backends.
 */
export function createYellowHandDrawnStyleExpander(): StyleExpander {
  return ({ styleRef, motionMood }) => {
    const pace = paceFor(motionMood);
    const value: ExpandedStyle = {
      ref: { name: styleRef.name, version: styleRef.version },
      profile: {
        visual: { palette: 'yellow-ink', typography: 'hand', stroke: 'rough', texture: 'paper' },
        motion: { easing: 'smooth', pace: motionMood, entrance: 'draw', texture: 'line-boil' },
      },
      tokens: {
        colors: {
          text: '#2b2b18',
          stroke: '#3f3a16',
          accent: '#f2b705',
          surface: '#fff7cc',
          background: '#fffdf0',
          muted: '#8a7f4d',
        },
        fonts: {
          sans: 'Inter, system-ui, sans-serif',
          serif: 'Georgia, serif',
          mono: 'ui-monospace, SFMono-Regular, monospace',
          hand: '"Segoe Print", "Comic Sans MS", cursive',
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
          safeMargin: 12,
          minConnectorLength: 2,
        },
        overshoot: 8,
        obstaclePadding: 12,
      },
      motion: {
        fadeFrames: pace.fadeFrames,
        // Hand-drawn strokes read slower than clean vector lines.
        drawPixelsPerSecond: Math.round(pace.drawPixelsPerSecond * 0.8),
        minFrames: pace.minFrames,
        maxFrames: pace.maxFrames,
        flash: { pulses: 2, peak: 1, minPulseFrames: 4 },
      },
      effects: {
        roughPath: { amplitude: 2.8, segments: 10 },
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
