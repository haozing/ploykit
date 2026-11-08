/** 标准 7 点测试几何与最小场景骨架（docs/07 §3.2/§3.4 示例坐标；脚手架定稿） */
import type { Scene, SceneGeometry, SevenPointName, Vec2 } from '../../../src/editor/constraints/types';

/** 文档 §3.4 示例坐标（1280×720 画布量级）。注意：面 C 为菱形（§3.2） */
export const SEVEN_POINTS: Record<SevenPointName, Vec2> = {
  pInnerTop: { x: 640, y: 60 },
  pInnerBottom: { x: 640, y: 260 },
  pOuterLeftTop: { x: 80, y: 90 },
  pOuterLeftBottom: { x: 120, y: 330 },
  pOuterRightTop: { x: 1200, y: 90 },
  pOuterRightBottom: { x: 1160, y: 330 },
  pNearCenter: { x: 640, y: 640 },
};

export const CANVAS = { width: 1280, height: 720 } as const;

export function makeGeometry(overrides: Partial<Record<SevenPointName, Vec2>> = {}): SceneGeometry {
  return { points: { ...SEVEN_POINTS, ...overrides } };
}

/** 最小合法场景骨架（无物品；字段按需覆盖）。
 *  【精简 2026-11-05·刀3】connectors/constraints 字段已随引擎 Scene 契约删除。
 *  【精简 2026-11-05·盛放拆除】slots 字段已随引擎 Scene 契约删除。 */
export function makeScene(overrides: Partial<Scene> = {}): Scene {
  return {
    id: 'sc_test',
    projectionMode: 'perspective',
    geometry: makeGeometry(),
    items: [],
    recycleBin: { entries: [] },
    ...overrides,
  };
}

/** 便捷造物品（decal 平贴物——三面 UV 位姿域） */
export function makeItem(overrides: Partial<import('../../../src/editor/constraints/types').DecalItem> = {}): import('../../../src/editor/constraints/types').DecalItem {
  return {
    id: 'it_1',
    assetId: 'asset_x',
    mountType: 'any',
    faceId: 'C',
    u: 0.3,
    v: 0.3,
    w: 0.2,
    h: 0.2,
    rotationDeg: 0,
    ...overrides,
  };
}

/** 便捷造自由贴纸（billboard——画布 px 位姿域，自由贴纸模式 2026-11-05）：
 *  缺省位姿=画布中心着地点、显示宽 100px。 */
export function makeBillboardItem(overrides: Partial<import('../../../src/editor/constraints/types').BillboardItem> = {}): import('../../../src/editor/constraints/types').BillboardItem {
  return {
    id: 'it_bb',
    assetId: 'asset_x',
    renderMode: 'billboard',
    x: 640,
    y: 360,
    wPx: 100,
    ...overrides,
  };
}
