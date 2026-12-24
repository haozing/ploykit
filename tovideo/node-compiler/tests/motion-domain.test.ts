import { describe, expect, it } from 'vitest';

import { clampMotionTrack, type MotionTrack } from '../src/contract/motion.js';
import { type CompileResult, type NodeArtifact } from '../src/index.js';
import { validateMotionPlan } from '../src/solver/pipeline/validate.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

/**
 * Keyframes live on the renderable frame domain `[0, frameCount - 1]`.
 * `frameCount` is a count, not an index: a preset that closes its track on the
 * window end may land exactly on `frameCount` when the window ends with the
 * scene, and that key must move to the last renderable frame. The host loader
 * enforces `< frameCount`; the core now agrees with it.
 */

function track(keys: ReadonlyArray<[number, number]>): MotionTrack {
  return {
    target: 'body.scaleX',
    keys: keys.map(([frame, value]) => ({ frame, value })),
    before: 'hold',
    after: 'hold',
    easing: 'linear',
  };
}

describe('clampMotionTrack: 渲染帧域 [0, frameCount-1]', () => {
  it('域内的关键帧原样返回，不做任何改写', () => {
    const input = track([[0, 1], [8, 1.06], [14, 1]]);
    expect(clampMotionTrack(input, 15)).toBe(input);
  });

  it('落在 frameCount 上的收尾关键帧移到最后一帧', () => {
    expect(clampMotionTrack(track([[0, 1], [8, 1.06], [15, 1]]), 15).keys).toEqual([
      { frame: 0, value: 1 },
      { frame: 8, value: 1.06 },
      { frame: 14, value: 1 },
    ]);
  });

  it('钳制后撞帧时后一个关键帧胜出，保住运动终值', () => {
    expect(clampMotionTrack(track([[0, 1], [14, 1.06], [15, 1]]), 15).keys).toEqual([
      { frame: 0, value: 1 },
      { frame: 14, value: 1 },
    ]);
  });

  it('负帧钳到 0，越界的多帧折叠为最后一帧', () => {
    expect(clampMotionTrack(track([[-3, 0], [5, 1], [20, 0.5]]), 10).keys).toEqual([
      { frame: 0, value: 0 },
      { frame: 5, value: 1 },
      { frame: 9, value: 0.5 },
    ]);
  });
});

describe('validateMotionPlan: 与宿主同一条边界', () => {
  const input = {
    frameCount: 15,
    elementIds: ['body'],
    instanceIds: [],
    relationIds: [],
  };

  it('关键帧等于 frameCount 报 MOTION_KEY_OUT_OF_RANGE', () => {
    const codes = validateMotionPlan({ ...input, plan: { frameCount: 15, tracks: [track([[0, 1], [15, 1]])] } })
      .map((item) => item.code);
    expect(codes).toContain('MOTION_KEY_OUT_OF_RANGE');
  });

  it('最后一帧 frameCount-1 合法', () => {
    expect(validateMotionPlan({ ...input, plan: { frameCount: 15, tracks: [track([[0, 1], [14, 1]])] } }))
      .toEqual([]);
  });
});

describe('compile: 产物里不再有越界关键帧', () => {
  const INTENT = {
    specVersion: '5',
    nodeId: 'pulse-domain',
    layout: { mode: 'free' },
    children: [{
      id: 'body',
      type: 'rect',
      frame: { x: 40, y: 60, width: 160, height: 140 },
      fill: '#4a90e2',
      role: 'data',
    }],
    // Window [0, 15] ends with the scene: pulse would close on frame 15.
    motions: [{ id: 'beat', preset: 'pulse', target: 'body', duration: { frames: 15 } }],
    timeline: { end: 15 },
  } as const;

  function ok(result: CompileResult): NodeArtifact {
    if (!result.ok) throw new Error(result.errors.map((item) => `${item.code}: ${item.message}`).join(', '));
    return result.artifact;
  }

  it('内置 pulse 在 15 帧场景上把末键收到第 14 帧', async () => {
    const artifact = ok(await makeCompiler().compile(INTENT, BASE_CONTEXT));

    expect(artifact.temporal.frameCount).toBe(15);
    expect(artifact.motion.tracks.length).toBeGreaterThan(0);
    for (const trackItem of artifact.motion.tracks) {
      for (const key of trackItem.keys) {
        expect(key.frame).toBeGreaterThanOrEqual(0);
        expect(key.frame).toBeLessThan(artifact.motion.frameCount);
      }
    }
    const scaleX = artifact.motion.tracks.find((item) => item.target === 'body.scaleX');
    expect(scaleX?.keys.map((key) => key.frame)).toEqual([0, 8, 14]);
    expect(scaleX?.keys[scaleX.keys.length - 1]?.value).toBe(1);
  });
});
