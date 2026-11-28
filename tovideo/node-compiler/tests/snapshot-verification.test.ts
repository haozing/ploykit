import { describe, expect, it } from 'vitest';

import { createNodeCompiler, type CompileResult } from '../src/index.js';
import {
  type AssetProvider,
  type MeasurementProvider,
  type MeasurementRequest,
  type MeasurementSnapshot,
  type Outcome,
  type PreparedAssetSnapshot,
} from '../src/spi/index.js';
import { createFakeAssetProvider, createFakeMeasurementProvider } from '../src/testing.js';
import { BASE_CONTEXT } from './helpers.js';

const TEXT_INTENT = {
  specVersion: '5',
  nodeId: 'snapshot-verification',
  layout: { mode: 'free' },
  children: [
    { id: 'panel', type: 'rect', frame: { x: 40, y: 40, width: 320, height: 160 }, fill: '#dbeafe' },
    // 17 body chars measured at 272px wrap to two lines (67.2px); the frame
    // must hold both line boxes or the text is glyph-clipped (TEXT_TRUNCATED).
    { id: 'caption', type: 'text', text: '快照校验：字体度量必须绑定请求', frame: { x: 64, y: 64, width: 272, height: 80 }, textStyle: 'body' },
  ],
} as const;

const IMAGE_INTENT = {
  specVersion: '5',
  nodeId: 'asset-snapshot-verification',
  layout: { mode: 'free' },
  children: [
    { id: 'logo', type: 'image', asset: 'logo', frame: { x: 40, y: 40, width: 200, height: 100 } },
  ],
} as const;

const MIXED_INTENT = {
  specVersion: '5',
  nodeId: 'snapshot-verification-ok',
  layout: { mode: 'free' },
  children: [
    { id: 'panel', type: 'rect', frame: { x: 40, y: 40, width: 320, height: 160 }, fill: '#dbeafe' },
    { id: 'caption', type: 'text', text: '正常快照可以编译', frame: { x: 64, y: 64, width: 272, height: 40 }, textStyle: 'body' },
    { id: 'logo', type: 'image', asset: 'logo', frame: { x: 600, y: 300, width: 200, height: 100 } },
  ],
} as const;

function assetErrorCodes(result: CompileResult): string[] {
  return result.ok ? [] : result.errors.map((item) => item.code);
}

function assetErrorPaths(result: CompileResult): string[] {
  return result.ok ? [] : result.errors.map((item) => item.path);
}

function compileWith(assets: AssetProvider, measurements: MeasurementProvider) {
  return createNodeCompiler({ services: { assets, measurements } });
}

/** Delegates to the fake, then lets a test tamper with the returned snapshot. */
function tamperingMeasurementProvider(
  transform: (snapshot: MeasurementSnapshot, request: MeasurementRequest) => MeasurementSnapshot,
): MeasurementProvider {
  const fake = createFakeMeasurementProvider();
  return {
    identity: () => fake.identity(),
    async measure(request: MeasurementRequest): Promise<Outcome<MeasurementSnapshot>> {
      const outcome = await fake.measure(request);
      if (!outcome.ok) return outcome;
      return { ok: true, value: transform(outcome.value, request), diagnostics: outcome.diagnostics };
    },
  };
}

describe('context: 资产快照绑定', () => {
  it('快照缺少请求的资产 id 时编译失败', async () => {
    const driftingProvider: AssetProvider = {
      prepare(): Promise<Outcome<PreparedAssetSnapshot>> {
        return Promise.resolve({
          ok: true,
          value: { hash: 'asset-snapshot-hash', requestedIds: [], assets: {} },
          diagnostics: [],
        });
      },
    };
    const compiler = compileWith(driftingProvider, createFakeMeasurementProvider());
    const result = await compiler.compile(IMAGE_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    expect(assetErrorCodes(result)).toContain('ASSET_SNAPSHOT_MISMATCH');
    expect(assetErrorPaths(result)).toContain('$.assets');
    expect(assetErrorPaths(result)).toContain('$.assets.logo');
  });

  it('snapshotRef 与请求不一致时编译失败', async () => {
    const pinnedProvider: AssetProvider = {
      prepare(input): Promise<Outcome<PreparedAssetSnapshot>> {
        return Promise.resolve({
          ok: true,
          value: {
            hash: 'asset-snapshot-hash',
            requestedIds: [...input.assetIds].sort(),
            snapshotRef: 'pin-other',
            assets: {
              logo: {
                assetId: 'logo',
                mimeType: 'image/png',
                hash: 'logo-hash',
                status: 'ready',
                intrinsicSize: { width: 200, height: 100 },
              },
            },
          },
          diagnostics: [],
        });
      },
    };
    const compiler = compileWith(pinnedProvider, createFakeMeasurementProvider());
    const result = await compiler.compile(IMAGE_INTENT, { ...BASE_CONTEXT, assetSnapshotRef: 'pin-requested' });
    expect(result.ok).toBe(false);
    expect(assetErrorCodes(result)).toContain('ASSET_SNAPSHOT_MISMATCH');
    if (result.ok) return;
    const diagnostic = result.errors.find((item) => item.code === 'ASSET_SNAPSHOT_MISMATCH');
    expect(diagnostic?.path).toBe('$.assets');
    expect(diagnostic?.detail).toContain('pin-requested');
  });
});

describe('context: measurement identity provenance', () => {
  it('provider identity 写入 provenance，snapshot 回显同一身份', async () => {
    const fake = createFakeMeasurementProvider();
    const result = await compileWith(createFakeAssetProvider({}), fake).compile(TEXT_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.provenance.measurement).toEqual(fake.identity());
  });

  it('provider.identity 与 snapshot.provider 不一致时拒绝', async () => {
    const fake = createFakeMeasurementProvider();
    const drifting: MeasurementProvider = {
      identity: () => ({ id: 'declared-provider', version: '1', fontFingerprint: 'font-a' }),
      async measure(request) {
        const outcome = await fake.measure(request);
        if (!outcome.ok) return outcome;
        return {
          ok: true,
          value: {
            ...outcome.value,
            provider: { id: 'other-provider', version: '1', fontFingerprint: 'font-b' },
          },
          diagnostics: outcome.diagnostics,
        };
      },
    };
    const result = await compileWith(createFakeAssetProvider({}), drifting).compile(TEXT_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    expect(assetErrorCodes(result)).toContain('MEASUREMENT_IDENTITY_MISMATCH');
    expect(assetErrorPaths(result)).toContain('$.measurements.provider');
  });

  it('identity() 返回非法形状时给出 MEASUREMENT_PROVIDER_INVALID', async () => {
    const fake = createFakeMeasurementProvider();
    const malformed: MeasurementProvider = {
      identity: () => ({ id: '', version: '1', fontFingerprint: 'font' }),
      measure: (request) => fake.measure(request),
    };
    const result = await compileWith(createFakeAssetProvider({}), malformed).compile(TEXT_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    expect(assetErrorCodes(result)).toContain('MEASUREMENT_PROVIDER_INVALID');
  });

  it('snapshot 缺少 provider 字段时被 shape 校验拒绝', async () => {
    const tampering = tamperingMeasurementProvider((snapshot) => {
      const clone: Partial<MeasurementSnapshot> = { ...snapshot };
      delete clone.provider;
      return clone as MeasurementSnapshot;
    });
    const result = await compileWith(createFakeAssetProvider({}), tampering).compile(TEXT_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    expect(assetErrorCodes(result)).toContain('MEASUREMENT_SNAPSHOT_INVALID');
  });
});

describe('context: 测量快照绑定', () => {
  it('fontSize 与请求不一致时编译失败', async () => {
    const tampering = tamperingMeasurementProvider((snapshot) => {
      const caption = snapshot.texts.caption;
      if (caption === undefined) return snapshot;
      return {
        ...snapshot,
        texts: { ...snapshot.texts, caption: { ...caption, fontSize: caption.fontSize + 4 } },
      };
    });
    const compiler = compileWith(createFakeAssetProvider({}), tampering);
    const result = await compiler.compile(TEXT_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    const codes = assetErrorCodes(result);
    expect(codes).toContain('MEASUREMENT_METRICS_MISMATCH');
    expect(codes).not.toContain('MEASUREMENT_CONTEXT_MISMATCH');
  });

  it('contextHash 被篡改时编译失败', async () => {
    const tampering = tamperingMeasurementProvider((snapshot) => ({
      ...snapshot,
      contextHash: `${snapshot.contextHash}-tampered`,
    }));
    const compiler = compileWith(createFakeAssetProvider({}), tampering);
    const result = await compiler.compile(TEXT_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    const codes = assetErrorCodes(result);
    expect(codes).toContain('MEASUREMENT_CONTEXT_MISMATCH');
    expect(codes).not.toContain('MEASUREMENT_METRICS_MISMATCH');
  });

  it('正常的 Fake Provider 下编译成功', async () => {
    const compiler = compileWith(
      createFakeAssetProvider({
        assets: { logo: { mimeType: 'image/png', intrinsicSize: { width: 120, height: 60 } } },
      }),
      createFakeMeasurementProvider(),
    );
    const result = await compiler.compile(MIXED_INTENT, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.artifact.assets.map((asset) => asset.assetId)).toEqual(['logo']);
  });
});
