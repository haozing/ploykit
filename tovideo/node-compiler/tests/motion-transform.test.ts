import { describe, expect, it } from 'vitest';

import {
  MOTION_DEFAULTS,
  MOTION_PROPERTIES,
  MOTION_TRANSFORM_ORIGIN,
  MOTION_TRANSFORM_ORDER,
  MOTION_TRANSFORM_PROPERTIES,
  composeMotionTransform,
  parseMotionTarget,
  sampleMotionPlan,
  sampleMotionTrack,
  unsupportedMotionTracks,
  type MotionPlan,
  type MotionSample,
  type MotionTrack,
  type NodeArtifact,
} from '../src/index.js';
import { validateArtifact } from '../src/artifacts.js';
import { validateMotionPlan } from '../src/solver/pipeline/validate.js';
import { interpolateTransformKeyframes, transformKeyframes } from '../backend-waapi/motion.js';
import { renderArtifactToSvg } from '../renderer/svg.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

/** Element `card-a` in DEMO_INTENT: x=80 y=160 w=320 h=200. */
const CARD_CENTER = { x: 240, y: 260 };

function track(target: string, keys: Array<[number, number]>): MotionTrack {
  return {
    target,
    keys: keys.map(([frame, value]) => ({ frame, value })),
    before: 'hold',
    after: 'hold',
    easing: 'linear',
  };
}

/**
 * Transform fixture: all keys land on frame 12 so frame 0 is the identity,
 * frame 12 is the target, and frames 13..90 hold the target value.
 */
const TRANSFORM_TRACKS: MotionTrack[] = [
  track('card-a.translateX', [[0, 0], [12, 20]]),
  track('card-a.translateY', [[0, 0], [12, -8]]),
  track('card-a.scaleX', [[0, 1], [12, 1.1]]),
  track('card-a.scaleY', [[0, 1], [12, 0.9]]),
  track('card-a.rotation', [[0, 0], [12, 6]]),
];

function samplePlan(): MotionPlan {
  return {
    frameCount: 90,
    tracks: [
      track('panel.translateX', [[0, 0], [12, 20]]),
      track('panel.translateY', [[0, 0], [12, -8]]),
      track('panel.scaleX', [[0, 1], [12, 1.1]]),
      track('panel.scaleY', [[0, 1], [12, 0.9]]),
      track('panel.rotation', [[0, 0], [12, 6]]),
      track('panel.opacity', [[0, 0], [12, 1]]),
    ],
  };
}

async function transformArtifact(): Promise<NodeArtifact> {
  const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
  if (!result.ok) throw new Error(`expected ok, got ${result.errors.map((item) => item.code).join(', ')}`);
  const artifact = JSON.parse(JSON.stringify(result.artifact)) as NodeArtifact;
  artifact.motion.tracks.push(...JSON.parse(JSON.stringify(TRANSFORM_TRACKS)) as MotionTrack[]);
  if (!artifact.requirements.includes('affine-transform')) {
    artifact.requirements.push('affine-transform');
  }
  return artifact;
}

/** Extracts the dynamic (center-relative) transform group the SVG backend emits. */
function dynamicTransform(svg: string): string | undefined {
  return svg.match(/<g transform="([^"]*rotate\([^"]*\)[^"]*)">/u)?.[1];
}

describe('motion ABI: property vocabulary and defaults', () => {
  it('publishes the closed MotionProperty set in protocol order', () => {
    expect([...MOTION_PROPERTIES]).toEqual([
      'opacity',
      'progress',
      'translateX',
      'translateY',
      'scaleX',
      'scaleY',
      'rotation',
    ]);
    expect([...MOTION_TRANSFORM_PROPERTIES]).toEqual([
      'translateX',
      'translateY',
      'scaleX',
      'scaleY',
      'rotation',
    ]);
  });

  it('fixes the transform origin and composition order in the protocol', () => {
    expect(MOTION_TRANSFORM_ORIGIN).toBe('center');
    expect([...MOTION_TRANSFORM_ORDER]).toEqual(['translate', 'rotate', 'scale']);
  });

  it('用协议默认值填补缺失的属性', () => {
    expect(MOTION_DEFAULTS).toEqual({
      opacity: 1,
      progress: 1,
      translateX: 0,
      translateY: 0,
      scaleX: 1,
      scaleY: 1,
      rotation: 0,
    });
    expect(sampleMotionPlan({ frameCount: 10, tracks: [] }, 'panel', 5)).toEqual(MOTION_DEFAULTS);
    expect(sampleMotionPlan({ frameCount: 10, tracks: [] }, 'panel', 5)).not.toBe(MOTION_DEFAULTS);
  });

  it('parses a track target into base id and closed property', () => {
    expect(parseMotionTarget('card-a.translateX')).toEqual({ base: 'card-a', property: 'translateX' });
    expect(parseMotionTarget('a.b.rotation')).toEqual({ base: 'a.b', property: 'rotation' });
    expect(parseMotionTarget('card-a.bogus')).toBeUndefined();
    expect(parseMotionTarget('card-a.rotate')).toBeUndefined();
    expect(parseMotionTarget('opacity')).toBeUndefined();
    expect(parseMotionTarget('card-a.')).toBeUndefined();
  });

  it('unsupportedMotionTracks 暴露后端未实现的属性', () => {
    const plan = samplePlan();
    const unsupported = unsupportedMotionTracks(plan, ['opacity', 'progress']);
    expect(unsupported.map((item) => item.target)).toEqual([
      'panel.translateX',
      'panel.translateY',
      'panel.scaleX',
      'panel.scaleY',
      'panel.rotation',
    ]);
    expect(unsupportedMotionTracks(plan, MOTION_PROPERTIES)).toEqual([]);
  });
});

describe('motion sampler: hold semantics', () => {
  it('在首帧、中间帧、末帧返回线性插值', () => {
    const plan = samplePlan();
    expect(sampleMotionPlan(plan, 'panel', 0)).toEqual({
      opacity: 0, progress: 1, translateX: 0, translateY: 0, scaleX: 1, scaleY: 1, rotation: 0,
    });
    expect(sampleMotionPlan(plan, 'panel', 6)).toEqual({
      opacity: 0.5, progress: 1, translateX: 10, translateY: -4, scaleX: 1.05, scaleY: 0.95, rotation: 3,
    });
    expect(sampleMotionPlan(plan, 'panel', 12)).toMatchObject({
      translateX: 20, scaleX: 1.1, opacity: 1, translateY: -8, scaleY: 0.9, rotation: 6,
    });
    expect(sampleMotionPlan(plan, 'panel', 45)).toEqual({
      opacity: 1, progress: 1, translateX: 20, translateY: -8, scaleX: 1.1, scaleY: 0.9, rotation: 6,
    });
  });

  it('before/after 都保持端值，包括超出 plan extents 的帧', () => {
    const plan = samplePlan();
    expect(sampleMotionPlan(plan, 'panel', -20)).toEqual({
      opacity: 0, progress: 1, translateX: 0, translateY: 0, scaleX: 1, scaleY: 1, rotation: 0,
    });
    expect(sampleMotionPlan(plan, 'panel', 90)).toEqual({
      opacity: 1, progress: 1, translateX: 20, translateY: -8, scaleX: 1.1, scaleY: 0.9, rotation: 6,
    });
    expect(sampleMotionPlan(plan, 'panel', 10_000)).toEqual(sampleMotionPlan(plan, 'panel', 90));
  });

  it('track 的首个 key 晚于当前帧时保持首值', () => {
    const late: MotionPlan = {
      frameCount: 90,
      tracks: [track('panel.scaleX', [[30, 0.5], [60, 1.5]])],
    };
    expect(sampleMotionTrack(late.tracks[0] as MotionTrack, 10)).toBe(0.5);
    expect(sampleMotionTrack(late.tracks[0] as MotionTrack, 45)).toBe(1);
    expect(sampleMotionTrack(late.tracks[0] as MotionTrack, 90)).toBe(1.5);
  });

  it('空 keys 的 track 返回协议默认值', () => {
    expect(sampleMotionTrack({
      target: 'panel.opacity', keys: [], before: 'hold', after: 'hold', easing: 'linear',
    }, 5)).toBe(1);
    expect(sampleMotionPlan({
      frameCount: 10,
      tracks: [{ target: 'panel.rotation', keys: [], before: 'hold', after: 'hold', easing: 'linear' }],
    }, 'panel', 5).rotation).toBe(0);
  });

  it('非 linear easing 显式失败而不是猜测曲线', () => {
    const trackWithSpring = {
      target: 'panel.opacity',
      keys: [{ frame: 0, value: 0 }, { frame: 10, value: 1 }],
      before: 'hold' as const,
      after: 'hold' as const,
      easing: 'springy' as unknown as 'linear',
    };
    expect(() => sampleMotionTrack(trackWithSpring, 5)).toThrow(/easing/i);
  });
});

describe('motion transform composition: center origin, fixed order', () => {
  const sample: MotionSample = {
    opacity: 1, progress: 1, translateX: 20, translateY: -8, scaleX: 1.1, scaleY: 0.9, rotation: 6,
  };

  it('identity 在两种后端都不产生变换', () => {
    expect(composeMotionTransform({ ...MOTION_DEFAULTS }, CARD_CENTER, 'svg')).toBe('');
    expect(composeMotionTransform({ ...MOTION_DEFAULTS }, CARD_CENTER, 'css')).toBe('none');
  });

  it('SVG 变换围绕 frame 中心并按 translate → rotate → scale 合成', () => {
    expect(composeMotionTransform(sample, CARD_CENTER, 'svg'))
      .toBe('translate(260 252) rotate(6) scale(1.1 0.9) translate(-240 -260)');
  });

  it('CSS/WAAPI 变换只差单位，几何顺序与中心完全相同', () => {
    expect(composeMotionTransform(sample, CARD_CENTER, 'css'))
      .toBe('translate(260px, 252px) rotate(6deg) scale(1.1, 0.9) translate(-240px, -260px)');
  });

  it('不产生 -0 或指数记法', () => {
    expect(composeMotionTransform(
      { ...MOTION_DEFAULTS, translateX: -0, rotation: 0 },
      { x: 0, y: 0 },
      'svg',
    )).toBe('');
    expect(composeMotionTransform(
      { ...MOTION_DEFAULTS, translateX: 1e-7 },
      { x: 10, y: 20 },
      'svg',
    )).toBe('translate(10.0000001 20) rotate(0) scale(1 1) translate(-10 -20)');
  });
});

describe('solver pipeline: transform plan validation', () => {
  const ids = { elementIds: ['panel'], instanceIds: ['child'], relationIds: ['flow'] };

  it('接受闭集内的 transform track', () => {
    expect(validateMotionPlan({ plan: samplePlan(), frameCount: 90, ...ids })).toEqual([]);
  });

  it('拒绝未知属性', () => {
    const plan: MotionPlan = { frameCount: 90, tracks: [track('panel.skewY', [[0, 0], [12, 3]])] };
    expect(validateMotionPlan({ plan, frameCount: 90, ...ids }).map((item) => item.code))
      .toContain('MOTION_TARGET_PROPERTY_UNKNOWN');
  });

  it('scaleX/scaleY <= 0 是策略违规', () => {
    for (const target of ['panel.scaleX', 'panel.scaleY']) {
      const plan: MotionPlan = { frameCount: 90, tracks: [track(target, [[0, 0], [12, 1]])] };
      expect(validateMotionPlan({ plan, frameCount: 90, ...ids }).map((item) => item.code))
        .toContain('MOTION_SCALE_INVALID');
    }
  });

  it('transform 不能指向 relation，未知对象也不能指向', () => {
    const relationPlan: MotionPlan = { frameCount: 90, tracks: [track('flow.translateX', [[0, 0], [12, 3]])] };
    expect(validateMotionPlan({ plan: relationPlan, frameCount: 90, ...ids }).map((item) => item.code))
      .toContain('MOTION_TARGET_KIND');
    const ghostPlan: MotionPlan = { frameCount: 90, tracks: [track('ghost.rotation', [[0, 0], [12, 3]])] };
    expect(validateMotionPlan({ plan: ghostPlan, frameCount: 90, ...ids }).map((item) => item.code))
      .toContain('MOTION_TARGET_MISSING');
  });

  it('非有限值仍被拒绝', () => {
    const plan: MotionPlan = {
      frameCount: 90,
      tracks: [track('panel.rotation', [[0, 0], [12, Number.NaN]])],
    };
    expect(validateMotionPlan({ plan, frameCount: 90, ...ids }).map((item) => item.code))
      .toContain('MOTION_INVALID_KEY');
  });
});

describe('SVG backend: dynamic transform is composed per frame, layout stays static', () => {
  it('frame 0 是 identity，frame 12 达到目标，之后 hold', async () => {
    const artifact = await transformArtifact();
    expect(validateArtifact(artifact)).toEqual([]);

    expect(dynamicTransform(renderArtifactToSvg(artifact, 0))).toBeUndefined();
    expect(dynamicTransform(renderArtifactToSvg(artifact, 6))
      ?? null).toBe('translate(250 256) rotate(3) scale(1.05 0.95) translate(-240 -260)');
    expect(dynamicTransform(renderArtifactToSvg(artifact, 12))
      ?? null).toBe('translate(260 252) rotate(6) scale(1.1 0.9) translate(-240 -260)');
    expect(dynamicTransform(renderArtifactToSvg(artifact, 45))
      ?? null).toBe('translate(260 252) rotate(6) scale(1.1 0.9) translate(-240 -260)');
    expect(dynamicTransform(renderArtifactToSvg(artifact, 89))
      ?? null).toBe('translate(260 252) rotate(6) scale(1.1 0.9) translate(-240 -260)');
  });

  it('静态 frame 不被逐帧重排', async () => {
    const artifact = await transformArtifact();
    const staticBox = 'x="80" y="160" width="320" height="200"';
    for (const frame of [0, 6, 12, 45, 89]) {
      expect(renderArtifactToSvg(artifact, frame)).toContain(staticBox);
    }
  });
});

describe('WAAPI backend: keyframes reproduce the sampler for forward/backward/random seeks', () => {
  it('keyframe 边界覆盖全部 transform key 与 plan extents', async () => {
    const artifact = await transformArtifact();
    const keyframes = transformKeyframes(artifact.motion, 'card-a', artifact.temporal.frameCount, CARD_CENTER);
    expect(keyframes).not.toBeNull();
    expect(keyframes?.map((item) => item.frame)).toEqual([0, 12, 90]);
    expect(keyframes?.map((item) => item.offset)).toEqual([0, 12 / 90, 1]);
    expect(keyframes?.[1]?.transform)
      .toBe('translate(260px, 252px) rotate(6deg) scale(1.1, 0.9) translate(-240px, -260px)');
  });

  it('显式 seek 在首/中/末与超出 extents 时都与协议采样一致', async () => {
    const artifact = await transformArtifact();
    const keyframes = transformKeyframes(artifact.motion, 'card-a', artifact.temporal.frameCount, CARD_CENTER);
    if (keyframes === null) throw new Error('expected transform keyframes');
    for (const frame of [0, 6, 12, 45, 89, 90, 200]) {
      expect(interpolateTransformKeyframes(keyframes, frame))
        .toEqual(sampleMotionPlan(artifact.motion, 'card-a', frame));
    }
  });

  it('随机顺序 seek 与顺序 seek 结果一致', async () => {
    const artifact = await transformArtifact();
    const keyframes = transformKeyframes(artifact.motion, 'card-a', artifact.temporal.frameCount, CARD_CENTER);
    if (keyframes === null) throw new Error('expected transform keyframes');
    const order = [89, 0, 45, 12, 6, 12, 0, 45];
    const forward = new Map<number, MotionSample>();
    for (const frame of [...order].sort((left, right) => left - right)) {
      forward.set(frame, interpolateTransformKeyframes(keyframes, frame));
    }
    for (const frame of order) {
      expect(interpolateTransformKeyframes(keyframes, frame)).toEqual(forward.get(frame));
    }
  });

  it('无 transform track 或恒等 track 不产生动画', () => {
    expect(transformKeyframes({ frameCount: 90, tracks: [] }, 'card-a', 90, CARD_CENTER)).toBeNull();
    expect(transformKeyframes({
      frameCount: 90,
      tracks: [track('card-a.translateX', [[0, 0], [12, 0]])],
    }, 'card-a', 90, CARD_CENTER)).toBeNull();
  });
});

describe('两个后端在首/中/末帧与随机 seek 后语义值一致', () => {
  it('SVG 的 transform 与 WAAPI keyframe 插值逐帧相同', async () => {
    const artifact = await transformArtifact();
    const keyframes = transformKeyframes(artifact.motion, 'card-a', artifact.temporal.frameCount, CARD_CENTER);
    if (keyframes === null) throw new Error('expected transform keyframes');
    for (const frame of [0, 45, 6, 89, 12, 0]) {
      const waapiSample = interpolateTransformKeyframes(keyframes, frame);
      expect(waapiSample).toEqual(sampleMotionPlan(artifact.motion, 'card-a', frame));
      const expectedSvg = composeMotionTransform(waapiSample, CARD_CENTER, 'svg');
      expect(dynamicTransform(renderArtifactToSvg(artifact, frame)) ?? '').toBe(expectedSvg);
    }
  });
});
