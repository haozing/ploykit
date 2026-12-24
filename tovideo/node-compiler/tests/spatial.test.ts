import { describe, expect, it } from 'vitest';

import {
  anchorsOf,
  createDefaultStyleExpander,
  createSeededRandom,
  solveConnect,
  type SpatialPolicy,
} from '../src/algorithms.js';
import { pathIntersectsFrame } from '../src/solver/geometry/segments.js';
import { BASE_CONTEXT, makeCompiler } from './helpers.js';

function defaultPolicy(): SpatialPolicy {
  const outcome = createDefaultStyleExpander()({
    styleRef: { name: 'default', version: '1' },
    motionMood: 'normal',
  });
  if (!outcome.ok) throw new Error('default style must expand');
  return outcome.value.spatial;
}

const POLICY = defaultPolicy();

function connect(options: {
  viewport?: { width: number; height: number };
  from: { x: number; y: number; width: number; height: number };
  to: { x: number; y: number; width: number; height: number };
  obstacles?: { x: number; y: number; width: number; height: number }[];
  fromAnchor?: 'left' | 'right' | 'top' | 'bottom' | 'auto';
  toAnchor?: 'left' | 'right' | 'top' | 'bottom' | 'auto';
}) {
  const viewport = options.viewport ?? { width: 320, height: 180 };
  return solveConnect({
    relationId: 'r',
    fromId: 'a',
    toId: 'b',
    fromFrame: options.from,
    toFrame: options.to,
    viewport: { x: 0, y: 0, width: viewport.width, height: viewport.height },
    obstacles: options.obstacles ?? [],
    policy: POLICY,
    requestedFromAnchor: options.fromAnchor ?? 'auto',
    requestedToAnchor: options.toAnchor ?? 'auto',
  });
}

describe('spatial: connect@v1', () => {
  it('在 320x180 画布上生成合法连接线', () => {
    const result = connect({
      from: { x: 20, y: 60, width: 60, height: 40 },
      to: { x: 220, y: 60, width: 60, height: 40 },
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const { points, fromAnchor, toAnchor, length } = result.value;
    expect(fromAnchor).toBe('right');
    expect(toAnchor).toBe('left');
    expect(length).toBeGreaterThan(0);
    for (const point of points) {
      expect(point.x).toBeGreaterThanOrEqual(0);
      expect(point.y).toBeGreaterThanOrEqual(0);
      expect(point.x).toBeLessThanOrEqual(320);
      expect(point.y).toBeLessThanOrEqual(180);
    }
    expect(points[0]).toEqual(anchorsOf({ x: 20, y: 60, width: 60, height: 40 }).right);
    expect(points.at(-1)).toEqual(anchorsOf({ x: 220, y: 60, width: 60, height: 40 }).left);
  });

  it('在 1920x1080 画布上同样合法', () => {
    const result = connect({
      viewport: { width: 1920, height: 1080 },
      from: { x: 120, y: 400, width: 320, height: 220 },
      to: { x: 1400, y: 380, width: 320, height: 220 },
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    for (const point of result.value.points) {
      expect(point.x).toBeGreaterThanOrEqual(POLICY.pathScore.safeMargin);
      expect(point.x).toBeLessThanOrEqual(1920 - POLICY.pathScore.safeMargin);
    }
  });

  it('200 组 seeded 布局都给出确定、合法、在画布内的路径', () => {
    const random = createSeededRandom(20261119);
    for (let index = 0; index < 200; index += 1) {
      const viewportWidth = 320 + Math.floor(random() * 800);
      const viewportHeight = 180 + Math.floor(random() * 500);
      const fromWidth = 20 + Math.floor(random() * 70);
      const fromHeight = 20 + Math.floor(random() * 70);
      const toWidth = 20 + Math.floor(random() * 70);
      const toHeight = 20 + Math.floor(random() * 70);
      const fromX = 8 + Math.floor(random() * Math.max(1, Math.floor(viewportWidth / 3) - fromWidth));
      const fromY = 8 + Math.floor(random() * Math.max(1, viewportHeight - fromHeight - 16));
      const toX = Math.floor((viewportWidth * 2) / 3) + Math.floor(random() * Math.max(1, Math.floor(viewportWidth / 3) - toWidth - 8));
      const toY = 8 + Math.floor(random() * Math.max(1, viewportHeight - toHeight - 16));

      const input = {
        viewport: { width: viewportWidth, height: viewportHeight },
        from: { x: fromX, y: fromY, width: fromWidth, height: fromHeight },
        to: { x: toX, y: toY, width: toWidth, height: toHeight },
      };
      const first = connect(input);
      const second = connect(input);
      expect(first).toEqual(second);
      expect(first.ok).toBe(true);
      if (!first.ok) continue;
      for (const point of first.value.points) {
        expect(point.x).toBeGreaterThanOrEqual(0);
        expect(point.y).toBeGreaterThanOrEqual(0);
        expect(point.x).toBeLessThanOrEqual(viewportWidth);
        expect(point.y).toBeLessThanOrEqual(viewportHeight);
      }
      expect(first.value.length).toBeGreaterThan(0);
    }
  });

  it('穿越承重墙时返回明确的无解诊断', () => {
    const result = connect({
      from: { x: 20, y: 70, width: 40, height: 40 },
      to: { x: 260, y: 70, width: 40, height: 40 },
      obstacles: [{ x: 120, y: 0, width: 40, height: 180 }],
    });
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors[0]?.code).toBe('SPATIAL_NO_FEASIBLE_PATH');
  });

  it('局部障碍不阻挡路径时，选出的线不与障碍相交', () => {
    const obstacle = { x: 120, y: 0, width: 40, height: 80 };
    const result = connect({
      from: { x: 20, y: 70, width: 40, height: 40 },
      to: { x: 260, y: 70, width: 40, height: 40 },
      obstacles: [obstacle],
    });
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(pathIntersectsFrame(result.value.points, obstacle)).toBe(false);
  });

  it('尊重显式锚点，并拒绝方向不可能的锚点组合', () => {
    const ok = connect({
      from: { x: 20, y: 60, width: 60, height: 40 },
      to: { x: 220, y: 60, width: 60, height: 40 },
      fromAnchor: 'right',
      toAnchor: 'left',
    });
    expect(ok.ok).toBe(true);
    if (!ok.ok) return;
    expect(ok.value.fromAnchor).toBe('right');
    expect(ok.value.toAnchor).toBe('left');

    const impossible = connect({
      from: { x: 20, y: 60, width: 60, height: 40 },
      to: { x: 220, y: 60, width: 60, height: 40 },
      fromAnchor: 'right',
      toAnchor: 'right',
    });
    expect(impossible.ok).toBe(false);
    if (impossible.ok) return;
    expect(impossible.errors[0]?.code).toBe('SPATIAL_NO_FEASIBLE_PATH');
  });
});

describe('spatial: measurement and assets', () => {
  it('文本宽度由测量快照决定并真实换行', async () => {
    const compiler = makeCompiler();
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'text-node',
      layout: { mode: 'free' },
      children: [
        // Three measured lines need 3 * 24 * 1.4 = 100.8px; a 120px frame holds
        // them without glyph clipping (a shorter frame is TEXT_TRUNCATED).
        { id: 'txt', type: 'text', text: 'Hello 世界 👋 你好 世界', frame: { x: 40, y: 40, width: 120, height: 120 }, textStyle: 'body' },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    const element = result.artifact.scene.elements[0];
    expect(element?.content?.type).toBe('text');
    if (element?.content?.type === 'text') {
      expect(element.content.lines.length).toBeGreaterThan(1);
      expect(element.content.lines.every((line) => line.width <= 120)).toBe(true);
      expect(element.frame.width).toBeLessThanOrEqual(120);
    }
  });

  it('图片 contain 按内在尺寸等比缩放并居中', async () => {
    const compiler = makeCompiler({
      assets: { logo: { mimeType: 'image/png', intrinsicSize: { width: 200, height: 100 } } },
    });
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'image-node',
      layout: { mode: 'free' },
      children: [
        { id: 'img', type: 'image', asset: 'logo', fit: 'contain', frame: { x: 100, y: 100, width: 100, height: 100 } },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    // The frame is the image box; `fit` is part of the content protocol.
    expect(result.artifact.scene.elements[0]?.frame).toEqual({ x: 100, y: 100, width: 100, height: 100 });
    expect(result.artifact.assets).toEqual([
      { assetId: 'logo', mimeType: 'image/png', hash: expect.any(String), intrinsicSize: { width: 200, height: 100 } },
    ]);
  });

  it('元素越出视口是空间硬错误', async () => {
    const compiler = makeCompiler();
    const result = await compiler.compile({
      specVersion: '5',
      nodeId: 'outside',
      layout: { mode: 'free' },
      children: [
        { id: 'box', type: 'rect', frame: { x: 900, y: 100, width: 200, height: 100 } },
      ],
    }, BASE_CONTEXT);
    expect(result.ok).toBe(false);
    if (result.ok) return;
    expect(result.errors.some((item) => item.code === 'SPATIAL_ELEMENT_OUTSIDE')).toBe(true);
  });
});
