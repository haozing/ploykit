import type {
  ColorToken,
  Diagnostic,
  ExpandedStyle,
  HexColor,
  StyleExpander,
  StyleRecipe,
} from 'semantic-node-compiler/algorithms';
import { diagnostic, expandStyleRecipe } from 'semantic-node-compiler/algorithms';

type EditorialColors = Readonly<Record<ColorToken, HexColor>>;

/** Warm editorial palette: off-white paper, grey ink, mustard stroke, success green. */
export const EDITORIAL_MUSTARD_COLORS: EditorialColors = Object.freeze({
  text: '#4a4a45',
  stroke: '#c8a12a',
  accent: '#3f8f5f',
  surface: '#fffdf8',
  background: '#f7f3e8',
  muted: '#9a9488',
});

/** Cool protocol palette: pale blue-grey paper, ink text, clear blue accent. */
export const EDITORIAL_MCP_COLORS: EditorialColors = Object.freeze({
  text: '#1f2937',
  stroke: '#3b4a5f',
  accent: '#2563eb',
  surface: '#ffffff',
  background: '#f5f7fb',
  muted: '#64748b',
});

/** Neutral product-demo palette with a teal accent. */
export const EDITORIAL_PRODUCT_COLORS: EditorialColors = Object.freeze({
  text: '#27272a',
  stroke: '#52525b',
  accent: '#0f766e',
  surface: '#ffffff',
  background: '#fbfbfd',
  muted: '#71717a',
});

export const EDITORIAL_MUSTARD_RECIPE: StyleRecipe = Object.freeze<StyleRecipe>({
  palette: 'brand',
  treatment: 'clean',
  typography: 'serif',
  accessibility: { highContrast: false, reducedMotion: 'allow' },
});

export const EDITORIAL_MCP_RECIPE: StyleRecipe = Object.freeze<StyleRecipe>({
  palette: 'brand',
  treatment: 'clean',
  typography: 'sans',
  accessibility: { highContrast: false, reducedMotion: 'allow' },
});

export const EDITORIAL_PRODUCT_RECIPE: StyleRecipe = Object.freeze<StyleRecipe>({
  palette: 'brand',
  treatment: 'clean',
  typography: 'sans',
  accessibility: { highContrast: false, reducedMotion: 'allow' },
});

function recipeError(error: unknown): Diagnostic {
  const code = error !== null && typeof error === 'object' && 'code' in error
    && typeof (error as { code?: unknown }).code === 'string'
    ? (error as { code: string }).code
    : 'STYLE_RECIPE_INVALID';
  return diagnostic({
    code,
    phase: 'capability',
    path: '$.styleRef',
    message: error instanceof Error ? error.message : String(error),
    detail: 'The editorial style recipe must expand to a contrast-checked token set.',
  });
}

function editorialExpander(
  name: string,
  version: string,
  recipe: StyleRecipe,
  colors: EditorialColors,
): StyleExpander {
  return ({ motionMood }) => {
    try {
      const value: ExpandedStyle = expandStyleRecipe(recipe, { colors }, motionMood);
      return {
        ok: true,
        value: { ...value, ref: { name, version } },
        diagnostics: [],
      };
    } catch (error) {
      const failure = recipeError(error);
      return { ok: false, errors: [failure], diagnostics: [failure] };
    }
  };
}

/** `editorial-mustard@1`: serif editorial look; intentionally no rough path. */
export function createEditorialMustardStyleExpander(): StyleExpander {
  return editorialExpander('editorial-mustard', '1', EDITORIAL_MUSTARD_RECIPE, EDITORIAL_MUSTARD_COLORS);
}

/** `editorial-mcp@1`: cool, clear protocol look with a blue accent. */
export function createEditorialMcpStyleExpander(): StyleExpander {
  return editorialExpander('editorial-mcp', '1', EDITORIAL_MCP_RECIPE, EDITORIAL_MCP_COLORS);
}

/** `editorial-product@1`: neutral product-demo look with a teal accent. */
export function createEditorialProductStyleExpander(): StyleExpander {
  return editorialExpander('editorial-product', '1', EDITORIAL_PRODUCT_RECIPE, EDITORIAL_PRODUCT_COLORS);
}
