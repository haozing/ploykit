import { describe, expect, it } from 'vitest';

import type {
  ElementKind as IntentElementKind,
  ElementRole as IntentElementRole,
  NodeIntent,
  TextIntent,
} from '../src/contract/intent.js';
import type { TextAlign as MeasurementTextAlign } from '../src/contract/measurements.js';
import type { MotionPresetName as MotionModulePresetName } from '../src/contract/motion.js';
import type {
  ElementContent,
  ElementStyle,
  NodeSpec,
  ResolvedImageContent,
  ResolvedStyleRecipe,
  SpecRelation,
} from '../src/contract/node.js';
import type { Quantization as RationalQuantization } from '../src/contract/rational.js';
import type {
  AnchorName as SpatialAnchorName,
  ResolvedAnchorName as SpatialResolvedAnchorName,
} from '../src/contract/spatial.js';
import type {
  Easing as StyleEasing,
  MotionMood as StyleMotionMood,
  MotionTexture as StyleMotionTexture,
  StrokeStyle as StyleStrokeStyle,
  StyleProfile,
  TextureStyle as StyleTextureStyle,
} from '../src/contract/style.js';
import type { TemporalSpec, TimelineIntent } from '../src/contract/temporal.js';
import {
  ALIGNS,
  ANCHORS,
  CAPABILITIES,
  COLOR_TOKENS,
  CONNECT_ALGORITHM,
  CROSSING_POLICIES,
  CROSS_ALIGNS,
  DIAGNOSTIC_PHASES,
  DIAGNOSTIC_SEVERITIES,
  EASINGS,
  ELEMENT_KINDS,
  ELEMENT_ROLES,
  FITS,
  FLOW_DIRECTIONS,
  FONT_TOKENS,
  LAYOUT_MODES,
  MAIN_JUSTIFIES,
  MARKER_MODES,
  MOTION_MOODS,
  MOTION_PRESETS,
  MOTION_TEXTURES,
  MOTION_TRACK_EASINGS,
  PLACEMENT_ANCHORS,
  QUANTIZATIONS,
  RELATION_KINDS,
  SIZE_KEYWORDS,
  STROKE_PATTERNS,
  STROKE_STYLES,
  TEXT_STYLES,
  TEXTURE_STYLES,
  TIMELINE_DAG_ALGORITHM,
  type AnchorName,
  type CrossingPolicy,
  type Easing,
  type ElementKind,
  type ElementRole,
  type Fit,
  type MarkerMode,
  type MotionMood,
  type MotionPresetName,
  type MotionTexture,
  type Quantization,
  type RelationKind,
  type StrokePattern,
  type StrokeStyle,
  type TextAlign,
  type TextureStyle,
} from '../src/contract/vocabulary.js';

type Equal<A, B> = (<T>() => T extends A ? 1 : 2) extends (<T>() => T extends B ? 1 : 2) ? true : false;
type Expect<T extends true> = T;

/**
 * Compile-time drift guards: the vocabulary types and the domain types that
 * predate them must stay structurally identical. A mismatch fails `tsc`.
 */
const coreParity: [
  Expect<Equal<ElementKind, IntentElementKind>>,
  Expect<Equal<ElementRole, IntentElementRole>>,
  Expect<Equal<TextAlign, MeasurementTextAlign>>,
  Expect<Equal<MotionPresetName, MotionModulePresetName>>,
  Expect<Equal<AnchorName, SpatialAnchorName>>,
  Expect<Equal<MotionMood, StyleMotionMood>>,
  Expect<Equal<Quantization, RationalQuantization>>,
] = [true, true, true, true, true, true, true];

/** `ResolvedAnchorName` must stay the derived name set without `auto`. */
const anchorParity: [
  Expect<Equal<SpatialResolvedAnchorName, Exclude<AnchorName, 'auto'>>>,
] = [true];

/**
 * Every contract field that consumes a vocabulary type must resolve to exactly
 * that type — this is what prevents a local literal union from sneaking back in.
 */
const usageParity: [
  Expect<Equal<NodeSpec['motionMood'], MotionMood>>,
  Expect<Equal<NonNullable<NodeIntent['motionMood']>, MotionMood>>,
  Expect<Equal<NonNullable<TextIntent['align']>, TextAlign>>,
  Expect<Equal<NonNullable<ElementStyle['align']>, TextAlign>>,
  Expect<Equal<NonNullable<TimelineIntent['quantize']>, Quantization>>,
  Expect<Equal<TemporalSpec['quantize'], Quantization>>,
  Expect<Equal<ResolvedImageContent['fit'], Fit>>,
  Expect<Equal<Extract<ElementContent, { type: 'image' }>['fit'], Fit>>,
  Expect<Equal<SpecRelation['kind'], RelationKind>>,
  Expect<Equal<SpecRelation['algorithm'], string>>,
  Expect<Equal<SpecRelation['render']['strokePattern'], StrokePattern>>,
  Expect<Equal<SpecRelation['render']['markerEnd'], MarkerMode>>,
  Expect<Equal<SpecRelation['render']['crossing'], CrossingPolicy>>,
] = [true, true, true, true, true, true, true, true, true, true, true, true, true];

/** style.ts and node.ts must re-export / consume the vocabulary enums unchanged. */
const styleParity: [
  Expect<Equal<StyleStrokeStyle, StrokeStyle>>,
  Expect<Equal<StyleTextureStyle, TextureStyle>>,
  Expect<Equal<StyleEasing, Easing>>,
  Expect<Equal<StyleMotionTexture, MotionTexture>>,
  Expect<Equal<StyleMotionMood, MotionMood>>,
  Expect<Equal<StyleProfile['visual']['stroke'], StrokeStyle>>,
  Expect<Equal<StyleProfile['visual']['texture'], TextureStyle>>,
  Expect<Equal<StyleProfile['motion']['easing'], Easing>>,
  Expect<Equal<StyleProfile['motion']['texture'], MotionTexture>>,
  Expect<Equal<StyleProfile['motion']['pace'], MotionMood>>,
  Expect<Equal<ResolvedStyleRecipe['stroke'], StrokeStyle>>,
  Expect<Equal<ResolvedStyleRecipe['texture'], TextureStyle>>,
  Expect<Equal<ResolvedStyleRecipe['motionTexture'], MotionTexture>>,
] = [true, true, true, true, true, true, true, true, true, true, true, true, true];

/** A `Fit` value is used to prove the derived type is exported and narrow. */
const fitExample: Fit = 'contain';
/** A `RelationKind` value is used to prove the derived type is exported and narrow. */
const relationExample: RelationKind = 'connect';

describe('vocabulary: single source of truth', () => {
  it('词表类型与各契约模块保持一致', () => {
    expect([...coreParity, ...anchorParity, ...usageParity, ...styleParity].every(Boolean)).toBe(true);
    expect(fitExample).toBe('contain');
    expect(relationExample).toBe('connect');
  });

  it('词表数组均无重复项', () => {
    const arrays: Record<string, readonly string[]> = {
      ELEMENT_KINDS,
      ELEMENT_ROLES,
      ALIGNS,
      FITS,
      ANCHORS,
      MOTION_MOODS,
      MOTION_PRESETS,
      STROKE_STYLES,
      TEXTURE_STYLES,
      EASINGS,
      MOTION_TEXTURES,
      MOTION_TRACK_EASINGS,
      RELATION_KINDS,
      STROKE_PATTERNS,
      MARKER_MODES,
      CROSSING_POLICIES,
      QUANTIZATIONS,
      CAPABILITIES,
      DIAGNOSTIC_PHASES,
      DIAGNOSTIC_SEVERITIES,
      COLOR_TOKENS,
      FONT_TOKENS,
      TEXT_STYLES,
      LAYOUT_MODES,
      FLOW_DIRECTIONS,
      CROSS_ALIGNS,
      MAIN_JUSTIFIES,
      PLACEMENT_ANCHORS,
      SIZE_KEYWORDS,
    };
    for (const [name, values] of Object.entries(arrays)) {
      expect(new Set(values).size, `${name} 存在重复项`).toBe(values.length);
    }
  });

  it('MOTION_PRESETS publishes the explainer motion vocabulary', () => {
    expect([...MOTION_PRESETS].sort()).toEqual([
      'draw', 'fade-in', 'fade-out', 'flash-in', 'move-to', 'pop-in', 'pop-out',
      'pulse', 'slide-in', 'slide-out', 'stagger-in', 'typewriter',
      'word-reveal', 'zoom-to',
    ]);
  });

  it('样式词表取值正确且完整', () => {
    expect([...STROKE_STYLES]).toEqual(['clean', 'rough', 'sketch', 'marker']);
    expect([...TEXTURE_STYLES]).toEqual(['none', 'paper', 'grain']);
    expect([...EASINGS]).toEqual(['smooth', 'springy', 'stepped']);
    expect([...MOTION_TEXTURES]).toEqual(['stable', 'subtle-wobble', 'line-boil']);
  });

  it('算法名常量取值正确', () => {
    expect(CONNECT_ALGORITHM).toBe('connect');
    expect(TIMELINE_DAG_ALGORITHM).toBe('timeline-dag');
  });

  it('ELEMENT_KINDS 与 ElementKind 类型覆盖一致', () => {
    const kinds = ELEMENT_KINDS satisfies readonly ElementKind[];
    const exhaustive: Record<ElementKind, true> = {
      rect: true,
      ellipse: true,
      text: true,
      image: true,
      video: true,
      shape: true,
      path: true,
    };
    expect([...kinds].sort()).toEqual((Object.keys(exhaustive) as ElementKind[]).sort());
  });
});
