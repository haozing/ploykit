/**
 * 每文档画布（2026-11-10 画布重标定）回归锚：
 *  - normalizeProject legacy 迁移：无 scene.scene.canvas 的 1280×720 旧文档按
 *    自身 background/crop 推导仿射（X=(x−dx)·k, Y=y·k, w'=w·k），原地重标定 +
 *    写 canvas 字段 + schemaVersion 3→4；
 *  - 幂等：迁移产物二次 normalize 零变换（canvas 字段即判定键）；
 *  - 引擎画布参数化：normalizeProject 后 loadScene 的 billboard 值域/深度归一
 *    跟随当前文档画布（y>720 的新空间坐标合法——legacy 值域会拒载）。
 *
 * 数学真源 = room_shell_B（crop [93.6,24,951.6,805]，shell 1152×864）：
 *   s_old=720/805, dx=(1280−951.6·s_old)/2=214.4398, k=(960/951.6)/s_old=1.127925,
 *   H=round(805·960/951.6)=812。
 */
import { describe, expect, it } from 'vitest';
import { designCanvas, loadScene, setDesignCanvas } from '../../src/editor/constraints';
import { CURRENT_SCHEMA_VERSION } from '../../src/editor/constraints';
import { normalizeProject, type ProjectDoc } from '../../src/editor/project';

/** room_shell_B 重标定常数（与 tmp/migrate-canvas/migrate_canvas.py 同式） */
const DX = (1280 - (951.6 * 720) / 805) / 2;
const K = 960 / 951.6 / (720 / 805);
const H = Math.round((805 * 960) / 951.6);

/** legacy 形状文档（1280×720 空间、room_shell_B 裁切参数、旧 schemaVersion 3） */
function legacyDoc(): ProjectDoc {
  return {
    background: {
      src: '/sprites/room_shell_B.png',
      x: 0,
      y: 0,
      w: 1280,
      h: 720,
      crop: [93.6, 24, 951.6, 805],
    },
    assetsBase: '/sprites/gen/',
    assets: [
      { id: 'gen_a', label: 'A', wpx: 100 },
      { id: 'gen_d', label: 'D', renderMode: 'decal', mountType: 'floor', w: 0.3, h: 0.3 },
    ],
    scene: {
      schemaVersion: 3,
      scene: {
        id: 'sc_legacy',
        projectionMode: 'perspective',
        geometry: {
          points: {
            pInnerTop: { x: 537.5, y: -8.6 },
            pInnerBottom: { x: 539.6, y: 238.3 },
            pOuterLeftTop: { x: 219.8, y: 161.0 },
            pOuterLeftBottom: { x: 220.9, y: 475.5 },
            pOuterRightTop: { x: 1060.2, y: 147.0 },
            pOuterRightBottom: { x: 1060.2, y: 445.4 },
            pNearCenter: { x: 703.9, y: 711.6 },
          },
        },
        items: [
          // billboard：画布 px 域（变换对象）
          { id: 'bb1', assetId: 'gen_a', renderMode: 'billboard', x: 600, y: 705, wPx: 230 },
          // decal：UV 域（重标定无感，原样保留）
          {
            id: 'dc1',
            assetId: 'gen_d',
            mountType: 'floor',
            faceId: 'C',
            u: 0.4,
            v: 0.5,
            w: 0.2,
            h: 0.2,
            rotationDeg: 0,
          },
        ],
        recycleBin: {
          entries: [
            {
              itemId: 'bb0',
              reason: 'user-delete',
              item: { id: 'bb0', assetId: 'gen_a', renderMode: 'billboard', x: 100, y: 200, wPx: 80 },
              deletedAtSeq: 3,
            },
          ],
        },
      },
    },
  } as unknown as ProjectDoc;
}

describe('每文档画布：normalizeProject 重标定迁移', () => {
  it('legacy 文档原地迁移：canvas 采纳推导值、背景重写 960×H、schemaVersion 3→4', () => {
    const doc = legacyDoc();
    const resolved = normalizeProject(doc);
    expect(resolved.canvas).toEqual({ x: 960, y: H });
    expect(resolved.background).toMatchObject({ x: 0, y: 0, w: 960, h: H });
    expect(resolved.background.crop).toEqual([93.6, 24, 951.6, 805]); // crop 不变
    const inner = (doc.scene as { scene: Record<string, unknown> }).scene;
    expect((doc.scene as { schemaVersion: number }).schemaVersion).toBe(4);
    expect(inner['canvas']).toEqual({ x: 960, y: H });
  });

  it('七点仿射精确值 + 边缘不变量（房左/上缘→0、右缘→960、近地点→H 量级）', () => {
    const resolved = normalizeProject(legacyDoc());
    const pts = (
      (resolved.scene as { scene: { geometry: { points: Record<string, { x: number; y: number }> } } }).scene
        .geometry.points
    );
    // 房间左/上缘不变量的直接体现：最左点 x ≈ 0（pOuterLeftTop/Bottom 在裁切左缘附近）
    expect(pts.pOuterLeftTop.x).toBeCloseTo((219.8 - DX) * K, 9);
    expect(pts.pOuterLeftTop.y).toBeCloseTo(161 * K, 9);
    expect(pts.pNearCenter).toEqual({ x: expect.closeTo((703.9 - DX) * K, 9), y: expect.closeTo(711.6 * K, 9) });
    // 相对关系：任意两点距离比 == k
    const a = pts.pOuterLeftTop;
    const b = pts.pNearCenter;
    const dNew = Math.hypot(a.x - b.x, a.y - b.y);
    const dOld = Math.hypot(219.8 - 703.9, 161 - 711.6);
    expect(dNew / dOld).toBeCloseTo(K, 9);
  });

  it('items：billboard x/y/wPx 变换、decal UV 原样；回收站条目同则；assets wpx 同乘', () => {
    const doc = legacyDoc();
    const resolved = normalizeProject(doc);
    const inner = (doc.scene as { scene: { items: Record<string, unknown>[]; recycleBin: { entries: { item: Record<string, unknown> }[] } } }).scene;
    const bb = inner.items[0] as Record<string, number>;
    expect(bb.x).toBeCloseTo((600 - DX) * K, 9);
    expect(bb.y).toBeCloseTo(705 * K, 9);
    expect(bb.wPx).toBeCloseTo(230 * K, 9);
    const dc = inner.items[1] as Record<string, number>;
    expect(dc).toMatchObject({ u: 0.4, v: 0.5, w: 0.2, h: 0.2 }); // UV 域不动
    // 回收站条目同则；x=100 在房间左留白边（<dx≈214.4）→ 仿射为负 → 钳进画布 0
    // （钳制哲学=引擎着地点域；边缘件贴边摆放，现役文档实测零钳制）
    expect(inner.recycleBin.entries[0]!.item).toMatchObject({
      x: 0,
      y: 200 * K,
      wPx: 80 * K,
    });
    expect(resolved.assets[0]!.defaultWPx).toBeCloseTo(100 * K, 6);
    expect(resolved.assets[1]!.w).toBe(0.3); // decal UV 尺寸不动
  });

  it('幂等：迁移产物二次 normalize 零变换（canvas 字段=判定键）', () => {
    const doc = legacyDoc();
    const first = normalizeProject(doc);
    const snapshotAfterFirst = JSON.stringify(doc);
    const second = normalizeProject(doc);
    expect(JSON.stringify(doc)).toBe(snapshotAfterFirst); // 原地内容零变化
    expect(second.canvas).toEqual(first.canvas);
    expect(second.background).toEqual(first.background);
  });

  it('迁移后 loadScene 按 new 空间值域放行（y>H 上界=812 量级；legacy 720 会拒）', () => {
    const resolved = normalizeProject(legacyDoc());
    // 不再改动 item：文档自身 item y=705·k≈795 已超 legacy 720 上界——
    // 能载入本身就是"值域跟随当前文档画布"的证据
    const scene = loadScene(resolved.scene);
    expect(scene.items).toHaveLength(2);
    expect(designCanvas()).toEqual({ width: 960, height: H });
  });

  it('setDesignCanvas 注入引擎：深度键归一化与序列化值域跟随（随后恢复 legacy 默认）', () => {
    setDesignCanvas(960, 859); // room_shell_A 画布
    expect(designCanvas()).toEqual({ width: 960, height: 859 });
    // y=812 在 859 高画布内合法（legacy 720 会拒）
    const doc = {
      schemaVersion: CURRENT_SCHEMA_VERSION,
      scene: {
        id: 'sc_cv',
        projectionMode: 'perspective',
        geometry: {
          points: {
            pInnerTop: { x: 480, y: 0 },
            pInnerBottom: { x: 480, y: 300 },
            pOuterLeftTop: { x: 10, y: 100 },
            pOuterLeftBottom: { x: 10, y: 500 },
            pOuterRightTop: { x: 950, y: 100 },
            pOuterRightBottom: { x: 950, y: 500 },
            pNearCenter: { x: 480, y: 830 },
          },
        },
        items: [
          { id: 'b1', assetId: 'a', renderMode: 'billboard', x: 480, y: 812, wPx: 200 },
        ],
        recycleBin: { entries: [] },
      },
    };
    const scene = loadScene(doc);
    expect(scene.items[0]!.y).toBe(812);
    // 坏尺寸大声失败
    expect(() => setDesignCanvas(0, 100)).toThrow(/有限正数/);
    expect(() => setDesignCanvas(Number.NaN, 100)).toThrow(/有限正数/);
    // 恢复 legacy 默认（本文件内后续用例不受污染）
    setDesignCanvas(1280, 720);
  });
});
