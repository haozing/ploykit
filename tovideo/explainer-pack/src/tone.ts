import type { ColorToken } from 'semantic-node-compiler/algorithms';

/**
 * Semantic emphasis knob shared by this pack's graphic definitions.
 *
 * `default` keeps the neutral stroke, `accent` highlights, `muted` recedes.
 * Values stay semantic tokens on purpose: the active style decides the actual
 * colors, so a definition never hardcodes a look.
 */
export const TONES = ['default', 'accent', 'muted'] as const;
export type Tone = (typeof TONES)[number];

export const TONE_STROKE: Record<Tone, ColorToken> = {
  default: 'stroke',
  accent: 'accent',
  muted: 'muted',
};

/**
 * Reads the `tone` input with a per-definition fallback. Definitions pick the
 * fallback that preserves their pre-tone default look.
 */
export function readTone(inputs: Record<string, unknown>, fallback: Tone = 'default'): Tone {
  const value = inputs.tone;
  return typeof value === 'string' && (TONES as readonly string[]).includes(value)
    ? (value as Tone)
    : fallback;
}

/** Shared input-schema fragment so every tone knob declares the same enum. */
export function toneInputProperty(): { type: 'string'; enum: string[] } {
  return { type: 'string', enum: [...TONES] };
}
