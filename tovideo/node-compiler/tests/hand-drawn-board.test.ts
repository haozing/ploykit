import { describe, expect, it } from 'vitest';

import type { Outcome } from '../src/contract/diagnostics.js';
import type { ExpandedStyle, StyleRef } from '../src/contract/style.js';
import { createDefaultAlgorithmRegistrySet } from '../src/compiler/defaults.js';
import { createNodeCompiler, type NodeArtifact } from '../src/index.js';
import { createHandDrawnZhStyleExpander } from '../src/solver/style/hand-drawn.js';
import {
  createHandDrawnBoardStyleExpander,
  HAND_DRAWN_BOARD_BACKGROUND,
} from '../src/solver/style/hand-drawn-board.js';
import { contrast } from '../src/solver/style/recipe.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';

const BOARD_REF: StyleRef = { name: 'hand-drawn-board', version: 'v1' };

/** The exact @4/@5 style selection table; adding a set must not move it. */
const PAPER_STYLE_SELECTIONS = {
  default: '1',
  'hand-drawn': 'v1',
  'hand-drawn-zh': 'v1',
  'yellow-hand-drawn': 'v1',
  'editorial-clean': 'v1',
  'dark-studio': 'v1',
  'technical-blueprint': 'v1',
  brand: 'v1',
};

function unwrap(result: Outcome<ExpandedStyle>): ExpandedStyle {
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((error) => error.code).join(', ')}`);
  return result.value;
}

function expandPaper(): ExpandedStyle {
  return unwrap(createHandDrawnZhStyleExpander()({
    styleRef: { name: 'hand-drawn-zh', version: 'v1' },
    motionMood: 'normal',
  }));
}

function expandBoard(styleRef: StyleRef = BOARD_REF): ExpandedStyle {
  return unwrap(createHandDrawnBoardStyleExpander()({ styleRef, motionMood: 'normal' }));
}

function compileBoardIntent() {
  const compiler = createNodeCompiler({
    services: {
      assets: createFakeAssetProvider(),
      measurements: createFakeMeasurementProvider(),
    },
  });
  return compiler.compile({
    specVersion: '5',
    nodeId: 'board-provenance',
    layout: { mode: 'free' },
    children: [
      { id: 'card', type: 'rect', frame: { x: 24, y: 24, width: 300, height: 180 }, fill: 'surface', radius: 'card' },
    ],
  }, {
    viewport: { width: 960, height: 540 },
    frameRate: { numerator: 30, denominator: 1 },
    styleRef: BOARD_REF,
    algorithmSetVersion: 'studio-default@6',
    seed: 42,
  });
}

describe('style: hand-drawn-board@v1', () => {
  it('echoes the input ref instead of hard-coding a version', () => {
    expect(expandBoard({ name: 'hand-drawn-board', version: 'v7' }).ref).toEqual({ name: 'hand-drawn-board', version: 'v7' });
  });

  it('keeps hand-drawn-zh fonts, rough path, line boil and paper surface', () => {
    const paper = expandPaper();
    const board = expandBoard();

    expect(board.tokens.fonts).toEqual(paper.tokens.fonts);
    expect(board.tokens.textStyles).toEqual(paper.tokens.textStyles);
    expect(board.effects.roughPath).toEqual(paper.effects.roughPath);
    expect(board.effects.lineBoil).toEqual(paper.effects.lineBoil);
    expect(board.capabilities).toEqual(paper.capabilities);
    expect(board.spatial).toEqual(paper.spatial);
    expect(board.motion).toEqual(paper.motion);
    expect(board.tokens.colors.surface).toBe(paper.tokens.colors.surface);
    expect(board.tokens.colors.surface).toBe('#fffdf5');
  });

  it('only moves the page background, from paper to a darker warm board', () => {
    const paper = expandPaper();
    const board = expandBoard();

    expect(board.tokens.colors.background).toBe(HAND_DRAWN_BOARD_BACKGROUND);
    expect(board.tokens.colors.background).not.toBe(paper.tokens.colors.background);
    expect({ ...board.tokens.colors, background: paper.tokens.colors.background }).toEqual(paper.tokens.colors);
    // Board vs note-card surface must stay visibly distinct but not harsh.
    const separation = contrast(board.tokens.colors.background, board.tokens.colors.surface);
    expect(separation).toBeGreaterThan(1.15);
    expect(separation).toBeLessThan(2);
    // Ink on the board itself stays far above WCAG AA.
    expect(contrast(board.tokens.colors.text, board.tokens.colors.background)).toBeGreaterThan(7);
  });
});

describe('algorithm set: studio-default@6', () => {
  it('leaves @4 and @5 style selections byte-identical and adds only the board style to @6', () => {
    const algorithms = createDefaultAlgorithmRegistrySet();

    expect(algorithms.getSet('studio-default@4').selections.style).toEqual(PAPER_STYLE_SELECTIONS);
    expect(algorithms.getSet('studio-default@5').selections.style).toEqual(PAPER_STYLE_SELECTIONS);
    expect(algorithms.getSet('studio-default@6').selections.style).toEqual({
      ...PAPER_STYLE_SELECTIONS,
      'hand-drawn-board': 'v1',
    });
    expect(algorithms.getSet('studio-default@5').selections.style).not.toHaveProperty('hand-drawn-board');
  });

  it('keeps every non-style @6 selection identical to @5', () => {
    const algorithms = createDefaultAlgorithmRegistrySet();
    const five = algorithms.getSet('studio-default@5').selections;
    const six = algorithms.getSet('studio-default@6').selections;

    expect(six.layout).toEqual(five.layout);
    expect(six.relation).toEqual(five.relation);
    expect(six.temporal).toEqual(five.temporal);
    expect(six.motion).toEqual(five.motion);
    expect(six.motion['fade-in']).toBe('v2');
    expect(six.motion['slide-in']).toBe('v2');
    expect(six.motion['pop-in']).toBe('v2');
  });

  it('registers hand-drawn-board@v1 in the style registry and defines @6', () => {
    const algorithms = createDefaultAlgorithmRegistrySet();

    expect(algorithms.style.has('hand-drawn-board', 'v1')).toBe(true);
    expect(algorithms.hasSet('studio-default@6')).toBe(true);
    expect(algorithms.setVersions()).toEqual(expect.arrayContaining(['studio-default@4', 'studio-default@5', 'studio-default@6']));
  });
});

describe('artifact provenance: hand-drawn-board', () => {
  it('reports hand-drawn-board@v1 and paints the board background on the root scene', async () => {
    const result = await compileBoardIntent();
    if (!result.ok) throw new Error(result.errors.map((error) => `${error.code}@${error.path}`).join(', '));
    const artifact: NodeArtifact = result.artifact;

    expect(artifact.provenance.styleVersion).toBe('hand-drawn-board@v1');
    expect(artifact.provenance.algorithmSetVersion).toBe('studio-default@6');
    expect(artifact.scene.style.background).toBe(HAND_DRAWN_BOARD_BACKGROUND);
    expect(artifact.scene.style.texture).toBe('paper');
    expect(artifact.scene.style.roughPath).toEqual({ amplitude: 2.5, segments: 10 });
    expect(artifact.scene.style.lineBoil).toEqual({ algorithm: 'boil-polyline@v1', amplitude: 1.2, cadence: 3 });
  });
});
