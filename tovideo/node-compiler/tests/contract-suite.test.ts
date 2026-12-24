import { describe, expect, it } from 'vitest';

import type { NodeArtifact } from '../src/index.js';
import {
  capabilitySet,
  checkAnimationBackendContract,
  checkRenderBackendContract,
  type AnimationBackend,
  type RenderBackend,
} from '../src/spi/index.js';
import { createFakeAnimationBackend, createFakeRenderBackend } from '../src/testing.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

async function demoArtifact(): Promise<NodeArtifact> {
  const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
  if (!result.ok) throw new Error(result.errors.map((item) => item.code).join(', '));
  return result.artifact;
}

describe('spi contract suite: animation backend', () => {
  it('Fake 动画后端通过共享一致性检查', async () => {
    const artifact = await demoArtifact();
    const backend = createFakeAnimationBackend(['rect', 'text', 'text-metrics', 'svg-path', 'stroke-draw']);
    const result = await checkAnimationBackendContract(backend, artifact);
    expect(result.ok).toBe(true);
    expect(result.diagnostics).toEqual([]);
  });

  it('帧数不一致被检测', async () => {
    const artifact = await demoArtifact();
    const broken: AnimationBackend = {
      capabilities: () => capabilitySet([]),
      createSession: () => ({
        frameCount: artifact.temporal.frameCount + 1,
        seek: () => undefined,
        destroy: () => undefined,
      }),
    };
    const result = await checkAnimationBackendContract(broken, artifact);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SPI_FRAME_COUNT_MISMATCH');
  });

  it('抛错的会话被报告而不是吞掉', async () => {
    const artifact = await demoArtifact();
    const broken: AnimationBackend = {
      capabilities: () => capabilitySet([]),
      createSession: () => {
        throw new Error('boom');
      },
    };
    const result = await checkAnimationBackendContract(broken, artifact);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SPI_ANIMATION_SESSION_FAILED');
  });
});

describe('spi contract suite: render backend', () => {
  it('Fake 渲染后端通过共享一致性检查', async () => {
    const artifact = await demoArtifact();
    const backend = createFakeRenderBackend(artifact.requirements);
    const result = await checkRenderBackendContract(backend, artifact);
    expect(result.ok).toBe(true);
    expect(result.diagnostics).toEqual([]);
  });

  it('缺少能力却宣称成功会被判为静默降级', async () => {
    const artifact = await demoArtifact();
    const lying: RenderBackend = {
      capabilities: () => capabilitySet([]),
      render: async () => ({ ok: true, frameCount: artifact.temporal.frameCount }),
    };
    const result = await checkRenderBackendContract(lying, artifact);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SPI_SILENT_DEGRADATION');
  });

  it('失败结果缺少诊断被检测', async () => {
    const artifact = await demoArtifact();
    const backend: RenderBackend = {
      capabilities: () => capabilitySet(artifact.requirements),
      render: async () => ({ ok: false, frameCount: 0 }),
    };
    const result = await checkRenderBackendContract(backend, artifact);
    expect(result.ok).toBe(false);
    expect(result.diagnostics.map((item) => item.code)).toContain('SPI_ERROR_MISSING');
  });
});
