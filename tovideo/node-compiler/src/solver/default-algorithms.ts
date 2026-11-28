import { AlgorithmRegistrySet } from '../registry/algorithm-set.js';
import type { RegistrationMetadata } from '../registry/versioned.js';
import type { SemanticDeclaration, SemanticFamily } from '../contract/semantics.js';
import {
  LAYOUT_ALGORITHM,
  PLACEMENT_ANCHORS,
  SIZE_SCALES,
  type MotionPresetName,
} from '../contract/vocabulary.js';
import { createFlowOverlayLayoutResolver, createFlowOverlayLayoutResolverV2 } from './layout/flow-overlay.js';
import { createDrawPreset } from './motion/draw.js';
import { createFadeInPreset } from './motion/fade-in.js';
import { createFadeInV2Preset, createPopInV2Preset, createSlideInV2Preset } from './motion/baked.js';
import { createFlashInPreset } from './motion/flash-in.js';
import {
  createFadeOutPreset,
  createMoveToPreset,
  createPopInPreset,
  createPopOutPreset,
  createSlideInPreset,
  createSlideOutPreset,
  createZoomToPreset,
} from './motion/transform.js';
import {
  createPulsePreset,
  createStaggerInPreset,
  createTypewriterPreset,
  createWordRevealPreset,
} from './motion/emphasis.js';
import { createConnectResolver } from './spatial/connect-resolver.js';
import { createCalloutResolver } from './spatial/callout-resolver.js';
import { createHighlightRegionResolver } from './spatial/highlight-region-resolver.js';
import { createCompareBracketResolver } from './spatial/compare-bracket-resolver.js';
import { createDefaultStyleExpander } from './style/default.js';
import { createHandDrawnStyleExpander, createHandDrawnZhStyleExpander } from './style/hand-drawn.js';
import { createHandDrawnBoardStyleExpander } from './style/hand-drawn-board.js';
import { createYellowHandDrawnStyleExpander } from './style/yellow-hand-drawn.js';
import { createBrandStyleExpander, createDarkStudioStyleExpander, createEditorialCleanStyleExpander, createTechnicalBlueprintStyleExpander } from './style/explainer-styles.js';
import { createTimelineDagResolver } from './temporal/timeline-dag.js';
import { DEFAULT_ALGORITHM_SET_VERSION } from '../contract/version.js';

function primary(
  family: SemanticFamily,
  name: string,
  summary: string,
  targets: string[],
): SemanticDeclaration {
  return { family, name, summary, targets };
}

/**
 * Shared layout semantics. A layout resolver owns the ordinal size scales and
 * overlay placement anchors it honors, so every version publishes the same
 * words; only the selected version reaches a catalog.
 */
function layoutSemantics(): SemanticDeclaration[] {
  return [
    primary('layout', LAYOUT_ALGORITHM, 'Flow/overlay layout that distributes frames and semantic size scales.', ['node']),
    { family: 'layout', name: 'grid', summary: 'Grid track layout with single/double/full spans.', targets: ['node'] },
    { family: 'layout', name: 'constraint-overlay', summary: 'Bounded near-candidate overlay placement.', targets: ['element', 'instance'] },
    ...SIZE_SCALES.map((name): SemanticDeclaration => ({
      family: 'size',
      name,
      summary: `Ordinal size scale "${name}" resolved by the layout policy.`,
      targets: ['element', 'instance', 'group'],
    })),
    ...PLACEMENT_ANCHORS.map((name): SemanticDeclaration => ({
      family: 'placement',
      name,
      summary: `Overlay placement anchor "${name}" resolved by the layout policy.`,
      targets: ['element', 'instance', 'group'],
    })),
  ];
}

function layoutMetadata(): RegistrationMetadata {
  return { semantics: layoutSemantics() };
}

function relationMetadata(name: string, summary: string, targets: string[] = ['element', 'instance']): RegistrationMetadata {
  return { semantics: [primary('relation', name, summary, targets)] };
}

function temporalMetadata(): RegistrationMetadata {
  return {
    semantics: [
      primary('temporal', 'timeline-dag', 'Dependency DAG over windows, instants and motion extents.', ['node']),
    ],
  };
}

const MOTION_SUMMARIES: Record<MotionPresetName, { summary: string; targets: string[] }> = {
  'fade-in': { summary: 'Opacity entrance from hidden to visible.', targets: ['element', 'instance', 'group'] },
  'fade-out': { summary: 'Opacity exit from visible to hidden.', targets: ['element', 'instance', 'group'] },
  'flash-in': { summary: 'Short pulse entrance that ends fully visible.', targets: ['element', 'instance', 'group'] },
  draw: { summary: 'Progress reveal for relation paths.', targets: ['relation'] },
  'slide-in': { summary: 'Horizontal slide entrance with a fade.', targets: ['element', 'instance', 'group'] },
  'slide-out': { summary: 'Horizontal slide exit with a fade.', targets: ['element', 'instance', 'group'] },
  'pop-in': { summary: 'Centre-origin overshoot entrance.', targets: ['element', 'instance', 'group'] },
  'pop-out': { summary: 'Centre-origin shrink exit.', targets: ['element', 'instance', 'group'] },
  typewriter: { summary: 'Progress reveal for typewriter text.', targets: ['text'] },
  'word-reveal': { summary: 'Progress reveal for word-by-word text.', targets: ['text'] },
  'stagger-in': { summary: 'Sequential rise-and-fade entrance.', targets: ['element', 'instance', 'group'] },
  pulse: { summary: 'Short emphasis pulse that returns to the rest pose.', targets: ['element', 'instance'] },
  'move-to': { summary: 'Short focus move followed by settling.', targets: ['element', 'instance', 'group'] },
  'zoom-to': { summary: 'Short focus zoom followed by settling.', targets: ['element', 'instance'] },
};

function motionMetadata(name: MotionPresetName): RegistrationMetadata {
  const declaration = MOTION_SUMMARIES[name];
  return { semantics: [primary('motion', name, declaration.summary, declaration.targets)] };
}

function styleMetadata(name: string, summary: string): RegistrationMetadata {
  return { semantics: [primary('style', name, summary, ['node'])] };
}

/**
 * Default algorithms are registered by the composition root. No module
 * auto-registers through an import side effect.
 */
/** Opt-in set selecting the baked-curve v2 entrance presets (plan P0-a). */
export const STUDIO_DEFAULT_MOTION_V2_SET_VERSION = 'studio-default@5';
/** Opt-in set adding the warm board style for multi-component scenes. */
export const STUDIO_DEFAULT_BOARD_SET_VERSION = 'studio-default@6';

export function createDefaultAlgorithmRegistrySet(): AlgorithmRegistrySet {
  const algorithms = new AlgorithmRegistrySet();
  algorithms.layout.register(LAYOUT_ALGORITHM, 'v1', createFlowOverlayLayoutResolver(), layoutMetadata());
  algorithms.layout.register(LAYOUT_ALGORITHM, 'v2', createFlowOverlayLayoutResolverV2(), layoutMetadata());
  algorithms.relation.register('connect', 'v1', createConnectResolver(), relationMetadata('connect', 'Single-bend connector between two drawable endpoints.'));
  algorithms.relation.register('callout', 'v1', createCalloutResolver(), relationMetadata('callout', 'Leader line plus a text annotation beside a target.', ['element', 'instance']));
  algorithms.relation.register('highlight-region', 'v1', createHighlightRegionResolver(), relationMetadata('highlight-region', 'Rectangular or elliptical highlight around a target.'));
  algorithms.relation.register('compare-bracket', 'v1', createCompareBracketResolver(), relationMetadata('compare-bracket', 'Bracket spanning two targets with an optional label.'));
  algorithms.temporal.register('timeline-dag', 'v1', createTimelineDagResolver(), temporalMetadata());
  algorithms.motion.register('fade-in', 'v1', createFadeInPreset(), motionMetadata('fade-in'));
  algorithms.motion.register('fade-out', 'v1', createFadeOutPreset(), motionMetadata('fade-out'));
  algorithms.motion.register('draw', 'v1', createDrawPreset(), motionMetadata('draw'));
  algorithms.motion.register('flash-in', 'v1', createFlashInPreset(), motionMetadata('flash-in'));
  algorithms.motion.register('slide-in', 'v1', createSlideInPreset(), motionMetadata('slide-in'));
  algorithms.motion.register('slide-out', 'v1', createSlideOutPreset(), motionMetadata('slide-out'));
  algorithms.motion.register('pop-in', 'v1', createPopInPreset(), motionMetadata('pop-in'));
  algorithms.motion.register('pop-out', 'v1', createPopOutPreset(), motionMetadata('pop-out'));
  algorithms.motion.register('typewriter', 'v1', createTypewriterPreset(), motionMetadata('typewriter'));
  algorithms.motion.register('word-reveal', 'v1', createWordRevealPreset(), motionMetadata('word-reveal'));
  algorithms.motion.register('stagger-in', 'v1', createStaggerInPreset(), motionMetadata('stagger-in'));
  algorithms.motion.register('pulse', 'v1', createPulsePreset(), motionMetadata('pulse'));
  algorithms.motion.register('move-to', 'v1', createMoveToPreset(), motionMetadata('move-to'));
  algorithms.motion.register('zoom-to', 'v1', createZoomToPreset(), motionMetadata('zoom-to'));
  // Baked-curve v2 presets (plan P0-a): same names, designed motion character.
  algorithms.motion.register('fade-in', 'v2', createFadeInV2Preset(), motionMetadata('fade-in'));
  algorithms.motion.register('pop-in', 'v2', createPopInV2Preset(), motionMetadata('pop-in'));
  algorithms.motion.register('slide-in', 'v2', createSlideInV2Preset(), motionMetadata('slide-in'));
  algorithms.style.register('default', '1', createDefaultStyleExpander(), styleMetadata('default', 'Clean neutral style with solid strokes and smooth pacing.'));
  algorithms.style.register('hand-drawn', 'v1', createHandDrawnStyleExpander(), styleMetadata('hand-drawn', 'Ink-on-paper sketch style with rough paths and line boil.'));
  algorithms.style.register('hand-drawn-zh', 'v1', createHandDrawnZhStyleExpander(), styleMetadata('hand-drawn-zh', 'Ink-on-paper sketch style with Chinese kai handwriting.'));
  algorithms.style.register('hand-drawn-board', 'v1', createHandDrawnBoardStyleExpander(), styleMetadata('hand-drawn-board', 'Chinese kai sketch style on a warm board background; child cards keep the paper surface.'));
  algorithms.style.register('yellow-hand-drawn', 'v1', createYellowHandDrawnStyleExpander(), styleMetadata('yellow-hand-drawn', 'Yellow-paper hand-drawn style tuned for hero messages.'));
  algorithms.style.register('editorial-clean', 'v1', createEditorialCleanStyleExpander(), styleMetadata('editorial-clean', 'Calm editorial layout with serif typography.'));
  algorithms.style.register('dark-studio', 'v1', createDarkStudioStyleExpander(), styleMetadata('dark-studio', 'Dark studio palette with high-contrast text.'));
  algorithms.style.register('technical-blueprint', 'v1', createTechnicalBlueprintStyleExpander(), styleMetadata('technical-blueprint', 'Blueprint palette with rough technical strokes.'));
  algorithms.style.register('brand', 'v1', createBrandStyleExpander(), styleMetadata('brand', 'Brand-token style recipe; contrast is validated.'));
  algorithms.defineSet({
    version: DEFAULT_ALGORITHM_SET_VERSION,
    selections: {
      layout: { [LAYOUT_ALGORITHM]: 'v2' },
      relation: { connect: 'v1', callout: 'v1', 'highlight-region': 'v1', 'compare-bracket': 'v1' },
      temporal: { 'timeline-dag': 'v1' },
      motion: {
        'fade-in': 'v1',
        'fade-out': 'v1',
        draw: 'v1',
        'flash-in': 'v1',
        'slide-in': 'v1',
        'slide-out': 'v1',
        'pop-in': 'v1',
        'pop-out': 'v1',
        typewriter: 'v1',
        'word-reveal': 'v1',
        'stagger-in': 'v1',
        pulse: 'v1',
        'move-to': 'v1',
        'zoom-to': 'v1',
      },
      style: {
        default: '1',
        'hand-drawn': 'v1',
        'hand-drawn-zh': 'v1',
        'yellow-hand-drawn': 'v1',
        'editorial-clean': 'v1',
        'dark-studio': 'v1',
        'technical-blueprint': 'v1',
        brand: 'v1',
      },
    },
  });
  // studio-default@5: identical to @4 except the three entrance presets select
  // their baked-curve v2 versions. Opt-in via baseAlgorithmSetVersion; the
  // default stays @4 so existing artifacts and packs are untouched.
  algorithms.defineSet({
    version: 'studio-default@5',
    selections: {
      layout: { [LAYOUT_ALGORITHM]: 'v2' },
      relation: { connect: 'v1', callout: 'v1', 'highlight-region': 'v1', 'compare-bracket': 'v1' },
      temporal: { 'timeline-dag': 'v1' },
      motion: {
        'fade-in': 'v2',
        'fade-out': 'v1',
        draw: 'v1',
        'flash-in': 'v1',
        'slide-in': 'v2',
        'slide-out': 'v1',
        'pop-in': 'v2',
        'pop-out': 'v1',
        typewriter: 'v1',
        'word-reveal': 'v1',
        'stagger-in': 'v1',
        pulse: 'v1',
        'move-to': 'v1',
        'zoom-to': 'v1',
      },
      style: {
        default: '1',
        'hand-drawn': 'v1',
        'hand-drawn-zh': 'v1',
        'yellow-hand-drawn': 'v1',
        'editorial-clean': 'v1',
        'dark-studio': 'v1',
        'technical-blueprint': 'v1',
        brand: 'v1',
      },
    },
  });
  // studio-default@6: identical to @5 plus the additive `hand-drawn-board@v1`
  // style selection. @5 keeps its exact selection tables; multi-component
  // scenes opt in explicitly so existing artifacts stay untouched.
  algorithms.defineSet({
    version: STUDIO_DEFAULT_BOARD_SET_VERSION,
    selections: {
      layout: { [LAYOUT_ALGORITHM]: 'v2' },
      relation: { connect: 'v1', callout: 'v1', 'highlight-region': 'v1', 'compare-bracket': 'v1' },
      temporal: { 'timeline-dag': 'v1' },
      motion: {
        'fade-in': 'v2',
        'fade-out': 'v1',
        draw: 'v1',
        'flash-in': 'v1',
        'slide-in': 'v2',
        'slide-out': 'v1',
        'pop-in': 'v2',
        'pop-out': 'v1',
        typewriter: 'v1',
        'word-reveal': 'v1',
        'stagger-in': 'v1',
        pulse: 'v1',
        'move-to': 'v1',
        'zoom-to': 'v1',
      },
      style: {
        default: '1',
        'hand-drawn': 'v1',
        'hand-drawn-zh': 'v1',
        'hand-drawn-board': 'v1',
        'yellow-hand-drawn': 'v1',
        'editorial-clean': 'v1',
        'dark-studio': 'v1',
        'technical-blueprint': 'v1',
        brand: 'v1',
      },
    },
  });
  return algorithms;
}
