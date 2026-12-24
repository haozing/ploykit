import { describe, expect, it } from 'vitest';

import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import { createNodeCompiler } from '../src/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { createDesignerStyleExpander, StyleRecipeError } from '../src/algorithms.js';
import type { ExpandedStyle, HexColor, StyleRef } from '../src/contract/style.js';
import type { Outcome } from '../src/contract/diagnostics.js';
import type { StyleExpander } from '../src/registry/contracts.js';
import { BASE_CONTEXT, registrationMetadata } from './helpers.js';

const DESIGNER_REF = { name: 'designer', version: 'v1' } as const;

function unwrap(result: Outcome<ExpandedStyle>): ExpandedStyle {
  if (!result.ok) {
    throw new Error(`expected ok, got ${result.errors.map((error) => error.code).join(', ')}`);
  }
  return result.value;
}

function expand(params: Parameters<typeof createDesignerStyleExpander>[0], styleRef: StyleRef = DESIGNER_REF): ExpandedStyle {
  const expander: StyleExpander = createDesignerStyleExpander(params);
  return unwrap(expander({ styleRef, motionMood: 'normal' }));
}

const INK: HexColor = '#1f2933';
const PAPER: HexColor = '#ffffff';
const BLUE: HexColor = '#3e7bfa';

describe('designer style entry', () => {
  it('accepts a full palette and echoes the caller style ref', () => {
    const style = expand({
      colors: { background: PAPER, accent: BLUE, text: INK, surface: '#f5f7fa', stroke: '#52606d', muted: '#9aa5b1' },
    }, { name: 'designer', version: 'v7' });
    expect(style.ref).toEqual({ name: 'designer', version: 'v7' });
    expect(style.tokens.colors).toEqual({
      background: PAPER,
      accent: BLUE,
      text: INK,
      surface: '#f5f7fa',
      stroke: '#52606d',
      muted: '#9aa5b1',
    });
    expect(style.profile.visual.palette).toBe('brand');
  });

  it('derives surface/stroke/muted deterministically from the three anchor colors', () => {
    const style = expand({ colors: { background: PAPER, accent: BLUE, text: INK } });
    expect(style.tokens.colors.surface).toBe('#f2f2f3');
    expect(style.tokens.colors.stroke).toBe('#626970');
    expect(style.tokens.colors.muted).toBe('#9a9fa3');

    const again = expand({ colors: { background: PAPER, accent: BLUE, text: INK } });
    expect(again).toEqual(style);
  });

  it('maps treatment to stroke profile and rough-path strength', () => {
    const clean = expand({ colors: { background: PAPER, accent: BLUE, text: INK } });
    const rough = expand({ colors: { background: PAPER, accent: BLUE, text: INK }, treatment: 'rough' });

    expect(clean.profile.visual.stroke).toBe('clean');
    expect(clean.effects.roughPath).toBeUndefined();
    expect(clean.capabilities).toEqual([]);
    expect(rough.profile.visual.stroke).toBe('rough');
    expect(rough.effects.roughPath).toEqual({ amplitude: 1.2, segments: 6 });
    expect(rough.capabilities).toContain('rough-path');
  });

  it('maps typography to every text style role', () => {
    const style = expand({ colors: { background: PAPER, accent: BLUE, text: INK }, typography: 'serif' });
    for (const role of Object.values(style.tokens.textStyles)) {
      expect(role.font).toBe('serif');
    }
  });

  it('high contrast forces stroke/muted onto the text color', () => {
    const style = expand({
      colors: { background: PAPER, accent: BLUE, text: INK },
      accessibility: { highContrast: true },
    });
    expect(style.tokens.colors.stroke).toBe(INK);
    expect(style.tokens.colors.muted).toBe(INK);
  });

  it('records the reduced-motion degradation when requested', () => {
    const style = expand({
      colors: { background: PAPER, accent: BLUE, text: INK },
      accessibility: { reducedMotion: 'reduce' },
    });
    const rule = style.degradations.find((item) => item.capability === 'affine-transform');
    expect(rule?.strategy).toBe('static-fallback');
  });

  it('rejects low text/background contrast at creation time', () => {
    expect(() => createDesignerStyleExpander({
      colors: { background: '#fefefe', accent: BLUE, text: '#ffffff' },
    })).toThrow(StyleRecipeError);
    try {
      createDesignerStyleExpander({ colors: { background: '#fefefe', accent: BLUE, text: '#ffffff' } });
    } catch (error) {
      expect((error as StyleRecipeError).code).toBe('STYLE_CONTRAST_INSUFFICIENT');
    }
  });

  it('rejects a low-contrast accent at creation time', () => {
    try {
      createDesignerStyleExpander({ colors: { background: PAPER, accent: '#e5e5e5', text: INK } });
      throw new Error('expected STYLE_ACCENT_CONTRAST_INSUFFICIENT');
    } catch (error) {
      expect((error as StyleRecipeError).code).toBe('STYLE_ACCENT_CONTRAST_INSUFFICIENT');
    }
  });

  it('rejects malformed colors and unknown enum values at creation time', () => {
    expect(() => createDesignerStyleExpander({
      colors: { background: 'white' as HexColor, accent: BLUE, text: INK },
    })).toThrow(StyleRecipeError);
    expect(() => createDesignerStyleExpander({
      colors: { background: PAPER, accent: BLUE, text: INK },
      treatment: 'sketch' as never,
    })).toThrow(/treatment/);
    expect(() => createDesignerStyleExpander({
      colors: { background: PAPER, accent: BLUE, text: INK },
      typography: 'mono' as never,
    })).toThrow(/typography/);
    expect(() => createDesignerStyleExpander({
      // @ts-expect-error missing required anchors
      colors: { background: PAPER, accent: BLUE },
    })).toThrow(/colors\.text/);
  });

  it('compiles a scene end to end under a registered designer style', async () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    algorithms.style.register(
      'designer',
      'v1',
      createDesignerStyleExpander({ colors: { background: PAPER, accent: BLUE, text: INK } }),
      registrationMetadata('style', 'designer'),
    );
    algorithms.defineSet({
      version: 'studio-designer@1',
      selections: {
        layout: { 'flow-overlay': 'v2' },
        relation: { connect: 'v1', callout: 'v1', 'highlight-region': 'v1', 'compare-bracket': 'v1' },
        temporal: { 'timeline-dag': 'v1' },
        motion: { 'fade-in': 'v1' },
        style: { default: '1', designer: 'v1' },
      },
    });
    const compiler = createNodeCompiler({
      services: {
        assets: createFakeAssetProvider(),
        measurements: createFakeMeasurementProvider(),
        algorithms,
      },
    });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'designer-demo',
      style: 'designer',
      layout: { mode: 'free' },
      children: [
        {
          id: 'card',
          type: 'rect',
          fill: 'surface',
          stroke: 'accent',
          strokeWidth: 1,
          frame: { x: 80, y: 120, width: 320, height: 160 },
          role: 'data',
        },
        {
          id: 'label',
          type: 'text',
          text: '设计者风格',
          textStyle: 'title',
          role: 'title',
          frame: { x: 104, y: 148, width: 272, height: 60 },
        },
      ],
      motions: [{ id: 'in', preset: 'fade-in', target: ['card', 'label'] }],
      timeline: { end: 60 },
    }, { ...BASE_CONTEXT, algorithmSetVersion: 'studio-designer@1' });

    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const card = result.artifact.scene.elements.find((element) => element.id === 'card');
    expect(card?.style.fill).toBe('#f2f2f3');
    expect(card?.style.stroke).toBe(BLUE);
    expect(result.artifact.scene.style.background).toBe(PAPER);
  });
});
