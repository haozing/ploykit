import { describe, expect, it } from 'vitest';

import { assertJsonSafe, type NodeArtifact } from '../src/index.js';
import { measurementContextKey, type MeasurementRequest } from '../src/spi/index.js';
import {
  createFakeAnimationBackend,
  createFakeAssetProvider,
  createFakeMeasurementProvider,
  createFakeRenderBackend,
  createIdentityAssetResolver,
} from '../src/testing.js';
import { BASE_CONTEXT, DEMO_INTENT, makeCompiler } from './helpers.js';

async function demoArtifact(): Promise<NodeArtifact> {
  const result = await makeCompiler().compile(DEMO_INTENT, BASE_CONTEXT);
  if (!result.ok) throw new Error(result.errors.map((item) => item.code).join(', '));
  return result.artifact;
}

describe('spi: asset provider contract', () => {
  it('并发 prepare 共享同一份快照', async () => {
    const provider = createFakeAssetProvider({
      assets: { logo: { mimeType: 'image/png', intrinsicSize: { width: 200, height: 100 } } },
    });
    const [first, second] = await Promise.all([
      provider.prepare({ assetIds: ['logo'] }),
      provider.prepare({ assetIds: ['logo'] }),
    ]);
    expect(first.ok && second.ok).toBe(true);
    if (!first.ok || !second.ok) return;
    expect(first.value).toEqual(second.value);
    expect(first.value.requestedIds).toEqual(['logo']);
    expect(first.value.snapshotRef).toBeUndefined();
    expect(first.value.assets.logo?.status).toBe('ready');
    expect(first.value.assets.logo?.intrinsicSize).toEqual({ width: 200, height: 100 });
  });

  it('快照回显 snapshotRef，便于核心校验请求身份', async () => {
    const provider = createFakeAssetProvider({
      assets: { logo: { mimeType: 'image/png', intrinsicSize: { width: 200, height: 100 } } },
    });
    const outcome = await provider.prepare({ assetIds: ['logo'], snapshotRef: 'pin-2026' });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.requestedIds).toEqual(['logo']);
    expect(outcome.value.snapshotRef).toBe('pin-2026');
  });

  it('未知资产以 failed 记录返回，而不是假装就绪', async () => {
    const provider = createFakeAssetProvider({});
    const outcome = await provider.prepare({ assetIds: ['ghost'] });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.assets.ghost?.status).toBe('failed');
    expect(outcome.value.assets.ghost?.failureReason).toContain('Unknown asset');
  });
});

describe('spi: measurement provider contract', () => {
  it('Unicode 与长文本真实换行，宽度不超过约束', async () => {
    const provider = createFakeMeasurementProvider();
    const request: MeasurementRequest = {
      viewport: { width: 200, height: 100 },
      frameRate: { numerator: 30, denominator: 1 },
      styleRef: { name: 'default', version: '1' },
      texts: [{
        elementId: 't',
        text: '你好世界 hello world',
        fontSize: 16,
        fontFamily: 'sans-serif',
        lineHeight: 1.2,
        maxWidth: 48,
        align: 'left',
      }],
    };
    const outcome = await provider.measure(request);
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    // contextHash 是 Provider 与核心共享的请求身份，必须来自同一个纯函数。
    expect(outcome.value.contextHash).toBe(measurementContextKey(request));
    const measured = outcome.value.texts.t;
    expect(measured).toBeDefined();
    expect(measured?.lines.length).toBeGreaterThan(1);
    expect(measured?.lines.every((line) => line.width <= 48)).toBe(true);
    expect(measured?.height).toBeGreaterThan(0);
  });

  it('空文本得到零尺寸而不是抛错', async () => {
    const provider = createFakeMeasurementProvider();
    const outcome = await provider.measure({
      viewport: { width: 200, height: 100 },
      frameRate: { numerator: 30, denominator: 1 },
      styleRef: { name: 'default', version: '1' },
      texts: [{ elementId: 'empty', text: '', fontSize: 16, fontFamily: 'sans-serif', lineHeight: 1.2, maxWidth: 100, align: 'left' }],
    });
    expect(outcome.ok).toBe(true);
    if (!outcome.ok) return;
    expect(outcome.value.texts.empty).toMatchObject({ width: 0, height: 0, lines: [] });
  });
});

describe('spi: animation backend', () => {
  it('同一帧重复求值一致，随机 seek 可重放', async () => {
    const artifact = await demoArtifact();
    const backend = createFakeAnimationBackend(['rect', 'text', 'text-metrics', 'svg-path', 'stroke-draw']);
    const session = backend.createSession({
      artifact,
      target: {},
      assets: createIdentityAssetResolver(),
    });

    session.seek(6);
    const first = session.sample();
    session.seek(6);
    const second = session.sample();
    expect(second).toEqual(first);
    expect(first['card-a.opacity']).toBeCloseTo(0.5, 10);

    session.seek(18);
    const atDraw = session.sample();
    expect(atDraw['card-a.opacity']).toBe(1);
    expect(atDraw['flow.progress']).toBeCloseTo(0.4, 10);

    session.seek(0);
    expect(session.sample()['flow.progress']).toBe(0);
    expect(() => session.seek(91)).toThrow(RangeError);  });
});

describe('spi: render backend', () => {
  it('能力完整时读取 Artifact 并返回帧数', async () => {
    const artifact = await demoArtifact();
    const backend = createFakeRenderBackend(['rect', 'text', 'text-metrics', 'svg-path', 'stroke-draw']);
    const result = await backend.render({ artifact, target: {}, assets: createIdentityAssetResolver() });
    expect(result).toEqual({ ok: true, frameCount: 90 });
  });

  it('能力不足时显式拒绝，不静默降级', async () => {
    const artifact = await demoArtifact();
    const backend = createFakeRenderBackend(['rect', 'text', 'text-metrics', 'svg-path']);
    const result = await backend.render({ artifact, target: {}, assets: createIdentityAssetResolver() });
    expect(result.ok).toBe(false);
    expect(result.error?.code).toBe('SPI_UNSUPPORTED_CAPABILITY');
    expect(result.error?.message).toContain('stroke-draw');
  });

  it('Artifact 不含函数、Target 或后端对象', async () => {
    const artifact = await demoArtifact();
    expect(() => assertJsonSafe(artifact)).not.toThrow();
  });
});
