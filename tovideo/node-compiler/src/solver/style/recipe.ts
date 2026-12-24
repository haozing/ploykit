import type {
  ExpandedStyle,
  HexColor,
  MotionMood,
  StyleTokens,
  TextStyleRole,
} from '../../contract/style.js';
import { createDefaultStyleExpander } from './default.js';

export interface StyleRecipe {
  palette: 'studio' | 'yellow' | 'dark' | 'blueprint' | 'brand';
  treatment: 'clean' | 'rough' | 'sketch' | 'marker';
  typography: 'sans' | 'serif' | 'hand' | 'brand';
  /**
   * Optional surface texture. When omitted the historical palette rule holds:
   * `yellow` expands to `paper`, every other palette to `none`.
   */
  texture?: 'none' | 'paper' | 'grain';
  accessibility: { highContrast: boolean; reducedMotion: 'allow' | 'reduce' };
}

export class StyleRecipeError extends Error {
  override readonly name = 'StyleRecipeError';
  readonly code: string;

  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

const PALETTES: Record<Exclude<StyleRecipe['palette'], 'brand'>, Record<string, HexColor>> = {
  studio: {
    text: '#1f2933', stroke: '#52606d', accent: '#3e7bfa',
    surface: '#f5f7fa', background: '#ffffff', muted: '#9aa5b1',
  },
  yellow: {
    text: '#1f2933', stroke: '#92400e', accent: '#d97706',
    surface: '#fffbeb', background: '#fef3c7', muted: '#b45309',
  },
  dark: {
    text: '#f8fafc', stroke: '#64748b', accent: '#38bdf8',
    surface: '#1e293b', background: '#0f172a', muted: '#94a3b8',
  },
  blueprint: {
    text: '#e0f2fe', stroke: '#7dd3fc', accent: '#38bdf8',
    surface: '#12304a', background: '#0b1f33', muted: '#94a3b8',
  },
};

const HEX_COLOR_PATTERN = /^#[0-9a-fA-F]{6}$/u;

function channel(value: number): number {
  const normalized = value / 255;
  return normalized <= 0.03928 ? normalized / 12.92 : ((normalized + 0.055) / 1.055) ** 2.4;
}

function luminance(hex: HexColor): number {
  const value = hex.replace('#', '');
  const red = Number.parseInt(value.slice(0, 2), 16);
  const green = Number.parseInt(value.slice(2, 4), 16);
  const blue = Number.parseInt(value.slice(4, 6), 16);
  return 0.2126 * channel(red) + 0.7152 * channel(green) + 0.0722 * channel(blue);
}

/** WCAG relative-luminance contrast ratio between two hex colors. */
export function contrast(left: HexColor, right: HexColor): number {
  const a = luminance(left);
  const b = luminance(right);
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

function typographyFont(
  typography: StyleRecipe['typography'],
  fallback: TextStyleRole['font'],
): TextStyleRole['font'] {
  if (typography === 'serif') return 'serif';
  if (typography === 'hand') return 'hand';
  if (typography === 'brand') return 'sans';
  return fallback;
}

/**
 * Expands a purely data recipe into the full solve input. Colours, fonts,
 * spacing and motion policy are data; only rough path / line boil effects call
 * code. Brand colours below WCAG AA are a hard recipe error.
 *
 * The motion mood is an explicit argument, never baked into the recipe: it is
 * resolved from the intent (or the host's compiler default) and must win over
 * any recipe-level default, so a recipe cannot silently pin the pace.
 */
export function expandStyleRecipe(
  recipe: StyleRecipe,
  brandTokens?: Partial<StyleTokens>,
  motionMood: MotionMood = 'normal',
): ExpandedStyle {
  const expander = createDefaultStyleExpander();
  const base = expander({
    styleRef: { name: 'recipe', version: '1' },
    motionMood,
  });
  if (!base.ok) throw new StyleRecipeError('STYLE_RECIPE_INVALID', 'Default style failed to expand.');

  const palette = recipe.palette === 'brand'
    ? { ...PALETTES.studio, ...(brandTokens?.colors ?? {}) }
    : { ...PALETTES[recipe.palette], ...(brandTokens?.colors ?? {}) };
  const colors = palette as Record<string, HexColor>;
  for (const [name, color] of Object.entries(colors)) {
    if (typeof color !== 'string' || !HEX_COLOR_PATTERN.test(color)) {
      throw new StyleRecipeError(
        'STYLE_RECIPE_INVALID',
        `Style recipe colour "${name}" must be a #rrggbb literal.`,
      );
    }
  }
  const textColor = colors.text;
  const backgroundColor = colors.background;
  if (textColor === undefined || backgroundColor === undefined
    || !(contrast(textColor, backgroundColor) >= 4.5)) {
    throw new StyleRecipeError(
      'STYLE_CONTRAST_INSUFFICIENT',
      `Style recipe palette "${recipe.palette}" has insufficient text/background contrast.`,
    );
  }

  const tokens: StyleTokens = {
    ...base.value.tokens,
    ...brandTokens,
    colors: { ...base.value.tokens.colors, ...colors },
    fonts: { ...base.value.tokens.fonts, ...(brandTokens?.fonts ?? {}) },
    textStyles: { ...base.value.tokens.textStyles, ...(brandTokens?.textStyles ?? {}) },
    layout: { ...base.value.tokens.layout, ...(brandTokens?.layout ?? {}) },
  };
  const font = typographyFont(recipe.typography, 'sans');
  if (recipe.typography !== 'sans') {
    for (const [name, role] of Object.entries(tokens.textStyles)) {
      tokens.textStyles[name as keyof typeof tokens.textStyles] = { ...role, font };
    }
  }
  if (recipe.accessibility.highContrast) {
    tokens.colors = { ...tokens.colors, stroke: tokens.colors.text, muted: tokens.colors.text };
  }

  const effects = recipe.treatment === 'clean'
    ? {}
    : recipe.treatment === 'rough'
      ? { roughPath: { amplitude: 1.2, segments: 6 } }
      : recipe.treatment === 'sketch'
        ? { roughPath: { amplitude: 1.8, segments: 8 } }
        : { roughPath: { amplitude: 2, segments: 4 } };

  return {
    ...base.value,
    ref: { name: 'recipe', version: '1' },
    tokens,
    profile: {
      visual: {
        palette: recipe.palette,
        typography: recipe.typography,
        stroke: recipe.treatment,
        texture: recipe.texture ?? (recipe.palette === 'yellow' ? 'paper' : 'none'),
      },
      motion: {
        ...base.value.profile.motion,
        pace: motionMood,
      },
    },
    effects,
    capabilities: recipe.treatment === 'clean' ? [] : ['rough-path'],
    degradations: recipe.accessibility.reducedMotion === 'reduce'
      ? [{ capability: 'affine-transform', strategy: 'static-fallback', detail: 'Reduced motion keeps transform tracks at their rest pose.' }]
      : [],
  };
}
