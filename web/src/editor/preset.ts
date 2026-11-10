/**
 * 编辑器纯类型 + 纯函数模块（计划 08「编辑器/引擎参数化」§3 步骤 6 定稿形态）。
 *
 * 【2026-11-06 波次2 瘦身】本模块不再携带任何写死数据：ASSET_LIBRARY（44 条
 * 货架清单）、SEVEN_POINTS（七点几何）、ROOM_SHELL（背景壳）三个常量已搬家到
 * public/projects/*.json（"一个项目一份数据"）——这里只剩类型定义与无副作用
 * 的纯函数。谁要用目录/几何，由调用方注入（renderer/export 经 main 的 catalog
 * lookup，启动占位场景经 makeInitialScene 参数），preset 永远不回头 import
 * DOM 或项目数据（它是引擎契约侧的共享底座，保持零依赖可测）。
 */
import type { MountType, Scene, SceneGeometry, SceneItem, Vec2 } from './constraints';

/** 默认设计画布（【2026-11-10 每文档画布】兜底/新场景初始用）：房间裁切区等比
 *  满屏、宽恒 960——值 = demo 文档（room_shell_B crop 951.6×805）的新画布
 *  960×812。画布尺寸已是**每文档**属性（真源 = project.ts normalizeProject 从
 *  scene.scene.canvas 采纳/派生，经 setDesignCanvas 注入引擎与 renderer/export/
 *  panel 的 designCanvas() 读取）；本常量只作「无文档可读时的兜底」与文档默认值
 *  语义锚点。引擎侧 legacy 默认（直载旧 1280×720 场景用）另见 constraints/types
 *  的 DESIGN_CANVAS——两者量纲同为设计 px，空间不同属（新 vs 旧），勿混用。 */
export const DEFAULT_CANVAS: Vec2 = { x: 960, y: 812 };

/* ---------------- 物品库条目类型（任务书 §5：五类，各带正确 mountType 与尺寸） ---------------- */

/** 物品库条目：点击面板按钮在当前指针/场景内新增一件实例。
 *  【自由贴纸模式 2026-11-05】双形态：billboard 条目以 defaultWPx（默认显示宽，
 *  设计 px）替代旧 w/h（UV 域）；decal 条目（挂画/地毯）保留 w/h（UV 域基准尺寸）。 */
export interface AssetPreset {
  readonly assetId: string;
  readonly label: string;
  /** decal 条目：类别-面白名单（billboard 自由贴纸无面概念，不携带） */
  readonly mountType?: MountType;
  /** decal 条目：UV 域基准尺寸（面内合法上限内） */
  readonly w?: number;
  readonly h?: number;
  /** billboard 条目：默认显示宽（设计 px；spawn（addItemAt）用它作 wPx 初值） */
  readonly defaultWPx?: number;
  readonly color: string;
  /** 渲染标签（assetId 前缀文字，任务书 §3 无素材时的色块方案） */
  readonly tag: string;
  /**
   * 形态（引擎 SceneItem 判别联合，缺省 decal）。
   *  - billboard=自由贴纸（画布 px 位姿，竖立不变形）——立式家具；
   *  - decal=贴面（四角跟随面单应变形）——挂画/墙皮肤/地毯。
   */
  readonly renderMode?: SceneItem['renderMode'];
  /** billboard 显示宽高比（图片 pxW/pxH，引擎 aspectPx 契约；decal 物品缺省） */
  readonly aspectPx?: number;
  /** billboard 图片内锚点（归一化；缺省 (0.5,1) 底边中点）——切图量测注入 */
  readonly anchorX?: number;
  readonly anchorY?: number;
  /* 【精简 2026-11-05·盛放拆除】slotsTemplate 字段已删：人工放置不需要盛放
   * （用户裁决）——"杯子放桌上"由用户手动拖+置顶层级覆盖，物品库条目不再
   * 携带槽模板（slots/SurfaceQuad 契约已随引擎退役）。 */
}

/**
 * 按 assetId 查库（带参纯函数）。【2026-11-06 波次2】原版闭着 ASSET_LIBRARY
 * 模块常量查——目录真源已随项目文档搬到 main 的 catalog（Map），查找必须由
 * 调用方给出库本体：main 传 `(id) => catalog.get(id)`（热切换时 Map 整体替换，
 * 闭包读 let 变量天然跟手），本函数保留作通用纯函数（测试/临时清单注入用），
 * 产线查找路径已不走这里（见 renderer.setCatalog / export 的 catalog 参数）。
 */
export function assetOf(library: readonly AssetPreset[], assetId: string): AssetPreset | undefined {
  return library.find((a) => a.assetId === assetId);
}

/* ---------------- 初始场景骨架（参数化纯函数） ---------------- */

/**
 * 零物品空场景骨架：几何七点由调用方给出（项目文档 scene.geometry.points），
 * 不再引用本模块写死的 SEVEN_POINTS（该常量已随数据搬家删除）。
 *
 * 【2026-11-06 波次2 裁量】工厂化后的唯一调用点是 main.initStore 的启动占位
 * 场景（真实场景由 applyProject 的正式载入链 loadScene→deriveFaces→
 * validateRequired→runPipeline 从项目文档重建，占位场景在同一同步帧内被整体
 * 替换，用户永远看不到）——零物品 + 注入几何，保证占位态对任意项目数据都
 * 管线安全（空 items 无 required 违例可言）。
 */
export function makeInitialScene(points: Scene['geometry']['points']): Scene {
  const geometry: SceneGeometry = { points: { ...points } };
  const items: readonly SceneItem[] = [];

  return {
    id: 'sc_editor_demo',
    projectionMode: 'perspective',
    geometry,
    items,
    recycleBin: { entries: [] },
  };
}
