import type { ExpandedStyle } from '../../contract/style.js';
import type { StyleExpander } from '../../registry/contracts.js';
import type { StyleRecipe } from './recipe.js';
import { expandStyleRecipe } from './recipe.js';

function expanderFor(recipe: StyleRecipe): StyleExpander {
  return ({ styleRef, motionMood }) => {
    const value = expandStyleRecipe(recipe, undefined, motionMood);
    const withRef: ExpandedStyle = { ...value, ref: { ...styleRef } };
    return { ok: true, value: withRef, diagnostics: [] };
  };
}

export const EDITORIAL_CLEAN_RECIPE: StyleRecipe = {
  palette: 'studio',
  treatment: 'clean',
  typography: 'serif',
  accessibility: { highContrast: false, reducedMotion: 'allow' },
};

export const DARK_STUDIO_RECIPE: StyleRecipe = {
  palette: 'dark',
  treatment: 'clean',
  typography: 'sans',
  accessibility: { highContrast: true, reducedMotion: 'allow' },
};

export const TECHNICAL_BLUEPRINT_RECIPE: StyleRecipe = {
  palette: 'blueprint',
  treatment: 'rough',
  typography: 'sans',
  accessibility: { highContrast: true, reducedMotion: 'allow' },
};

export const BRAND_RECIPE: StyleRecipe = {
  palette: 'brand',
  treatment: 'clean',
  typography: 'brand',
  accessibility: { highContrast: false, reducedMotion: 'allow' },
};

export function createEditorialCleanStyleExpander(): StyleExpander {
  return expanderFor(EDITORIAL_CLEAN_RECIPE);
}

export function createDarkStudioStyleExpander(): StyleExpander {
  return expanderFor(DARK_STUDIO_RECIPE);
}

export function createTechnicalBlueprintStyleExpander(): StyleExpander {
  return expanderFor(TECHNICAL_BLUEPRINT_RECIPE);
}

export function createBrandStyleExpander(brandTokens?: Parameters<typeof expandStyleRecipe>[1]): StyleExpander {
  return ({ styleRef, motionMood }) => {
    const value = expandStyleRecipe(BRAND_RECIPE, brandTokens, motionMood);
    return { ok: true, value: { ...value, ref: { ...styleRef } }, diagnostics: [] };
  };
}
