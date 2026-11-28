import type { ColorToken, HexColor } from '../../contract/style.js';
import type { StyleExpander } from '../../registry/contracts.js';
import { contrast, expandStyleRecipe, StyleRecipeError } from './recipe.js';
import type { StyleRecipe } from './recipe.js';

/**
 * Designer style entry: a small, closed knob set over the recipe pipeline.
 *
 * Knobs are captured at creation time and validated by a pre-expansion, so an
 * invalid palette fails before any compile. Derivations are deterministic
 * integer blends, which keeps the expanded style replayable. Arbitrary CSS
 * never enters: every color must be a strict `#rrggbb` literal.
 */

export interface DesignerStyleColors {
  background: HexColor;
  accent: HexColor;
  text: HexColor;
  /** Derived from background/text when omitted. */
  surface?: HexColor;
  /** Derived from text/background when omitted. */
  stroke?: HexColor;
  /** Derived from text/background when omitted. */
  muted?: HexColor;
}

export type DesignerTreatment = 'clean' | 'rough' | 'marker';
export type DesignerTypography = 'sans' | 'serif' | 'hand' | 'brand';

export interface DesignerStyleParams {
  colors: DesignerStyleColors;
  treatment?: DesignerTreatment;
  typography?: DesignerTypography;
  accessibility?: {
    highContrast?: boolean;
    reducedMotion?: 'allow' | 'reduce';
  };
}

const HEX_PATTERN = /^#[0-9a-fA-F]{6}$/;
const DESIGNER_TREATMENTS: readonly DesignerTreatment[] = ['clean', 'rough', 'marker'];
const DESIGNER_TYPOGRAPHY: readonly DesignerTypography[] = ['sans', 'serif', 'hand', 'brand'];
const DESIGNER_REDUCED_MOTION: readonly ('allow' | 'reduce')[] = ['allow', 'reduce'];

/** Motion mood is intent/host-owned; a designer style never pins the pace. */
const RECIPE_MOTION_MOOD: 'normal' = 'normal';

/** Accent must stay distinguishable from the background, below AA text bar. */
const ACCENT_CONTRAST_MINIMUM = 3;

/** Mix ratios for derived tokens, as the fraction of the second color. */
const SURFACE_MIX = 0.06; // background pulled 6% toward text
const STROKE_MIX = 0.3; // text pulled 30% toward background
const MUTED_MIX = 0.55; // text pulled 55% toward background

function assertEnum<T extends string>(value: string, allowed: readonly T[], field: string): T {
  if (!(allowed as readonly string[]).includes(value)) {
    throw new StyleRecipeError(
      'DESIGNER_STYLE_INVALID',
      `${field} must be one of ${allowed.join(', ')}, got "${value}".`,
    );
  }
  return value as T;
}

function assertHex(value: HexColor, field: string): void {
  if (!HEX_PATTERN.test(value)) {
    throw new StyleRecipeError(
      'DESIGNER_STYLE_INVALID',
      `colors.${field} must be a #rrggbb literal, got "${value}".`,
    );
  }
}

function hexChannels(value: HexColor): [number, number, number] {
  const digits = value.slice(1);
  return [
    Number.parseInt(digits.slice(0, 2), 16),
    Number.parseInt(digits.slice(2, 4), 16),
    Number.parseInt(digits.slice(4, 6), 16),
  ];
}

/** Deterministic linear blend in 8-bit sRGB with round-half-up. */
function mix(left: HexColor, right: HexColor, amount: number): HexColor {
  const [leftRed, leftGreen, leftBlue] = hexChannels(left);
  const [rightRed, rightGreen, rightBlue] = hexChannels(right);
  const blend = (a: number, b: number) => Math.round(a * (1 - amount) + b * amount);
  const blended = [blend(leftRed, rightRed), blend(leftGreen, rightGreen), blend(leftBlue, rightBlue)];
  return `#${blended.map((channel) => channel.toString(16).padStart(2, '0')).join('')}`;
}

function resolveDesignerColors(colors: DesignerStyleColors): Record<ColorToken, HexColor> {
  for (const field of ['background', 'accent', 'text'] as const) {
    const value = colors[field];
    if (value === undefined) {
      throw new StyleRecipeError('DESIGNER_STYLE_INVALID', `colors.${field} is required.`);
    }
    assertHex(value, field);
  }
  for (const field of ['surface', 'stroke', 'muted'] as const) {
    const value = colors[field];
    if (value !== undefined) assertHex(value, field);
  }
  return {
    background: colors.background,
    accent: colors.accent,
    text: colors.text,
    surface: colors.surface ?? mix(colors.background, colors.text, SURFACE_MIX),
    stroke: colors.stroke ?? mix(colors.text, colors.background, STROKE_MIX),
    muted: colors.muted ?? mix(colors.text, colors.background, MUTED_MIX),
  };
}

export function createDesignerStyleExpander(params: DesignerStyleParams): StyleExpander {
  const colors = resolveDesignerColors(params.colors);
  const treatment = params.treatment === undefined
    ? 'clean'
    : assertEnum(params.treatment, DESIGNER_TREATMENTS, 'treatment');
  const typography = params.typography === undefined
    ? 'sans'
    : assertEnum(params.typography, DESIGNER_TYPOGRAPHY, 'typography');
  const reducedMotion = params.accessibility?.reducedMotion === undefined
    ? 'allow'
    : assertEnum(params.accessibility.reducedMotion, DESIGNER_REDUCED_MOTION, 'accessibility.reducedMotion');
  const recipe: StyleRecipe = {
    palette: 'brand',
    treatment,
    typography,
    accessibility: {
      highContrast: params.accessibility?.highContrast ?? false,
      reducedMotion,
    },
  };

  // Pre-expand once: an invalid palette fails at creation, not at compile.
  expandStyleRecipe(recipe, { colors }, RECIPE_MOTION_MOOD);
  if (contrast(colors.accent, colors.background) < ACCENT_CONTRAST_MINIMUM) {
    throw new StyleRecipeError(
      'STYLE_ACCENT_CONTRAST_INSUFFICIENT',
      `Designer accent ${colors.accent} has less than ${ACCENT_CONTRAST_MINIMUM}:1 contrast against background ${colors.background}.`,
    );
  }

  return ({ styleRef, motionMood }) => {
    const value = expandStyleRecipe(recipe, { colors }, motionMood);
    return { ok: true, value: { ...value, ref: { ...styleRef } }, diagnostics: [] };
  };
}
