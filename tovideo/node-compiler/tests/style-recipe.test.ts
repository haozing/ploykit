import { describe, expect, it } from 'vitest';

import { createDefaultStyleExpander } from '../src/algorithms.js';
import { expandStyleRecipe, StyleRecipeError, type StyleRecipe } from '../src/solver/style/recipe.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

const baseRecipe: StyleRecipe = {
  palette: 'studio',
  treatment: 'clean',
  typography: 'sans',
  accessibility: { highContrast: true, reducedMotion: 'allow' },
};

describe('style recipe', () => {
  it('changes palette, typography and effects without changing the recipe shape', () => {
    const clean = expandStyleRecipe(baseRecipe);
    const yellow = expandStyleRecipe({ ...baseRecipe, palette: 'yellow', treatment: 'rough' });
    expect(clean.tokens.colors.background).not.toBe(yellow.tokens.colors.background);
    expect(clean.profile.visual.palette).toBe('studio');
    expect(yellow.profile.visual.palette).toBe('yellow');
    expect(yellow.effects.roughPath).toBeDefined();
    expect(yellow.capabilities).toContain('rough-path');
  });

  it('maps each treatment to its stroke profile and rough-path strength', () => {
    const rough = expandStyleRecipe({ ...baseRecipe, treatment: 'rough' });
    const sketch = expandStyleRecipe({ ...baseRecipe, treatment: 'sketch' });
    const marker = expandStyleRecipe({ ...baseRecipe, treatment: 'marker' });

    expect(rough.profile.visual.stroke).toBe('rough');
    expect(sketch.profile.visual.stroke).toBe('sketch');
    expect(marker.profile.visual.stroke).toBe('marker');
    expect(rough.effects.roughPath).toEqual({ amplitude: 1.2, segments: 6 });
    expect(sketch.effects.roughPath).toEqual({ amplitude: 1.8, segments: 8 });
    expect(marker.effects.roughPath).toEqual({ amplitude: 2, segments: 4 });
    for (const expanded of [rough, sketch, marker]) {
      expect(expanded.capabilities).toContain('rough-path');
    }
    expect(expandStyleRecipe(baseRecipe).effects.roughPath).toBeUndefined();
  });

  it('keeps the yellow paper default but lets texture override it', () => {
    expect(expandStyleRecipe({ ...baseRecipe, palette: 'yellow' }).profile.visual.texture).toBe('paper');
    expect(expandStyleRecipe(baseRecipe).profile.visual.texture).toBe('none');
    expect(expandStyleRecipe({ ...baseRecipe, texture: 'grain' }).profile.visual.texture).toBe('grain');
    expect(expandStyleRecipe({ ...baseRecipe, palette: 'yellow', texture: 'none' }).profile.visual.texture).toBe('none');
  });

  it('takes the motion mood as an argument, never from the recipe', () => {
    const calm = expandStyleRecipe(baseRecipe, undefined, 'calm');
    const lively = expandStyleRecipe(baseRecipe, undefined, 'lively');
    expect(calm.profile.motion.pace).toBe('calm');
    expect(lively.profile.motion.pace).toBe('lively');
    expect(calm.motion.fadeFrames).toBeGreaterThan(lively.motion.fadeFrames);
  });

  it('keeps semantic ids, relation direction and motion targets when the style changes', async () => {
    const defaultResult = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
    const yellowResult = await makeCompiler().compile(
      { ...DEMO_INTENT, style: 'yellow-hand-drawn' },
      BASE_CONTEXT,
    );
    expect(defaultResult.ok && yellowResult.ok).toBe(true);
    if (!defaultResult.ok || !yellowResult.ok) return;
    const ids = (artifact: typeof defaultResult.artifact) => ({
      elements: artifact.scene.elements.map((element) => element.id),
      relations: artifact.scene.relations.map((relation) => `${relation.id}:${relation.from.ref}->${relation.to.ref}`),
      tracks: artifact.motion.tracks.map((track) => track.target),
      frameCount: artifact.temporal.frameCount,
    });
    expect(ids(defaultResult.artifact)).toEqual(ids(yellowResult.artifact));
    expect(defaultResult.artifact.provenance.styleVersion)
      .not.toBe(yellowResult.artifact.provenance.styleVersion);
    expect(defaultResult.artifact.scene.style.stroke)
      .not.toBe(yellowResult.artifact.scene.style.stroke);
  });

  it('rejects a brand palette with insufficient contrast', () => {
    const defaults = createDefaultStyleExpander()({
      styleRef: { name: 'default', version: '1' },
      motionMood: 'normal',
    });
    if (!defaults.ok) throw new Error('default style failed');
    expect(() => expandStyleRecipe(
      { ...baseRecipe, palette: 'brand' },
      {
        colors: {
          ...defaults.value.tokens.colors,
          text: '#ffffff',
          background: '#fefefe',
        },
      },
    )).toThrow(StyleRecipeError);
    try {
      expandStyleRecipe({ ...baseRecipe, palette: 'brand' }, {
        colors: { ...defaults.value.tokens.colors, text: '#ffffff', background: '#fefefe' },
      });
    } catch (error) {
      expect((error as StyleRecipeError).code).toBe('STYLE_CONTRAST_INSUFFICIENT');
    }
  });

  it('registers the new style names in the Algorithm Set', () => {
    const compiler = makeCompiler();
    const catalog = compiler.describeCapabilities('studio-default@4');
    for (const name of ['editorial-clean', 'dark-studio', 'technical-blueprint', 'brand']) {
      expect(catalog.entries).toContainEqual(expect.objectContaining({
        family: 'style',
        name,
        implementation: { name, version: 'v1' },
      }));
    }
  });
});
