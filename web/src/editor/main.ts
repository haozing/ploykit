/**
 * 编辑器壳（docs/07 §2.1 宿主适配层 / §5.7 拖拽状态机）。
 *
 * 【2026-11-06 波次2 工厂化（计划 08 §3 步骤 5）】旧版是 1849 行模块级单例：
 * import 时即抓 DOM/建 store/绑事件/跑启动链——"传入参数即可启动"做不成（没有
 * 接口可传），换项目只能刷新页面。现在全部启动逻辑收进
 * `createEditor(resolved: ResolvedProject): EditorApi`：模块级单例（store/DOM
 * 句柄/事件绑定/调试钩子）全部变工厂局部，闭包函数（手势/指针/历史）原样内移
 * ——行为零变化；单实例即可（用户裁决：多项目用 iframe 各带独立入口）。
 * 项目文档来源与解析在 boot.ts（2026-11-10 起 React 壳解析 URL → 显式
 * initialDoc → loadProjectDoc/createEditor；boot 不再读 location.search），
 * 启动与运行时热切换共用 applyProject（换一份 ResolvedProject 即换一个编辑器）。
 *
 * 架构纪律（铁律 2）：壳持有 Scene + lastValid 快照，每帧把指针事件组装
 * PipelineContext 调 runPipeline，拿 RenderPacket 交给渲染器——壳侧绝不
 * 自行计算物品位姿（docs/07 §7 风险表"渲染层回写位姿"禁令）。undo 的命令
 * 栈是"宿主 UI 状态"（§5.5 undo 选型=命令模式归壳），存 scene 快照序列
 * （history.ts），不算位姿计算。
 *
 * 状态机（§5.7 简化落地）：
 *   Idle ─pointerdown 命中物品+白名单过→ Dragging ─指针离开本面且命中他面→
 *   （2026-11-05 即时换面：锚点进哪面当场 rebind，无 pending/回弹。）
 *   pointerup（面内）= 提交（引擎管线每帧已产合法 Snapshot，松手无需再算）。
 *
 * D2 四项升级（任务书 A–E）：
 *   A 参考线：renderFrame 直接把 lastRender.guides 交渲染器（旧"snap 十字
 *     示意"删除；引擎 §4.4 两遍法产物原样画）；
 *   B 碰撞红染（【精简 2026-11-05·刀2】已删）：collision 高亮变体随引擎碰撞阶段
 *     移除；
 *   C 多选：Shift+点击累积多选（selectedIds）（组操作已随刀3 Connector 组删除
 *     退役；Alt 原承担"仅盛放禁用"语义，随盛放拆除后 modifiers 仅透传）；
 *   D undo/redo：提交型操作前 pushHistory（history.ts，栈深 50）；Ctrl+Z/Y。
 *
 * 【2026-11-08 无框交互重做】（用户定稿：四角对齐小样）选中白框/8 resize 手柄/
 * 旋转拖拽柄整机退役：单选目标物改挂四角圆钮（renderer.overlayButtonsOf 两端
 * 同源）——拖动=点中物品直接拖（零提示物）；缩放=抓下方箭头腿水平外拉/内推
 * （绕中心等比，billboard 脚底生根/decal 视觉中心不动）；旋转=上方 ↶↷ 步进
 * ±15°、按住连转（一次按住合并一条 undo 命令）。rotate 拖拽手势与 uv 增量/
 * 向量法 resize 会话随之删除（updateScaleGesture 一种手势走天下）。
 *
 * 【2026-11-08 多文档场景库·壳层集成】画布之上补齐"文档"语义（存储/抽屉 UI
 * 分别在 persistence.ts / libraryDrawer.ts，本文件只做语义编排）：
 *  - 草稿门：打开模板/新建不入库——画布是未保存草稿；第一次提交型操作
 *    （pushHistory）才经 ensureDocRecord 建记录入库；
 *  - 自动保活：入库后每次提交/撤销 500ms debounce 落库（putDoc 整条覆盖），
 *    pagehide/visibilitychange 兜底 flush（best-effort）；
 *  - 抽屉接线：「我的场景」的打开/改名/删除全部回调进本文件裁决，恢复走
 *    normalizeProject → applyProject（与 ?project= 启动完全同链路）。
 * 存储与抽屉都是 best-effort 增强，绝不阻断编辑：IDB 不可用 → storageDisabled
 * 置位降级为仅内存；抽屉挂载失败 → no-op handle（exportPanel 同款守卫）。
 *
 * 【2026-11-09 触屏 P0·事件/手势层】（审计定稿；纯逻辑在 touch-gestures.ts，
 * 事件接线见文件尾「事件绑定」区）：
 *  - canvas 补 pointercancel 监听：中断=松手（收尾在途拖拽/手势防悬挂毒化）；
 *  - 触屏物品拖拽/选中 setPointerCapture：拖出画布不断流，pointerleave 的
 *    "提交"语义在触屏由 capture+pointerup 取代；
 *  - 双指 pinch-pan 只操作视图（zoomK/panX/panY），零引擎感知（铁律）；
 *    单指→双指先进会话（在途单指会话先收尾），一指抬起不回单指态；
 *  - 触屏双 tap 自实现（onDoubleClick 同一入口），并短路 Chromium 合成
 *    dblclick 防重——桌面鼠标路径零变化；
 *  - 超采样量化两档 + backing 面积预算（旧 min(zoomK,2) 连续浮点，1<zoom<2
 *    区间逐滚轮事件重设 canvas.width + 重建 shellBlitCache）。
 *
 * 【2026-11-11 触屏交互改版 v2（audit docs/editor-touch-load-audit-2026-11-11.md
 * + 真机反馈：纵向货架滚动与拖拽同轴冲突、放大后长按误入移背景；桌面鼠标零变化）】：
 *  - P2.2 tap-to-place 连放整体下线（placeMode/onCardTap/setPlacing/tapDown/
 *    maybeTapPlace 全撤）：触屏加件唯一通道 = 卡片垂直拖提起进画布（panel.ts
 *    方向仲裁——货架两行横滚后水平=滚动/垂直=拖拽，两轴正交零等待）；
 *  - 触屏双 tap 空白随机加件同禁（onDoubleClick fromTouch 参数分流；物品
 *    角度归零保留）；
 *  - 面板拖放落点换算改视口感知（panel toDesignClient 注入——纯 letterbox
 *    逆变换在 zoom/pan 后错位的既有 bug 修复）。
 */
import {
  applyH,
  applyResizeLimits,
  centeredRotationAnchor,
  clampToFace,
  computeDrawOrder,
  designCanvas,
  deriveFaces,
  hitTestFace,
  isMountAllowed,
  loadScene,
  rebindFace,
  removeSubtree,
  rotateItemAroundCenter,
  runPipeline,
  screenToUvGuarded,
  serializeScene,
  setDesignCanvas,
  validateRequired,
  type BillboardItem,
  type DecalItem,
  type Face,
  type FaceId,
  type PipelineContext,
  type PipelineResult,
  type PointerFrame,
  type RecycleBinEntry,
  type RenderPacket,
  type Scene,
  type SceneItem,
  type Snapshot,
  type Vec2,
} from './constraints';
import { DEFAULT_CANVAS, makeInitialScene } from './preset';
import {
  billboardRotatedCorners,
  clampViewPan,
  clampZoom,
  composeZoomView,
  computeView,
  drawFrame,
  handleCornersOf,
  overlayButtonsOf,
  overlayLayoutOf,
  roomShellReady,
  setCatalog,
  setRoomShell,
  setShellDragOffset,
  zoomAnchorPan,
  type OverlayButton,
  type RenderExtras,
  type ViewTransform,
} from './renderer';
import { buildStickerExportBundle, downloadBytes, renderProductSheetPreview, type CatalogLookup } from './export';
import { createExportDock, type ExportDockHandle } from './exportPanel';
import { eventToDesign, makeFrame, readModifiers, type Modifiers } from './input';
import {
  createTouchTracker,
  isDoubleTap,
  quantizeSupersample,
} from './touch-gestures';
import {
  ABSOLUTE_MIN_DESIGN_PX,
  ABSOLUTE_MIN_SIZE_UV,
  faceDesignWidth,
  minDecalSizeUv,
  minItemDesignPx,
} from './touch-sizing';
import { createOverlayButtons } from './overlay-buttons';
import { actionsAnchorOf, createOverlayActions } from './overlay-actions';
// 2026-11-11：playStickerPop 已随连放下线移除——声音反馈集中在 panel.ts（点击/拖放落件）
import { createPanel, type PanelAsset, type PanelHandle } from './panel';
import {
  awaitSprites,
  ensureAllSprites,
  ensureSprite,
  firstSpriteIds,
  FIRST_SPRITE_BATCH,
  getSpriteAspect,
  initSprites,
  spriteProgress,
} from './textures';
import { hitTestItemContentAware } from './hit-content';
import {
  loadProjectDoc,
  normalizeProject,
  type ProjectBackground,
  type ResolvedAsset,
  type ResolvedProject,
} from './project';
import {
  canRedo,
  canUndo,
  emptyHistory,
  pushHistory,
  redoHistory,
  undoHistory,
  type History,
} from './history';
/* 多文档场景库（2026-11-08）：存储收口 + 抽屉 UI。main 只消费契约面
 * （PersistenceApi / LibraryDrawerHandle），失败分诊走 PersistenceError.code。 */
import {
  META_LAST_DOC_ID,
  openPersistence,
  PersistenceError,
  type SceneDocOrigin,
  type SceneDocRecord,
} from './persistence';
import {
  createLibraryDrawer,
  type LibraryDrawerCallbacks,
  type LibraryDrawerHandle,
} from './libraryDrawer';

/* ==================== 壳状态类型（纯类型，无运行时单例） ==================== */

type ShellState = 'Idle' | 'Dragging'; // CrossFacePending 已拆（2026-11-05 即时换面）

interface ShellStore {
  /** 引擎真源场景（每次变更 immutable 替换） */
  scene: Scene;
  /** 上一合法快照（required 断言回滚基准；引擎管线维护语义，壳只持有） */
  lastValid: Snapshot;
  /** 派生面缓存（7 点几何/投影模式变更时重建；quadVersion 管理归壳，§3.5） */
  faces: Record<FaceId, Face>;
  /** 最近一次管线输出（渲染只读它，不触碰 scene 计算位姿） */
  lastRender: RenderPacket;
  /** 拖拽会话（pointerdown 建立、pointerup 清空）；null=非拖拽 */
  drag: {
    itemId: string;
    /** 拖前位姿（跨面否决回弹基准，§5.2"恢复原 faceId+原位姿"） */
    before: SceneItem;
    /** pointerdown 时的屏幕尺寸意图（rebindFace 重定标入参，§4.2/§5.2） */
    anchorPx: { w: number; h: number };
    /** 抓取偏移（屏幕 px）：物品中心 − 指针。拖拽帧喂给引擎的指针 = 实际
     *  指针 + 此偏移（引擎语义"中心跟随指针"不变），实现"抓哪拖哪不跳中心"；
     *  pointerdown 不跑帧 → 纯点击零位移、不入 undo 栈（dragChangedScene 自然 false）。
     *  【2026-11-05 修复用户报告"点击后物品自动变位置"】 */
    grabOffsetPx: { x: number; y: number };
  } | null;
  state: ShellState;
  /** 跨面 pending 目标面（null=非 pending） */
  pendingFaceId: FaceId | null;
  /** pending 是否被 mountType 白名单否决（灰高亮，§5.2） */
  pendingDenied: boolean;
  /** 多选集（§5.4 多选模式：Shift+点击累积；Delete/组合/拆组的作用对象） */
  selectedIds: ReadonlySet<string>;
  /** 选中/新增用的最近指针位置（设计坐标） */
  lastPointer: Vec2;
  /** 修饰键快照 */
  modifiers: Modifiers;
  /** 最近一帧管线耗时 ms（状态栏显示） */
  frameMs: number;
  /** 回收站序号（删除时递增，作 deletedAtSeq） */
  binSeq: number;
  /** undo/redo 命令栈（§5.5 宿主持栈；快照序列） */
  history: History;
  /**
   * 开启时每帧 drag 帧注入 { gridUv }，解算全在引擎 solveGridSnap（铁律 2）。
   */
  /**
   * 缩放手势会话（【2026-11-08 无框交互】腿拉伸，§5.6 拒绝式变体）：手势期间壳持
   * pendingSize/pendingBB **本地预览**（不写 scene），松手才走引擎
   * clampToFace 拒绝式校验落位——null=无手势。
   */
  gesture: GestureSession | null;
}

/** 手势类型（【2026-11-08 无框交互 v5】rotate 拖拽手势回归——用户裁决 ↶↷
 *  改回"按住拖动自由旋转"（步进只作为纯点击未拖时的快捷回退）） */
type GestureKind = 'resize' | 'rotate';

/**
 * 缩放/旋转手势会话：
 *  - resize（腿拉伸，【2026-11-08 无框交互】）：抓任一条箭头腿水平外拉/内推 =
 *    绕"映射原点"等比缩放（billboard=着地点不动脚底生根；decal=UV 视觉中心
 *    不动），映射常量在建立会话时冻结（cx0/d0/side/start*），指针只消费水平
 *    分量——与可玩小样同一手感（s = |p.x−cx0|·side / d0）；
 *  - rotate（【2026-11-08 v5】按住 ↶↷ 拖动=自由旋转，与旧旋转柄同语义）：
 *    billboard=绕着地点屏幕测角（指针角−起始角）；decal=secant 解算 θ 使抓取
 *    UV 点的投影落在指针方向上（透视面精确跟手）；**纯点击未拖**（pending ==
 *    start）时松手按 rotDir 步进 ±15°（快捷微调回退）。
 *  落位仍走 §5.6 拒绝式（pending 只做本地预览，松手引擎裁决）。
 */
interface GestureSession {
  kind: GestureKind;
  itemId: string;
  /** 手势前位姿快照（拒绝回弹/undo diff 基准；immutable 数据，直接引用安全） */
  before: SceneItem;
  /** 腿拉伸映射常量（手势期冻结；见 beginCenterScaleGesture） */
  centerScale?: {
    /** 起始 AABB 中心 x（屏幕设计域；renderer.overlayButtonsOf 同源） */
    cx0: number;
    /** 起始被抓腿中心到 cx0 的水平距离（≥8 下限防贴边抖动） */
    d0: number;
    /** 腿在中心 −1 左 / +1 右（外拉方向） */
    side: -1 | 1;
    /** 起始宽/高（billboard=wPx/wPx；decal=UV w/h） */
    startW: number;
    startH: number;
    /** billboard 着地点（缩放中不动——脚底生根） */
    startX: number;
    startY: number;
    /** decal 起始角度与 UV 视觉中心（center(θ0)=锚点+R(θ0)·(w/2,h/2)，不动） */
    rotDeg: number;
    centerUv: Vec2;
  };
  // rotate 专用（v5 拖拽旋转回归）
  /** billboard：旋转枢轴（着地点 (x, y−liftPx) 屏幕坐标）；decal 不消费 */
  anchorScreen?: Vec2;
  /** billboard：起始指针绕枢轴角（度，屏幕系顺时针为正） */
  startPointerDeg?: number;
  /** decal：UV 域视觉中心 + 抓取点 UV 偏移 + 中心投影屏幕坐标（secant 测角） */
  centerUv?: Vec2;
  grabOffsetUv?: Vec2;
  centerScreen?: Vec2;
  /** decal：上一帧 secant 解（弧度域 θ；初值 0 跨帧连续防跳变） */
  lastSolveRad?: number;
  startRotation?: number;
  /** 旋转预览角度（度；未经引擎裁决） */
  pendingRotation?: number;
  /** 按钮方向（纯点击未拖时的步进方向：↶=−1 ↷=+1） */
  rotDir?: -1 | 1;
  /** billboard 缩放预览意图（wPx 缩放 + 着地点；未经裁决） */
  pendingBB?: { wPx: number; x: number; y: number };
  /** decal 缩放预览意图（等比 w/h + 居中反解锚点 u/v；未经 clampToFace 裁决） */
  pendingSize?: { w: number; h: number; u: number; v: number };
}

/* 手势界限常量（纯常量，非单例状态）：
 *  - MIN_SIZE_UV / MIN_WPX：**绝对**下限（设计域，深放大兜底——不退回数学点）。
 *    触屏实际可拖下限随视图变化，由 touch-sizing.minItemDesignPx(view.scale) /
 *    minDecalSizeUv(面宽, view.scale) 在手势层与提交层动态计算
 *    （2026-11-13 用户反馈：手指大小，且下限必须跟随页面放大缩小）；
 *  - ROTATE_STEP_DEG：↶↷ **纯点击未拖**时的快捷步进（【2026-11-08 v5】按住
 *    拖动=自由旋转回归，步进退为微调回退）。 */
const MIN_SIZE_UV = ABSOLUTE_MIN_SIZE_UV;
const MIN_WPX = ABSOLUTE_MIN_DESIGN_PX;
/** billboard 缩放显示宽上限（设计 px）：当前文档画布宽（【2026-11-10 画布参数化】
 *  原 MAX_WPX=1280 写死常量改读 designCanvas()——与引擎 wPx 值域同源） */
const maxWPx = (): number => designCanvas().width;
const ROTATE_STEP_DEG = 15;

/* 调试口类型补充（2026-11-05）：__lsScene() 读场景真源（排障/验证用，零副作用） */
declare global { interface Window { __lsScene?: () => unknown } }

/* ==================== 工厂 API（计划 08 §3 步骤 5） ==================== */

/**
 * 文档会话补丁（2026-11-08 多文档库）：createEditor / applyProject 的可选第二参
 * ——告诉壳"这次载入的内容归属哪条库记录"。缺省（不传）= 未入库草稿
 * （docId:null），旧调用方（手势 E2E 等）零破坏；boot 恢复 ?doc= 与抽屉
 * openDoc 传全套。字段与 SceneDocRecord 对齐，缺 title/createdAt 时壳侧补缺省。
 */
export interface EditorSessionPatch {
  /** 库记录 id；null = 未入库草稿（草稿门：首次提交型操作才建档） */
  docId: string | null;
  /** 文档原始 JSON（模板/恢复来源）；null = 无原始文档（兜底走投影，见 snapshotDoc） */
  rawDoc: unknown;
  /** 来源档案（列表徽标 + 将来「重置为模板」用） */
  origin: SceneDocOrigin;
  /** 文档标题（缺省「未命名场景」） */
  title?: string;
  /** 建档时间（恢复已有记录时透传；缺省 null——建档时由存储层生成） */
  createdAt?: number | null;
  /** 缩略图 dataURL（波 2）：随记录透传（openRecord/rec.thumb），保活 putDoc
   *  原样带回；缺省 undefined = 暂无（列表显占位色块，下次保活重采） */
  thumb?: string;
}

/** 当前文档运行时态（工厂局部；docState 是快照/落库/抽屉标签的唯一真源） */
interface DocState {
  id: string | null;
  rawDoc: unknown;
  origin: SceneDocOrigin;
  title: string;
  createdAt: number | null;
  /** 缩略图 dataURL（波 2）：建档必采、保活按节流重采，随 putDoc/createDoc
   *  一起落库；undefined = 暂无（列表显占位色块）。归属切换（applyProject
   *  session/openRecord）时随记录整体替换，防旧档缩略图串到新档。 */
  thumb?: string;
}

/** createEditor 可选参数（2026-11-08 导出登录软门）：宿主（React 壳）注入的
 *  能力回调。铁律：vanilla 编辑器层零 React/auth 依赖——门只做「放不放行」的
 *  布尔裁决，被拦下时的登录 UI 由壳负责弹出与收尾。 */
export interface EditorOptions {
  /** 导出前置门：导出坞主按钮点击时最先调用；返回 false 中止本次导出。
   *  缺省 = 无门（匿名也可导出，旧调用方零回归）。 */
  onExportGate?: () => boolean | Promise<boolean>;
  /** 云端保存（2026-11-08 云保存接线）：抽屉「☁ 云端保存」按钮触发；vanilla
   *  层负责先落库（flush + 草稿门建档）再快照，网络/鉴权/映射全归宿主——
   *  Promise 协议：resolve = 成功，reject 中文原因（含「请先登录」软失败）
   *  交抽屉行内展示。缺省 = 无按钮（旧调用方零回归）。 */
  onCloudSave?: (payload: { docId: string; title: string; doc: unknown }) => Promise<void>;
}

/** 编辑器实例句柄：启动（boot 调 createEditor）与运行时热切换共用的入口。
 *  单实例即可（用户裁决）——多项目用 iframe 各带 ?project=，不做一页多实例。 */
export interface EditorApi {
  /**
   * 应用一份规范化项目文档（启动与热切换共用）：场景走正式载入链
   * （loadScene → deriveFaces → validateRequired → runPipeline），随后整体换
   * 背景壳 / 货架目录 / 货架卡片 / 贴图批（initSprites 可重入，热切换重载）。
   * session（2026-11-08 多文档库）提供时同步文档归属态（docState/抽屉标题/
   * lastDocId）——抽屉 openDoc 用它换档；不传 = 归属不变（启动首调/旧调用方）。
   * 失败路径：抛错前保持旧场景可用（校验全过才开始改壳状态）+ notify 提示，
   * 错误原样上抛给调用方（boot 启动期接住显示错误页）。
   */
  applyProject(resolved: ResolvedProject, session?: EditorSessionPatch): void;
  /**
   * 立即落盘当前文档（2026-11-08 多文档库）：绕过 500ms debounce 的保活直通；
   * 未脏/存储已降级时 no-op。切换场景前（抽屉 openDoc）与关页兜底都走它。
   */
  flushNow(): Promise<void>;
  /**
   * 【2026-11-12 方案 C 首屏门】素材就绪门（React 壳 EditorPage 消费）：
   * shell 背景 + 清单前 FIRST_SPRITE_BATCH 张就绪（或 4s 兜底放行——弱网
   * 宁可渐进渲染也不让用户盯门），resolve 后**全量预取** fire-and-forget
   * （2026-11-11 按需加载架构保留：预取不与首屏批抢带宽，摆件永远命中缓存）。
   * awaitSprites 语义=成功+失败都算落定，个别 8s 超时不卡门（4s race 先到）。
   * 可重复调用（ensure 天然去重）；applyProject 热切换后应重新调（清单已换）。
   */
  whenSceneReady(): Promise<void>;
  /** 素材进度快照（同步轮询）：registered=清单总数、requested/settled=门与
   *  hairline 的分子分母素材（settled 含失败——进度条不死等）。 */
  assetProgress(): { registered: number; requested: number; settled: number };
}

/**
 * 场景文档入库/恢复前深检（2026-11-08 P1-3 修复，importDocFromLibrary 与
 * boot.tryOpenStoredDoc 共用）：与 applyProject 的正式载入链全对齐
 * （loadScene 形状校验+迁移 → deriveFaces 构造性校验 → validateRequired 必选
 * 断言），违例抛含首条 message 的 Error（报错风格与 applyProject 逐字一致）。
 * 为什么不止 normalizeProject+loadScene 双闸：那两闸会放过「形状合法但
 * required 违例」的档（如 decal footprint 越面）——入库成功却永远打不开的
 * 僵尸档。深检后 applyProject 仍会再跑一次全链：loadScene/deriveFaces 纯函数
 * 幂等、耗时 ms 级，用这点重复换「入库即必可开」的不变式，是合算的取舍。
 */
export function precheckSceneDoc(resolved: ResolvedProject): void {
  // 【2026-11-10 每文档画布】applyProject 同序：先注入画布再 loadScene（
  // normalizeProject 已注入过，此处幂等兜底——手工构造的 resolved 也成立）
  if (resolved.canvas !== undefined) setDesignCanvas(resolved.canvas.x, resolved.canvas.y);
  const scene = loadScene(resolved.scene);
  const faces = deriveFaces(scene.geometry, scene.projectionMode);
  const violations = validateRequired(scene, faces);
  if (violations.length > 0) {
    throw new Error(`required violations: ${violations.length} (first: ${violations[0]!.message})`);
  }
}

/**
 * 编辑器工厂：把一份规范化项目文档变成可交互的编辑器实例。DOM 抓取、store、
 * 面板/导出坞、全局键盘/指针事件、ResizeObserver、调试钩子全部收拢在此——
 * 模块加载本身零副作用（不再 import 即执行一切），入口时序归 boot.ts。
 * session（2026-11-08 多文档库）缺省 = 未入库草稿（docId:null）——打开模板/
 * 新建不入库（草稿门）；boot 恢复 ?doc= 时传全套建档态。
 * opts（2026-11-08 导出登录软门）缺省 = 无任何注入能力（旧调用方零回归）。
 */
export function createEditor(
  resolved: ResolvedProject,
  session?: EditorSessionPatch,
  opts?: EditorOptions,
): EditorApi {
  /* ---- 全局错误探针（E2E 依赖 __mainErrors；工厂最前注册，initStore 等启动
   *  期抛错也能被捕获留痕） ---- */
  (window as any).__mainErrors = (window as any).__mainErrors || [];
  window.addEventListener('error', (e) => { (window as any).__mainErrors.push(String((e.error && e.error.stack) || e.message).slice(0, 500)); });
  window.addEventListener('unhandledrejection', (e) => { (window as any).__mainErrors.push('rejection: ' + String(e.reason)); });

  /* 【2026-11-10 每文档画布】工厂最先注入画布（initStore 的 loadScene 试解析与
   * 后续一切视图计算按本文档画布；normalizeProject 已注入过，幂等兜底）。 */
  if (resolved.canvas !== undefined) setDesignCanvas(resolved.canvas.x, resolved.canvas.y);

  /* ==================== DOM 句柄 ==================== */

  const canvas = document.getElementById('cv') as HTMLCanvasElement;
  const stage = document.getElementById('stage') as HTMLElement;
  const ctx2d = canvas.getContext('2d') as CanvasRenderingContext2D;
  /* 【2026-11-09 P1 视图 pill】状态栏缩放药丸（EditorPage React 渲染、本壳
   * 直刷/绑事件——btn-undo 同模式）。null 防御：旧宿主/测试壳无此钮时零影响。 */
  const viewPillEl = document.getElementById('view-pill') as HTMLButtonElement | null;
  /** pill "已归位"弱化态去重（updateStatusbar 每帧调用，态变化才写 DOM） */
  let pillHome: boolean | null = null;
  /* 四角按钮 DOM 覆盖层（【2026-11-08 无框交互 v3】canvas→DOM：真 SVG+CSS 动效）。
   * 事件语义：按钮 pointerdown 只发意图（腿缩放/步进旋转），move/up 仍走 canvas
   * 事件流——手势中经 setPassive 关本层 pointer-events 让路。 */
  const overlayButtons = createOverlayButtons(stage, onOverlayAction);
  /* 【2026-11-09 P1 三件套】浮动工具条：选中即浮现的横排命令钮（🗑删除/⇋翻转/
   * 📌置顶/📉置底/🧲吸附开关）。回调接现有 handler（层级语义与面板 io-row 一致：
   * onSetZBias(false)=置顶 zBias+64、onSetZBias(true)=置底 zBias−64，见
   * panel.ts btn-layer-top/bottom 接线）；每帧摆位/让路见 renderFrame。 */
  const overlayActions = createOverlayActions(stage, {
    onDelete: () => onDelete(),
    onFlip: () => onFlip(),
    onTop: () => onSetZBias(false),
    onBottom: () => onSetZBias(true),
    // 【2026-11-13】工具条磁铁开关换复制钮（用户裁决：开关没人用）
    onCopy: () => duplicateSelected(),
    // 【2026-11-12 yaw】伪 3D 视角微调（billboard 专属；nudgeSelectedYaw 内
    // 步进 ±5° 钳 ±15°——纯视觉姿态恒合法，与 rotationDeg 同提交模式）
    onYawLeft: () => nudgeSelectedYaw(-1),
    onYawRight: () => nudgeSelectedYaw(1),
  });

  /* ==================== 壳状态（工厂局部单例，§5.7 状态机） ==================== */

  /* 【2026-11-09 P1 三件套 → 2026-11-13 用户裁决】磁铁吸附：解算保持在引擎
   * solveSnap（铁律 2），壳经 runPipeline options.snapEnabled 喂开关。原浮动
   * 工具条的 🧲 开关钮已退役（实际没人切换，位置换成复制钮）——吸附恒开
   * （true），变量保留是为各调用点统一引用（未来若再给开关入口，改这里即可）。
   * 【时序】必须先于下方 initStore()（首帧 runPipeline 读本变量，声明在后会 TDZ）。 */
  const snapEnabled = true;

  const store: ShellStore = initStore();
  // 调试口（2026-11-05）：控制台 __lsScene() 读场景真源（排障/验证用，零副作用）
  window.__lsScene = () => store.scene;

  /* ---- 项目文档运行时态（applyProject 更新；"换一份 JSON 就换一个编辑器"
   *  的落点）----
   *  catalog：货架目录（assetId → 规范化条目），applyProject 时整体重建；
   *  随机 spawn（addRandomItemAt）/落件（addItemAt）/导出 label 全从它取——
   *  preset.ASSET_LIBRARY 写死清单已删。
   *  projectBackground：当前项目背景（keyout.tolerance 由导出坞按需读取）。 */
  let catalog: Map<string, ResolvedAsset> = new Map();
  let projectBackground: ProjectBackground | null = null;
  /** 最近一次成功应用的规范化项目（applyProject 成功路径更新）。快照的投影
   *  兜底（projectDocFromResolved）消费它而非 createEditor 入参——热切换后
   *  入参那份已过期，"当前生效的项目"才是投影的正确基底。 */
  let appliedProject: ResolvedProject = resolved;
  /** 货架目录查找器（注入 renderer.setCatalog 与导出坞；闭包读 let 变量——
   *  catalog 整体替换后自动跟手，无需重新注入） */
  const catalogLookup: CatalogLookup = (assetId) => catalog.get(assetId);

  /* ==================== 视图/渲染运行时态 ==================== */

  let view: ViewTransform = computeView(1, 1);
  /** 设备像素比（drawFrame 前乘进变换；resize 时更新） */
  let dprScale = 1;
  /** 画布 CSS 矩形缓存（eventToDesign 消费；resize() 刷新——布局读取一次而非
   *  每个指针事件一次，见 input.eventToDesign 头注） */
  let canvasRect: DOMRect | null = null;
  /* ---- 【2026-11-09 滚轮缩放】用户视口态：zoom 倍率 + 相对 fit 基底的像素
   * 平移。ViewTransform 是渲染/输入/覆盖层三侧唯一视图真源（renderer.ts 头
   * 注）——zoom 只改 view 值，引擎/场景/吸附零感知，指针逆变换自动精确。
 * 画布元素 CSS 尺寸恒为 fit（不溢出 #stage），物理缓冲按两档超采样 + 面积
 * 预算保清晰（applyViewport）。pan 输入：中键拖拽 / 空格+左键拖拽 / 触屏
 * 双指 pinch-pan（touch-gestures.ts）；重置：0。 */
  let zoomK = 1;
  let panX = 0;
  let panY = 0;
  /** pan 手势在途（中键/空格拖拽 + 触屏空白拖动；非 null 时指针事件不进引擎管线） */
  let panDrag: { lastX: number; lastY: number } | null = null;
  /** 空格按住（pan 修饰键；keydown/keyup 维护，输入框焦点时忽略） */
  let spaceDown = false;
  /** 当前物理超采样档（applyViewport 按 zoom 量化维护 1|2；renderFrame 乘进 dpr） */
  let supersample = 1;
  /** 渲染用等效 dpr（backing 面积预算裁剪后 ≤ dprScale；applyViewport 维护，
   *  renderFrame 消费——面积超限时以缩小 dpr 换存活，见 quantizeSupersample） */
  let renderDpr = 1;
  /** #stage 矩形缓存（overlay 摆位换算用；resize 刷新——stage 位置不随 zoom 变） */
  let stageRect: DOMRect | null = null;
  /** 导出倍率（设计画布 1280×720 → 输出 ×N；真源在壳，exportPanel 经
   *  onChangeScale 回调推送更新——【波次2】取代 ls-export-scale 事件广播） */
  let exportScale = 2;
  /* 【2026-11-08 print-pack 波次2】纸张/白边档/板宽真源（docs/11 §3.8，与
   * exportScale 同款回调协议：exportPanel 挂载即推默认值，切换时再推——面板
   * 不持真源，生成时透传给 buildStickerExportBundle）。 */
  /** 导出纸张：'' = 工厂素材包模式（不选纸张，现行为零回归）；
   *  'a4'|'a3'|'letter'|'tabloid' = 纸张载体模式（id 与 paper.ts PAPER_SIZES 对齐） */
  let exportPaper = '';
  /** 导出白边档：'factory'=现役 8 设计 px（默认，零回归）；'home'=家用剪刀档
   *  4mm 白边+浅灰裁剪线（docs/11 §3.4） */
  let exportTier: 'home' | 'factory' = 'factory';
  /** 导出板宽档（mm）：纸张模式的 fit 路由与家用白边毫米换算唯一基准（docs/11 §3.1） */
  /* 【2026-11-08 v2】板宽由纸张自动推导（横放可印区宽，任意正 mm）——四档白名单退役 */
  let exportBoardMm: number = 300;

  /* ==================== rAF 渲染调度运行时态（2026-11-06 拖拽灵敏度专项） ==================== */

  let rafPending = false;
  let pendingMove: { p: Vec2; m: Modifiers } | null = null;

  /* ==================== 贴纸计数签名（【波次2】直调推送的去重键） ==================== */

  let lastStickerSig: string | null = null; // null=首发必广播（空场景签名 '' 也发）

  /* ==================== 实例 id 序列 ==================== */

  let idSeq = 100;

  /* ---- renderer 目录注入（工厂期一次；catalog 热替换后闭包自动跟手） ---- */
  setCatalog(catalogLookup);

  /* ==================== 左侧面板 ==================== */

  /** ResolvedAsset → 面板货架条目投影（面板不认识 AssetPreset 全貌，只消费
   *  id/label/src 三项——见 panel.PanelAsset；启动 opts.assets 与热切换
   *  api.setAssets 共用本投影） */
  function toPanelAssets(assets: readonly ResolvedAsset[]): PanelAsset[] {
    return assets.map((a) => ({ assetId: a.assetId, label: a.label, src: a.src }));
  }

  /** client → design（面板拖放落点换算，2026-11-11 视口感知修复）：经
   *  eventToDesign 走当前合成视图逆变换——纯 letterbox 版在 zoom/pan 后落点
   *  错位（audit §四连带 bug）。闭包读 let（canvasRect/view 随 resize/视口跟手）。 */
  const clientToDesignView = (x: number, y: number): Vec2 =>
    eventToDesign(
      { clientX: x, clientY: y } as unknown as MouseEvent,
      canvasRect ?? canvas.getBoundingClientRect(),
      view,
    );

  const panel: PanelHandle = createPanel({
    onAddAsset: addAssetFromLibrary,
    // 面板拖入画布落件（2026-11-06）：落手点 design 坐标直接给 addItemAt——
    // billboard clamp 画布内 / decal hitTestFace 定面+clamp 都在里面，
    // 且走管线提交（undo 可撤销），面板拖放不进画布手势状态机
    onAddAssetAt: addItemAt,
    onLayerRequest: onSetZBias,
    onFlipRequest: onFlip,
    onDelete: () => onDelete(),
  }, {
    // 初始货架（计划 §3 步骤 4：opts.assets 注入；热切换经 applyProject →
    // panel.setAssets 重建——同一条卡片生成路径，无第二种分支）
    assets: toPanelAssets(resolved.assets),
    toDesignClient: clientToDesignView,
  });

  /* ==================== 导出素材包坞（2026-11-05 贴纸项目导出） ====================
   * 右侧边栏（exportPanel）→ 导出引擎（export.ts buildStickerExportBundle）。
   * 倍率真源在壳：exportPanel 切换倍率时经 onChangeScale 回调推送（挂载时先推
   * 默认 2），壳持 exportScale 并在生成时传给引擎——面板不 import 引擎、
   * 不持参数真源（与 panel 同款"只发意图"纪律）。
   * 【波次2】贴纸数推送：渲染帧检测分件签名变化后直调 dockHandle.updateCounts
   * （取代 ls-sticker-count 事件桥）；背景抠底容差按当前项目 keyout 传入。
   * 【2026-11-08 print-pack 波次2】纸张/白边档/板宽真源同倍率（onChangePaper/
   * onChangeBorderTier/onChangeBoardWidth，挂载即推默认 ''/'factory'/300）。 */

  let dockHandle: ExportDockHandle | null = null;
  const dockRoot = document.getElementById('export-dock-root');
  if (dockRoot !== null) {
    dockHandle = createExportDock(dockRoot, {
      getStickerCount: () => store.scene.items.filter((it) => it.renderMode === 'billboard').length,
      // 生成素材包并下载 ZIP（单文件下载；文件清单回传给坞展示）
      generateAndDownload: async () => {
        const bundle = await buildStickerExportBundle(
          store.scene,
          store.faces,
          {
            scale: exportScale,
            // 背景抠底容差来自项目文档 background.keyout.tolerance（【波次2】
            // 参数化；未配置/坏值由导出侧回落缺省 16）
            backdropTolerance: projectBackground?.keyout?.tolerance,
            // 【2026-11-08 print-pack 波次2】纸张/白边档/板宽真源透传（export.ts
            // 侧均为可选字段：paper '' = 现行为零回归；boardWidthMm 恒传——工厂
            // 模式下仅作 manifest 毫米表锚点，纸张模式才是 fit/白边换算基准）
            paper: exportPaper,
            boardWidthMm: exportBoardMm,
            borderTier: exportTier,
            // 【2026-11-08 场景库往返】ZIP 附 scene.json（当前场景的信封化文档，
            // 与抽屉导出单档同一信封形状）——解包后可拖进抽屉「⬆ 导入」还原现场
            sceneJson: buildSceneEnvelopeText(docState.title, snapshotDoc()),
          },
          catalogLookup,
        );
        downloadBytes(bundle.zipName, bundle.zipBytes, 'application/zip');
        return {
          zipName: bundle.zipName,
          files: [
            { name: bundle.zipName, bytes: bundle.zipBytes.length },
            ...bundle.files.map((f) => ({ name: f.name, bytes: f.bytes.length })),
          ],
        };
      },
      // 成品套图预览（单张排版图：上成品/中尺寸/下贴纸切割；面板与 ZIP product.png 同源）
      renderProductSheet: () => renderProductSheetPreview(
        store.scene,
        store.faces,
        catalogLookup,
        projectBackground?.keyout?.tolerance,
      ),
      notify: (msg) => panel.notify(msg),
      // 【2026-11-08 导出登录软门】宿主注入的导出前置门原样透传给导出坞
      // （面板在主按钮点击时最先调用；undefined = 无门，旧调用方零回归）
      onExportGate: opts?.onExportGate,
      // 【波次2】倍率回调（取代 'ls-export-scale' dispatch）
      onChangeScale: (scale) => { exportScale = scale; },
      // 【2026-11-08 print-pack 波次2】纸张/白边档/板宽回调（同倍率回调协议：
      // 面板挂载即推默认值，此后每次单选切换再推；板宽收窄到合法四档防脏值入真源）
      onChangePaper: (paperId) => { exportPaper = paperId; },
      onChangeBorderTier: (tier) => { exportTier = tier; },
      onChangeBoardWidth: (mm) => {
        if (Number.isFinite(mm) && mm > 0) exportBoardMm = mm;
      },
    });
  }

  /* ==================== 多文档场景库（2026-11-08 壳层集成） ====================
   * 草稿门 + 自动保活 + 「我的场景」抽屉接线。存储（persistence.ts）与抽屉 UI
   * （libraryDrawer.ts）只提供契约面，语义编排全在本文件：
   *  - 草稿门：session 缺省 = 未入库草稿，画布随便玩不落库；第一次提交型操作
   *    （pushHistory → onCommittedForPersist）才建档——用户"真的在做东西"之前
   *    不制造空记录，列表里永远是有内容的场景；
   *  - 自动保活：入库后每次提交/撤销 500ms debounce putDoc 整条覆盖（连续小步
   *    操作合并成一次 IDB 写）；pagehide/visibilitychange 兜底 flush；
   *  - 容错：存储是 best-effort 增强绝不阻断编辑（handleStorageFailure 统一分
   *    诊）；抽屉挂载失败降级 no-op handle（exportPanel dockRoot 同款守卫）。 */

  /** 保活 debounce：提交后 500ms 再落库——步进旋转/连续拖拽这类小步提交
   *  合并为一次 IDB 写，别让存储跟手速赛跑 */
  const FLUSH_DEBOUNCE_MS = 500;

  /** 存储收口（命名避开壳状态 store）：openPersistence 零副作用（惰性开库），
   *  unavailable 要到首个操作时才暴露——由 handleStorageFailure 统一分诊 */
  const db = openPersistence();
  /** 不可恢复降级标志：unavailable（隐私模式/被禁）只 warn 一次、后续写全部
   *  跳过——破库不会自愈，逐次重试只会刷控制台 */
  let storageDisabled = false;

  /** 当前文档态（session 初始化；boot 恢复 ?doc= 时传全套，模板/新建=草稿态） */
  const docState: DocState = {
    id: session?.docId ?? null,
    rawDoc: session?.rawDoc ?? null,
    origin: session?.origin ?? { kind: 'blank' },
    title: session?.title ?? 'Untitled scene',
    createdAt: session?.createdAt ?? null,
    thumb: session?.thumb,
  };

  /* 保活运行时态：脏标记 + debounce 定时器 + 串行链。串行链（promise 队列）
   * 防重入：debounce 触发与 pagehide 兜底可能同时要求落库，链保证任一时刻
   * 至多一个 putDoc 在途，后到者看到清掉的脏标记自然 no-op。 */
  let docDirty = false;
  let flushTimer: number | null = null;
  let flushChain: Promise<void> = Promise.resolve();
  /** 最近一次缩略图成功采集时刻（波 2 节流基准；0 = 本会话还没采过——首个
   *  保活/建档必落一次采集）。只由 captureThumb 成功路径推进。 */
  let lastThumbAt = 0;

  /**
   * 存储失败分诊（多文档库设计 §六容错契约；所有 db 调用的 catch 都汇到这里）：
   *  - unavailable（隐私模式/被禁）：置位降级 + warn 一次——本会话继续编辑
   *    （仅内存），后续写全部跳过；
   *  - quota：用户可操作（导出/清理腾空间），notify 引导而非静默；
   *  - unknown / 非 PersistenceError：best-effort 吞掉（warn 落痕可排查）。
   */
  function handleStorageFailure(e: unknown): void {
    const code = e instanceof PersistenceError ? e.code : 'unknown';
    if (code === 'unavailable') {
      if (!storageDisabled) {
        storageDisabled = true;
        console.warn('[main] IndexedDB 不可用（隐私模式/被禁用），场景库降级为仅内存——本会话可继续编辑，刷新后不保留', e);
      }
      return;
    }
    if (code === 'quota') {
      panel.notify('Local storage is full — export a sticker pack or delete old scenes');
      return;
    }
    console.warn('[main] 场景库操作失败（best-effort 跳过）', e);
  }

  /** setMeta 的容错薄包装：`void db.setMeta(...)` 式调用点（applyProject 的
   *  lastDocId 跟手）失败会变成 unhandled rejection——统一经这里分诊后吞掉。 */
  function dbSetMetaSafe(key: string, value: unknown): void {
    db.setMeta(key, value).catch(handleStorageFailure);
  }

  /**
   * 当前文档快照（ProjectDoc JSON）：草稿门建档与每次保活共用的"存什么"。
   * 直通方案：docState.rawDoc 是普通对象 → 原样展开（作者 JSON 里的可选字段
   * crop/keyout 原样保留——投影是有损的，不能当基底），仅 scene 字段换成本刻
   * serializeScene 产物（引擎 SceneDocument JSON，schemaVersion 自带；恢复时
   * normalizeProject → loadScene 与 ?project= 完全同链路吃掉）。
   * 【2026-11-10 每文档画布】serializeScene 产物不含画布（引擎 Scene 无画布概念，
   * 白名单重建丢弃）——画布尺寸显式回填进信封的 scene.scene.canvas：这是
   * normalizeProject 幂等判定键（缺失=legacy 触发重标定迁移），丢了它重标定
   * 会对已迁移坐标二次变换（几何翻倍）。rawDoc 展开路径同样适用（rawDoc 已被
   * normalizeProject 原地升级为重标定后形状，但它的 scene 被整包替换）。
   * rawDoc 为 null（无原始文档的草稿，仅理论可达）→ projectDocFromResolved 投影兜底。
   */
  function snapshotDoc(): unknown {
    const raw = docState.rawDoc;
    const env = serializeScene(store.scene);
    const sceneWithCanvas = { ...env.scene, canvas: { ...designCanvasAsVec() } };
    const docOut: unknown = { schemaVersion: env.schemaVersion, scene: sceneWithCanvas };
    if (raw !== null && typeof raw === 'object' && !Array.isArray(raw)) {
      return { ...(raw as Record<string, unknown>), scene: docOut };
    }
    return projectDocFromResolved(docOut);
  }

  /** 当前画布的 Vec2 形状（designCanvas width/height → x/y，快照回填用） */
  function designCanvasAsVec(): Vec2 {
    const cv = designCanvas();
    return { x: cv.width, y: cv.height };
  }

  /**
   * ResolvedProject → ProjectDoc JSON 投影（snapshotDoc 的 rawDoc 缺失兜底）。
   * 有损兜底、仅理论上可达（session 缺省且从未有原始文档）：规范化时派生的
   * 字段（label 缺省=id、src 拼接终值）在此显式化——round-trip 语义不变，只是
   * "缺省"变"显式"；tag/color 属渲染运行时字段、aspectPx 属实测回写字段，投影
   * 一律不带（normalizeProject/loadScene 侧会重新派生或实测）。src 已是拼接
   * 终值，无需回写 assetsBase。scene 传入值 = snapshotDoc 已回填画布的信封
   * （画布幂等键不丢，理由见其头注）。
   */
  function projectDocFromResolved(sceneEnv?: unknown): unknown {
    return {
      background: { ...appliedProject.background },
      assets: appliedProject.assets.map((a) => ({
        id: a.assetId,
        label: a.label,
        src: a.src,
        renderMode: a.renderMode,
        ...(a.defaultWPx !== undefined ? { wpx: a.defaultWPx } : {}),
        ...(a.anchorX !== undefined ? { anchorX: a.anchorX } : {}),
        ...(a.anchorY !== undefined ? { anchorY: a.anchorY } : {}),
        ...(a.w !== undefined ? { w: a.w } : {}),
        ...(a.h !== undefined ? { h: a.h } : {}),
        ...(a.mountType !== undefined ? { mountType: a.mountType } : {}),
      })),
      scene: sceneEnv ?? serializeScene(store.scene),
    };
  }

  /**
   * 草稿门：返回当前文档的库 id，未入库才建档。所有提交型操作的入库入口——
   * 已入库直接回现有 id（零 IDB 流量）；未入库 createDoc（快照随建档一次落库，
   * 本次提交不必再写）。失败走 handleStorageFailure 返回 null，调用方各自降级
   * （提交钩子当无事发生、flush 保持脏等下次重试）。
   */
  /** 在途建档 promise（2026-11-08 P1-1 并发去重）：同一草稿的并发
   *  ensureDocRecord（连点风暴——同帧多次提交钩子——是实证场景）复用同一次
   *  createDoc，绝不一人一档。落到 null（存储失败）或成功回填 docState.id 后
   *  在 finally 清空，后续调用走常规路径重新尝试。 */
  let createInFlight: Promise<{ id: string; created: boolean } | null> | null = null;

  async function ensureDocRecord(): Promise<{ id: string; created: boolean } | null> {
    if (docState.id !== null) return { id: docState.id, created: false };
    createInFlight ??= (async (): Promise<{ id: string; created: boolean } | null> => {
      try {
        // 建档即首存：此刻的画布就是"第一次提交"的成果，快照随之落库。
        // 缩略图必采（波 2：首图不节流——一档只建一次档，没有"上一次"可比）。
        const thumb = captureThumb();
        if (thumb !== undefined) docState.thumb = thumb;
        const rec = await db.createDoc({
          title: docState.title,
          origin: docState.origin,
          doc: snapshotDoc(),
          ...(docState.thumb !== undefined ? { thumb: docState.thumb } : {}),
        });
        docState.id = rec.id;
        docState.createdAt = rec.createdAt;
        // lastDocId 跟手：无参启动恢复的是"最近在编的文档"，建档这个动作就是
        // "开始编它"（后续 putDoc 不再重复写 meta——归属没变过）
        await db.setMeta(META_LAST_DOC_ID, rec.id);
        // 状态栏文档名随建档点亮（草稿期间显示「未命名场景」占位）
        drawerHandle.setDocTitle(docState.title);
        // 与 openRecord 行为对齐（P2 修复）：?project= 会话下建档即"开始编
        // 当前档"，抹掉显式路由参数——否则 F5 按显式参数优先语义弹回模板草稿
        stripDocParamsFromUrl();
        return { id: rec.id, created: true };
      } catch (e) {
        handleStorageFailure(e);
        return null;
      } finally {
        createInFlight = null;
      }
    })();
    return createInFlight;
  }

  /** 提交点挂钩（6 处 pushHistory 成功之后各一行 `void onCommittedForPersist()`）：
   *  首次走草稿门建档（快照已随 createDoc 落库，不必再写）；已入库则标脏交给
   *  debounce 保活。 */
  function onCommittedForPersist(): void {
    void ensureDocRecord().then((r) => {
      if (r !== null && !r.created) markDirty();
    });
  }

  /** 标脏 + 起 debounce（计时器已在途则沿用——连续提交合并成一次写） */
  function markDirty(): void {
    docDirty = true;
    if (flushTimer !== null) return;
    flushTimer = window.setTimeout(() => {
      flushTimer = null;
      void flushNow();
    }, FLUSH_DEBOUNCE_MS);
  }

  /** 取消在途 debounce（文档归属切换/删除时用：脏标记归属"当前文档"，归属
   *  要换了，迟到的 flush 不能再按旧归属落库） */
  function cancelPendingFlush(): void {
    if (flushTimer !== null) {
      window.clearTimeout(flushTimer);
      flushTimer = null;
    }
  }

  /**
   * 立即落盘（绕过 debounce 的直通口）：存储已降级/未脏 no-op；否则挂上串行链
   * 防重入。抽屉 openDoc（切换前先保住当前文档）与关页兜底都走这里。
   * captureThumbNow（波 2）：false = 纯写已有 thumb 不重采——关页兜底路径用
   * （pagehide 里跑几十 ms 的 WebP 编码纯浪费，画布可能马上就没了）；省缺 =
   * 采（受 5s 节流约束，见 doFlush）。
   */
  function flushNow(captureThumbNow = true): Promise<void> {
    if (storageDisabled || !docDirty) return Promise.resolve();
    const run = flushChain.then(() => doFlush(captureThumbNow));
    // 链自身吞错（doFlush 内部已分诊到 handleStorageFailure）：失败不能毒化
    // 排在后面的下一次 flush
    flushChain = run.then(() => undefined, () => undefined);
    return run;
  }

  /** 串行链上的单次落库：草稿门（必要时建档）→ 缩略图节流采集 → putDoc
   *  整条覆盖 → 清脏 */
  async function doFlush(captureThumbNow: boolean): Promise<void> {
    if (storageDisabled || !docDirty) return; // 排队期间被降级/已被别的 flush 清脏：no-op
    const r = await ensureDocRecord();
    if (r === null) return; // 存储失败：保持脏（unavailable 已关闸；quota/unknown 等下次重试）
    // 缩略图节流（波 2 设计定稿）：WebP 编码几十 ms 不该每次保活都跑——距
    // 上次成功采集超过 5s 才重采。建档路径（ensureDocRecord 内）刚必采过，
    // lastThumbAt 刚推进，这里的节流自然挡住同帧重复采集。
    if (captureThumbNow && Date.now() - lastThumbAt > THUMB_MIN_INTERVAL_MS) {
      const thumb = captureThumb();
      if (thumb !== undefined) docState.thumb = thumb;
    }
    try {
      await db.putDoc({
        id: r.id,
        title: docState.title,
        // createdAt 正常在建档时已回填（?? 兜底 session 手传 null 的边角）
        createdAt: docState.createdAt ?? Date.now(),
        updatedAt: Date.now(),
        origin: docState.origin,
        doc: snapshotDoc(),
        // 缩略图原样带回（captureThumb 失败/未到节流点时保持旧图——绝不因
        // 缩略图缺席把记录上已有的图抹掉）
        ...(docState.thumb !== undefined ? { thumb: docState.thumb } : {}),
        envelopeVersion: 1,
      });
    } catch (e) {
      handleStorageFailure(e);
      return; // 保持脏：下次提交/切页重试
    }
    docDirty = false;
  }

  /* ---- 「我的场景」抽屉接线（exportPanel 同款模式） ----
   * no-op handle 先行 + try/catch 包 createLibraryDrawer：抽屉挂载失败（DOM
   * 异常/样式注入炸了）降级为无抽屉，绝不杀死编辑器。回调失败协议：listDocs
   * 的 PersistenceError 直接透传给抽屉层展示（抽屉 catch 后行内提示+落痕）；
   * 其余回调体内的 db 调用 try/catch → handleStorageFailure 分诊后 resolve 返回
   * ——错误已各就各位（warn/quota notify），不必再让抽屉二次报错。波 2 起增补
   * 复制/导出/导入/重置四回调（实现见下方「波 2」区段）：库层失败同上分诊，
   * 业务性失败 reject 中文原因交抽屉行内展示。 */
  let drawerHandle: LibraryDrawerHandle = { open() {}, close() {}, refresh() {}, setDocTitle() {} };
  try {
    const drawerCallbacks: LibraryDrawerCallbacks = {
      listDocs: () => db.listDocs(),
      openDoc: (id) => openDocFromLibrary(id),
      renameDoc: (id, title) => renameDocInLibrary(id, title),
      deleteDoc: (id) => deleteDocFromLibrary(id),
      copyDoc: (id) => copyDocInLibrary(id),
      exportDoc: (id) => exportDocFromLibrary(id),
      importDoc: (file) => importDocFromLibrary(file),
      resetToTemplate: () => resetToTemplateInLibrary(),
      // 云端保存（2026-11-08）：仅宿主注入 onCloudSave 时暴露能力（抽屉按钮
      // 随之渲染）——实现见 cloudSaveDocFromLibrary。
      ...(opts?.onCloudSave !== undefined
        ? { cloudSaveDoc: () => cloudSaveDocFromLibrary() }
        : {}),
      getCurrentDocId: () => docState.id,
    };
    drawerHandle = createLibraryDrawer(drawerCallbacks);
  } catch (e) {
    console.warn('[main] 场景库抽屉挂载失败（降级为无抽屉）', e);
  }
  // 初始标签：已入库（boot 恢复 ?doc=）显标题；未入库草稿显占位「未命名场景」
  drawerHandle.setDocTitle(docState.id !== null ? docState.title : null);

  /** 抽屉「打开」：先 flush 保住当前文档 → 读记录 → openRecord 打开。绝不丢
   *  当前场景：normalize/applyProject 抛错只 notify——applyProject 校验全过才
   *  改壳状态，失败路径当前画布原封不动。readDoc 之后的全部打开动作收在
   *  openRecord（波 2 起 importDoc 复用同一条打开链，行为逐字一致）。 */
  async function openDocFromLibrary(id: string): Promise<void> {
    await flushNow(); // 当前文档的在途改动先落库（草稿门：未入库草稿此刻建档）
    let rec: SceneDocRecord | null;
    try {
      rec = await db.readDoc(id);
    } catch (e) {
      handleStorageFailure(e);
      // 失败要 reject 交抽屉 reportFail 行内展示（P2 修复）：静默 resolve 会让
      // 抽屉当成功关抽屉，用户零反馈。库层分诊（降级 warn/quota notify）已在
      // handleStorageFailure 各就各位，这里补面向用户的中文原因
      throw new Error(`Failed to read the scene record: ${e instanceof Error ? e.message : String(e)}`);
    }
    if (rec === null) {
      // 列表快照与库脱节（记录在别处被删）：刷新列表纠正，不装成功
      panel.notify('This scene no longer exists');
      drawerHandle.refresh();
      return;
    }
    try {
      await openRecord(rec);
    } catch (e) {
      panel.notify(`Failed to open (kept the current scene): ${e instanceof Error ? e.message : String(e)}`);
      return;
    }
  }

  /** 抽屉「改名」：整条覆盖（putDoc 契约：createdAt/origin/doc 原样保留，只动
   *  title/updatedAt）；改的是当前文档则同步状态栏标题 */
  async function renameDocInLibrary(id: string, title: string): Promise<void> {
    const trimmed = title.trim();
    if (trimmed === '') return; // 空标题无操作（不报错也不刷新）
    let rec: SceneDocRecord | null;
    try {
      rec = await db.readDoc(id);
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    if (rec === null) return; // 记录已消失（并发删除）：无操作
    try {
      await db.putDoc({ ...rec, title: trimmed, updatedAt: Date.now() });
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    if (docState.id === id) {
      docState.title = trimmed;
      drawerHandle.setDocTitle(trimmed);
    }
    drawerHandle.refresh();
  }

  /** 抽屉「删除」：删的是当前文档 → 画布内容转回未入库草稿（不清画布！用户
   *  删的是"存档"不是"画布"），下次提交型操作经草稿门重新建档 */
  async function deleteDocFromLibrary(id: string): Promise<void> {
    try {
      await db.deleteDoc(id); // 幂等（persistence 契约）：删不存在的 id 不报错
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    if (docState.id === id) {
      docState.id = null;
      docState.createdAt = null;
      docState.origin = { kind: 'blank' };
      docState.title = 'Untitled scene';
      // 缩略图随归属作废（P2 修复）：留着它，下次草稿门建档/保活会把已删档的
      // 旧缩略图写进新档（docState 是落库唯一真源，归属切换必须整体替换）
      docState.thumb = undefined;
      drawerHandle.setDocTitle(null);
      // 脏标记随归属作废：留着它，pagehide 兜底 flush 会经草稿门"复活"一条
      // 未命名记录——用户刚删完，不该无操作再生一条
      cancelPendingFlush();
      docDirty = false;
      panel.notify('Scene deleted — the canvas is now an unsaved draft');
    }
    drawerHandle.refresh();
  }

  /** 抽屉「☁ 云端保存」（2026-11-08 云保存接线）：先落库（flushNow + 草稿门
   *  建档——未入库草稿此刻拿到 docId），再快照交宿主的 onCloudSave（网络/
   *  鉴权/映射全归壳层，vanilla 层零 auth 依赖）。Promise 协议：reject 的中文
   *  原因交抽屉 reportFail；存储降级（建档 null）显式 reject 不装成功。 */
  async function cloudSaveDocFromLibrary(): Promise<void> {
    if (opts?.onCloudSave === undefined) return; // 理论不可达（按钮仅在有回调时渲染）
    await flushNow();
    const r = await ensureDocRecord();
    if (r === null) {
      throw new Error('Local storage unavailable — cannot save to cloud');
    }
    await opts.onCloudSave({ docId: r.id, title: docState.title, doc: snapshotDoc() });
  }

  /* ---- 波 2：复制 / 导出 / 导入 / 重置为模板（LibraryDrawerCallbacks 增补） ----
   * 失败协议沿用上面的既有模式：库层失败（PersistenceError 系）→ try/catch →
   * handleStorageFailure 分诊后 resolve（warn/quota notify 已各就各位，不让抽屉
   * 二次报错）；业务性失败（记录消失 / 文件非法 / 来源不符）→ reject 中文原因，
   * 由抽屉行内消息展示。缩略图（波 2 数据项）三处落库点：建档必采
   * （ensureDocRecord）、保活按 5s 节流重采（doFlush）、重置为模板时清除。 */

  /** 缩略图节流间隔（波 2 设计定稿）：WebP 编码几十 ms，不值得每次保活都跑 */
  const THUMB_MIN_INTERVAL_MS = 5000;
  /** 缩略图宽（px）；高按 16:9 等比取整（320×180） */
  const THUMB_WIDTH = 320;

  /**
   * 从 #cv 采集当前画布缩略图（波 2）：画到固定尺寸离屏 canvas，WebP 0.8 编码
   * 成 dataURL。浏览器不支持 toDataURL('image/webp') 时会静默回退 PNG——结果
   * 不以 data:image/webp 开头也照用（能进 <img> 的 dataURL 就是合法缩略图）。
   * canvas 被 taint（画过跨域图）时 toDataURL 抛错 → catch 静默跳过：缩略图是
   * best-effort 增强，失败绝不影响保存主链路（与 handleStorageFailure 同基调）。
   * 成功路径推进 lastThumbAt（节流基准）。
   */
  function captureThumb(): string | undefined {
    try {
      const off = document.createElement('canvas');
      const cv = designCanvas(); // 【2026-11-10 画布参数化】缩略图比例随当前文档画布
      off.width = THUMB_WIDTH;
      off.height = Math.round((THUMB_WIDTH * cv.height) / cv.width);
      const octx = off.getContext('2d');
      if (octx === null) return undefined;
      // 【2026-11-09 滚轮缩放】不再 drawImage 主画布（视口 zoom>1 时拍到的会是
      // 放大局部）——离屏独立 fit 视图重绘一帧：缩略图永远全局视角，且用干净
      // extras（不带参考线/手势预览/跨面预览），比拍主画布更稳定。
      drawFrame(
        octx,
        store.lastRender,
        store.faces,
        store.scene,
        { pendingFaceId: null, pendingDenied: false, handleTargetId: null, gesturePreview: null },
        { scale: off.width / cv.width, offsetX: 0, offsetY: 0 },
        1,
      );
      const data = off.toDataURL('image/webp', 0.8);
      lastThumbAt = Date.now();
      return data;
    } catch {
      return undefined; // taint / 编码失败：本轮没有缩略图，保存链路照常
    }
  }

  /** 导出文件名净化：Windows 非法字符与控制字符 → '_'；Windows 保留设备名
   *  （con/prn/aux/nul/com1-9/lpt1-9，含「名.扩展」形态——「con.txt」在
   *  Win32 命名空间同样是设备名）前缀 '_' 避开；首尾空白/点去除；超 100 字符
   *  截断（NTFS 单组件上限远大于此，留余量防路径超长；截断可能再露出尾点/
   *  尾空格，复trim一次）；剥完为空回落「场景」（产出纯文件名主干，扩展名
   *  .scene.json 另拼） */
  function sanitizeFileName(name: string): string {
    let cleaned = name
      .replace(/[\\/:*?"<>|\u0000-\u001f\u007f]/g, '_')
      .replace(/^[.\s]+|[.\s]+$/g, '');
    if (/^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i.test(cleaned)) {
      cleaned = `_${cleaned}`;
    }
    if (cleaned.length > 100) {
      cleaned = cleaned.slice(0, 100).replace(/[.\s]+$/g, '');
    }
    return cleaned === '' ? '场景' : cleaned;
  }

  /**
   * 抹掉 URL 里的文档路由参数（波 2 遗留裁决项，用户已批继续；2026-11-10 键位
   * 随全站 id 化更新——?project=/?shell= 退役删牌，?template=/?task= 补入，
   * ?doc= 沿用）。解析虽已上移 pages/EditorPage.tsx，恢复语义不变：显式参数
   * 经 initialDoc 进 boot 时跳过 lastDocId 恢复。不在打开文档后抹掉它们，F5
   * 永远弹回参数指向的旧档（?template= 弹回 pristine 模板、?task= 重跑任务
   * 通道）；抹掉后无参启动走 lastDocId，恰好落在刚打开的这一档。实现：重建
   * URLSearchParams 逐项拷贝、跳过三键——其余无关 query 参数原样保留（含重复
   * 键序）；hash 原样保留；三个键都不在时不动 URL（避免无谓的 history 替换）。
   */
  function stripDocParamsFromUrl(): void {
    const kept = new URLSearchParams();
    let changed = false;
    for (const [key, value] of new URLSearchParams(window.location.search)) {
      if (key === 'template' || key === 'task' || key === 'doc') {
        changed = true;
        continue;
      }
      kept.append(key, value);
    }
    if (!changed) return;
    const query = kept.toString();
    window.history.replaceState(
      null,
      '',
      `${window.location.pathname}${query !== '' ? `?${query}` : ''}${window.location.hash}`,
    );
  }

  /**
   * 打开一条库记录（openDoc 与 importDoc 共用的「readDoc 之后」全部动作，波 2
   * 重构收口）：normalizeProject → applyProject（session 全套，缩略图归属随行）
   * → lastDocId meta 幂等兜底 → 抹 URL 参数 → 刷新抽屉「当前」高亮。
   * normalizeProject/applyProject 抛错原样上抛——失败路径不碰 docState
   * （applyProject 保证校验全过才改壳状态），提示方式归调用方：openDoc notify
   * 保留当前场景；importDoc 整体 reject。
   */
  async function openRecord(rec: SceneDocRecord): Promise<void> {
    // 恢复与 ?project= 完全同链路：normalizeProject → applyProject；session
    // 全套透传（归属/标题/建档时间/缩略图跟着记录走）
    const next = normalizeProject(rec.doc);
    applyProject(next, {
      docId: rec.id,
      rawDoc: rec.doc,
      origin: rec.origin,
      title: rec.title,
      createdAt: rec.createdAt,
      ...(rec.thumb !== undefined ? { thumb: rec.thumb } : {}),
    });
    // lastDocId 跟手（applyProject(session) 已写过一次，此处幂等兜底——同值
    // meta 双写无害，"打开=最近"语义不依赖 applyProject 内部分支顺序）
    try {
      await db.setMeta(META_LAST_DOC_ID, rec.id);
    } catch (e) {
      handleStorageFailure(e); // meta 失败不阻断：文档已打开，只影响下次无参恢复
    }
    // 打开成功即抹显式路由参数：此后 lastDocId 是唯一的"最近文档"指针（见
    // stripDocParamsFromUrl 头注——显式参数优先级高于恢复，不抹 F5 弹回旧档）
    stripDocParamsFromUrl();
    drawerHandle.refresh(); // 「当前」高亮随 getCurrentDocId 走到新当前档
  }

  /** 抽屉「复制副本」（波 2）：flush 当前（副本=所见）→ 读源记录 → 新建记录
   *  （title + ' 副本'，doc/origin/thumb 原样继承）→ 刷新列表。不切换场景——
   *  复制完用户仍编辑原文档。 */
  async function copyDocInLibrary(id: string): Promise<void> {
    await flushNow(); // 复制当前档前先落库：副本内容=此刻所见
    let rec: SceneDocRecord | null;
    try {
      rec = await db.readDoc(id);
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    if (rec === null) {
      // 列表快照与库脱节（记录在别处被删）：拒绝并先刷新列表纠正
      drawerHandle.refresh();
      throw new Error('This scene no longer exists and cannot be duplicated');
    }
    try {
      await db.createDoc({
        title: `${rec.title} copy`,
        origin: rec.origin,
        doc: rec.doc,
        ...(rec.thumb !== undefined ? { thumb: rec.thumb } : {}),
      });
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    drawerHandle.refresh();
  }

  /**
   * 信封化场景文档 JSON 文本（【2026-11-08 场景库往返】共用小助手）：抽屉
   * 「导出单档」与导出坞 ZIP 的 scene.json 共用同一信封形状
   * { kind:'layerscape-scene-export', envelopeVersion:1, title, exportedAt, doc }
   * ——抽屉导入 importDocFromLibrary 的信封识别分支正好吃它（素材包用户解包
   * 后可把 scene.json 直接拖进「⬆ 导入」还原编辑现场）。title/doc 由调用方
   * 注入（单档导出=库记录 rec.title/rec.doc；ZIP=当前 docState.title +
   * snapshotDoc()），exportedAt 统一取此刻。
   */
  function buildSceneEnvelopeText(title: string, doc: unknown): string {
    return JSON.stringify(
      { kind: 'layerscape-scene-export', envelopeVersion: 1, title, exportedAt: Date.now(), doc },
      null,
      2,
    );
  }

  /** 抽屉「导出单档」（波 2）：当前档先 flush（导出=所见）→ 读记录 → 组信封
   *  → Blob + a[download] 触发浏览器下载。下载助手就地实现（单档 JSON 信封
   *  ≠ export.ts 的素材包/打印管线产物，职责不同；且那边是并行活跃区）。
   *  revoke 延后回收（export.downloadBytes 同款手法：立即 revoke 在部分浏览器
   *  会打断下载）。 */
  async function exportDocFromLibrary(id: string): Promise<void> {
    if (id === docState.id) await flushNow(); // 导出当前档：先落库，导出=所见
    let rec: SceneDocRecord | null;
    try {
      rec = await db.readDoc(id);
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    if (rec === null) {
      drawerHandle.refresh();
      throw new Error('This scene no longer exists and cannot be exported');
    }
    const blob = new Blob([buildSceneEnvelopeText(rec.title, rec.doc)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    try {
      const a = document.createElement('a');
      a.href = url;
      a.download = `${sanitizeFileName(rec.title)}.scene.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    }
  }

  /** 抽屉「导入 JSON」（波 2）：文件名 .json 闸（大小写不敏感）→ 解析（语法
   *  错拒）→ 信封/裸 ProjectDoc 双形状识别 → normalizeProject + precheckSceneDoc
   *  深检（打不开的文档绝不入库，P1-3 起与 applyProject 全链对齐）→ flush 当前
   *  （导入要换场景，先保住）→ createDoc（origin.kind='import'，title 取信封
   *  title/文件名去 .json/缺省兜底）→ openRecord 打开 → 抽屉刷新（openRecord
   *  尾部）。解析/试载失败 reject（message 原样带上可诊断）；库层失败走
   *  handleStorageFailure。 */
  async function importDocFromLibrary(file: File): Promise<void> {
    if (!file.name.toLowerCase().endsWith('.json')) {
      throw new Error('Only .json files are supported');
    }
    let parsed: unknown;
    try {
      parsed = JSON.parse(await file.text());
    } catch {
      throw new Error('不是有效 JSON 文件');
    }
    // 信封识别：{ kind:'layerscape-scene-export', doc, ... } → 取 doc/title；
    // 其余形状（含缺 doc 键的信封）整包视作裸 ProjectDoc——normalizeProject
    // 会对残缺形状大声报错，报错即导入失败，不猜
    let doc: unknown = parsed;
    let title: string | undefined;
    if (
      typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed) &&
      (parsed as Record<string, unknown>).kind === 'layerscape-scene-export' &&
      'doc' in parsed
    ) {
      const envelope = parsed as Record<string, unknown>;
      doc = envelope.doc;
      title = typeof envelope.title === 'string' && envelope.title !== '' ? envelope.title : undefined;
    }
    // 试载闸（与 boot.tryOpenStoredDoc 同款预检，P1-3 起升级为深检）：
    // normalizeProject 拦结构损坏 + precheckSceneDoc 跑 applyProject 同款全链
    // （loadScene→deriveFaces→validateRequired）——「打不开的文档绝不入库」
    // 才真正成立（旧双闸会放过 required 违例的僵尸档）。报错 message 带字段
    // 路径/原因，原样上抛即可定位；applyProject 稍后再跑一次全链是幂等重复，
    // 取舍见 precheckSceneDoc 头注
    const resolved = normalizeProject(doc);
    precheckSceneDoc(resolved);
    await flushNow(); // 导入会换场景：当前文档的在途改动先落库（草稿门建档）
    const baseName = file.name.replace(/\.json$/i, '');
    let rec: SceneDocRecord;
    try {
      rec = await db.createDoc({
        // 标题三级兜底（P2 修复）：信封 title（识别分支已滤空串）→ 文件名去
        // .json → 缺省「未命名场景」——裸档名为空串（如「.json」文件）时不产空标题
        title: title || baseName || '未命名场景',
        origin: { kind: 'import', label: file.name },
        doc,
      });
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    try {
      await openRecord(rec);
    } catch (e) {
      // 理论边角：试载双闸已过，applyProject 的 deriveFaces/required 失败面极
      // 小；万一中招——记录已入库、画布保留当前场景，如实提示不装成功
      panel.notify(`Imported scene was saved but failed to open (kept the current scene): ${e instanceof Error ? e.message : String(e)}`);
      drawerHandle.refresh();
      return;
    }
  }

  /** 抽屉「重置为模板」（波 2）：仅当前档 origin.kind==='template' 且 url 存在
   *  时有意义（不满足即 reject——confirm 警示由抽屉层负责，这里只管执行）。
   *  流程：flushNow 排空在途链（P1-2）→ loadProjectDoc 拉模板 → 试载闸 →
   *  就地覆盖当前记录（挂 flushChain 同队列；id 保留，title/origin/doc 全换
   *  模板新值，thumb 不带=清除——旧缩略图画的是被覆盖掉的场景，留着就是错图）
   *  → applyProject 换场景 → 标题/meta/列表跟手。 */
  async function resetToTemplateInLibrary(): Promise<void> {
    // 先排空在途落库链（2026-11-08 P1-2 修复）：脏窗口里点重置时，可能有一笔
    // 旧场景的 flush 已挂/将挂上串行链——不排空，模板覆盖写可能插队到它前面，
    // 迟到的旧场景 flush 随后把记录写回旧场景（画布已重置、IDB 还是旧档）。
    await flushNow();
    const origin = docState.origin;
    if (origin.kind !== 'template' || typeof origin.url !== 'string' || origin.url === '') {
      throw new Error('当前场景不来自模板，无法重置');
    }
    const templateUrl = origin.url;
    // label 缺省兜底：boot 模板会话必有 label，防御非规范来源
    const templateLabel = typeof origin.label === 'string' && origin.label !== '' ? origin.label : '模板场景';
    // loadProjectDoc = fetch + normalizeProject（错误 message 含 HTTP 状态/url，
    // 原样上抛给抽屉展示即可定位）
    const { raw, resolved } = await loadProjectDoc(templateUrl);
    // 试载闸（importDoc 同款）：把"记录已覆盖、画布却打不开"的半途态拦在
    // putDoc 之前——模板文档再坏也不能把当前档覆盖成打不开的形状
    loadScene(resolved.scene);
    // 未入库草稿（模板刚打开还没提交过任何操作）：库里没有记录可覆盖，拉到
    // 新模板直接换场景即可，归属仍是草稿（下次提交照走草稿门建档）
    if (docState.id === null) {
      applyProject(resolved, {
        docId: null,
        rawDoc: raw,
        origin: { kind: 'template', url: templateUrl, label: templateLabel },
        title: templateLabel,
        createdAt: null,
      });
      return;
    }
    const docId = docState.id;
    // 模板覆盖写挂串行链（P1-2 修复的另一半）：与既有 flush 同队列——开头的
    // flushNow 排空后，覆盖写前的排队期间又到期的 debounce flush 会先于本写
    // 落库，本写永远排在它们后面（链的次序保证）；成功后 cancelPendingFlush
    // + 清脏使后续 flush no-op，旧场景不可能再回写模板档。链吞错不让本写
    // 失败毒化后续 flush。
    const putRun = flushChain.then(async () => {
      await db.putDoc({
        id: docId,
        title: templateLabel,
        // createdAt 正常已回填（?? 兜底 session 手传 null 的边角，与 doFlush 同款）
        createdAt: docState.createdAt ?? Date.now(),
        updatedAt: Date.now(),
        origin: { kind: 'template', url: templateUrl, label: templateLabel },
        doc: raw,
        // thumb 不带 = 清除（putDoc 整条覆盖）：旧缩略图描述的是被覆盖前的场景
        envelopeVersion: 1,
      });
    });
    flushChain = putRun.then(() => undefined, () => undefined);
    try {
      await putRun;
    } catch (e) {
      handleStorageFailure(e);
      return;
    }
    // 记录已被模板覆盖：旧场景的在途脏改动（含旧 thumb）就此作废——这里先清
    // 一次是防 applyProject 万一抛错后，pagehide 兜底 flush 把旧场景写回模板
    // 记录（applyProject 成功路径本就会清，重复清是幂等的）
    cancelPendingFlush();
    docDirty = false;
    docState.thumb = undefined;
    // applyProject 自带清撤销栈 = 新时间线：这是"重置"语义的一部分——重置后
    // undo 回不到重置前的场景，与抽屉层 confirm 的「覆盖不可撤销」一致。
    // session 全套透传换归属（rawDoc=模板原始 JSON，快照直通方案的新基底）。
    applyProject(resolved, {
      docId,
      rawDoc: raw,
      origin: { kind: 'template', url: templateUrl, label: templateLabel },
      title: templateLabel,
      createdAt: docState.createdAt,
    });
    drawerHandle.setDocTitle(templateLabel); // 幂等兜底（applyProject(session) 已刷过）
    dbSetMetaSafe(META_LAST_DOC_ID, docId); // 重置后仍是"最近在编"（meta 失败不阻断）
    drawerHandle.refresh(); // 列表里该档的标题/来源徽标已变，重拉纠正
  }

  /* ---- 关页兜底（best-effort）：pagehide/切后台时把脏改动立刻 flush。IDB 写
   *  在 pagehide 里通常能完成（浏览器给页面收尾窗口），但不作保证——正常路径
   *  靠 debounce 保活，这里只是把"最后 500ms 内的提交"随页面丢失的概率压到
   *  最小。flushNow(false)：纯写已有 thumb 不重采（波 2）——收尾窗口里跑
   *  几十 ms 的 WebP 编码纯浪费，画布马上就要没了。 */
  window.addEventListener('pagehide', () => { void flushNow(false); });
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) void flushNow(false); // 同 pagehide 兜底语义
  });

  /* ==================== 初始化（store 构造） ==================== */

  function initStore(): ShellStore {
    // 占位初始场景（【波次2】makeInitialScene 参数化后不再携带写死数据）：
    // 零物品 + 项目场景的七点几何（loadScene 纯函数预解析一次）。真实场景/
    // 面缓存/渲染包全部由 applyProject 的正式载入链重建——占位态在同一同步帧
    // 内被整体替换（用户永远看不到），作用仅是让面板/坞/事件绑定在正式载入前
    // 持有合法可画的空态（零 items 对任意项目数据都管线安全）。
    const scene = makeInitialScene(loadScene(resolved.scene).geometry.points);
    const faces = deriveFaces(scene.geometry, scene.projectionMode); // 构造性校验（§4.1）
    const result = runPipeline(
      { scene, faces, drag: null, options: { snapEnabled } },
      { seq: 0, scene },
    );
    return {
      scene: result.scene,
      lastValid: result.lastValid,
      faces,
      lastRender: result.render,
      drag: null,
      state: 'Idle',
      pendingFaceId: null,
      pendingDenied: false,
      selectedIds: new Set<string>(),
      lastPointer: { x: DEFAULT_CANVAS.x / 2, y: DEFAULT_CANVAS.y / 2 },
      modifiers: { alt: false, shift: false, ctrl: false },
      frameMs: 0,
      binSeq: 0,
      history: emptyHistory(),
      gesture: null,
    };
  }

  /* ==================== 每帧渲染 ==================== */

  /** 【2026-11-09 滚轮缩放】fit 基底（画布元素 CSS 尺寸 → letterbox 视图）。
   *  基底只随容器尺寸变（resize）；用户 zoom/pan 叠加其上（applyViewport）。 */
  function fitBase(): ViewTransform {
    return computeView(canvas.clientWidth, canvas.clientHeight);
  }

  /** 【2026-11-09 滚轮缩放→触屏 P0】应用用户视口：基底 × zoom/pan → view；
   * 物理缓冲按**两档量化**超采样（zoom>1.25 → 2 档，位图贴纸源分辨率有限，
   * 更高超采样无细节可捞）+ backing 面积预算（quantizeSupersample：iOS 单
   * canvas 16.77M 上限保护，超限降 ss 再降等效 dpr）。档位/等效 dpr 不变时
   * 不动 canvas.width（每次重设都清缓冲重分配 + renderer shellBlitCache
   * 重建——旧 min(zoomK,2) 连续浮点在 1<zoom<2 区间逐滚轮事件重设，纯浪费）。
   * 【2026-11-11 触摸批】pan 先经 clampViewPan 单点钳制——wheel/pinch/panDrag
   * 三条输入路径全部经此（放大切断修复：内容矩形恒覆盖视口，位图边缘不再
   * 裁掉房间图；zoom<1 内容居中）。 */
  function applyViewport(): void {
    const clamped = clampViewPan(fitBase(), zoomK, panX, panY, canvas.clientWidth, canvas.clientHeight);
    panX = clamped.panX;
    panY = clamped.panY;
    view = composeZoomView(fitBase(), zoomK, panX, panY);
    const q = quantizeSupersample(zoomK, canvas.clientWidth, canvas.clientHeight, dprScale);
    if (q.ss !== supersample || q.dpr !== renderDpr) {
      supersample = q.ss;
      renderDpr = q.dpr;
      canvas.width = Math.round(canvas.clientWidth * renderDpr * supersample);
      canvas.height = Math.round(canvas.clientHeight * renderDpr * supersample);
    }
    renderFrame();
  }

  function resize(): void {
    const dpr = window.devicePixelRatio || 1;
    // 【2026-11-06 画布变形修复】可用区 = #stage 内容盒（clientWidth 含 padding，
    // 减实际 padding 得画布可占区域——读 computed style 不硬编码，CSS 改了自动跟随）
    const cs = getComputedStyle(stage);
    const availW = Math.max(0, stage.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight));
    const availH = Math.max(0, stage.clientHeight - parseFloat(cs.paddingTop) - parseFloat(cs.paddingBottom));
    /* 【2026-11-13 放大视口修复（用户真机反馈：放大后被裁到一个固定范围）】
     * 画布元素 = **整个 #stage 可用区**（视口窗口），不再缩成 letterbox fit 尺寸。
     * 旧实现元素 = designCanvas × fitScale，字母框落在元素外——放大时窗口大小
     * 恒定，zoom 只能"裁"不能"看到更多"，正是"被固定成一个大小范围"的观感
     * （实测 390×844 手机上放大到 294% 时上下各浪费 112px 的 stage 空间）。
     * 100% 视图视觉零变化：computeView 的 letterbox 数学本就输出居中 offset，
     * 只是字母框从 stage 外侧挪到画布内（画布透明，露出同一底色）。
     * 物理缓冲面积随窗口变大——quantizeSupersample 的面积预算照旧兜底。 */
    canvas.style.width = `${availW}px`;
    canvas.style.height = `${availH}px`;
    dprScale = dpr;
    // 【2026-11-06 拖拽灵敏度】事件坐标换算用的 rect 缓存在此刷新（指针事件期
    // 不再逐次 getBoundingClientRect 强制布局）；【2026-11-09 滚轮缩放】#stage
    // 矩形同款缓存（overlay 摆位在 renderFrame 每帧换算——zoom 平移后按钮要
    // 跟手，不能只在 resize 设一次）。两处刷新必须先于 applyViewport→renderFrame。
    canvasRect = canvas.getBoundingClientRect();
    stageRect = stage.getBoundingClientRect();
    // 物理缓冲尺寸在 applyViewport 内按超采样档统一维护（resize 后 ss 未必
    // 变，但 dpr 可能跨屏变化——强制走一次重设分支：临时置 -1 使 ss 判定失效）
    supersample = -1;
    applyViewport();
  }

  function schedulePointerMove(): void {
    if (rafPending) return;
    rafPending = true;
    requestAnimationFrame(() => {
      rafPending = false;
      const evt = pendingMove;
      pendingMove = null;
      if (evt !== null) onPointerMove(evt.p, evt.m);
    });
  }

  function renderFrame(): void {
    (window as any).__lsRenderCount = ((window as any).__lsRenderCount ?? 0) + 1; // 排障/性能探针
    const target = handleTargetId();
    /* A：手势本地预览（§5.6 拒绝式变体：手势中渲染 pending 值，scene 不动）。
     * 【2026-11-08 无框交互 v5】双手势：resize（腿拉伸）预览 wPx/等比 w/h+u/v；
     * rotate（拖拽旋转回归）预览 pendingRotation——billboard 透传渲染器变换路径
     * （预览即松手终态），decal 预览锚点 = 居中换算锚点（与落位同式零跳变）。 */
    const g = store.gesture;
    let gesturePreview: RenderExtras['gesturePreview'] = null;
    if (g !== null) {
      if (g.before.renderMode === 'billboard') {
        gesturePreview = {
          kind: 'billboard',
          itemId: g.itemId,
          wPx: g.pendingBB?.wPx ?? (g.before.renderMode === 'billboard' ? g.before.wPx : 0),
          ...(g.pendingBB !== undefined ? { x: g.pendingBB.x, y: g.pendingBB.y } : {}),
          ...(g.kind === 'rotate'
            ? { rotationDeg: g.pendingRotation ?? g.before.rotationDeg ?? 0 }
            : {}),
        };
      } else {
        const rotDeg =
          g.kind === 'rotate' ? (g.pendingRotation ?? g.before.rotationDeg) : g.before.rotationDeg;
        const anchorRot =
          g.kind === 'rotate' ? centeredRotationAnchor(g.before, rotDeg) : null;
        gesturePreview = {
          kind: 'decal',
          itemId: g.itemId,
          w: g.pendingSize?.w ?? g.before.w,
          h: g.pendingSize?.h ?? g.before.h,
          u: anchorRot !== null ? anchorRot.u : (g.pendingSize?.u ?? g.before.u),
          v: anchorRot !== null ? anchorRot.v : (g.pendingSize?.v ?? g.before.v),
          rotationDeg: rotDeg,
        };
      }
    }
    const extras: RenderExtras = {
      pendingFaceId: store.pendingFaceId,
      pendingDenied: store.pendingDenied,
      // A：单选单件才出四角按钮（【2026-11-08 无框交互】）
      handleTargetId: target,
      gesturePreview,
    };
    // A：guides 直接取引擎 RenderPacket.guides（§4.4 两遍法第二遍产物透传），
    // 壳不再画"十字示意"——渲染器按 align/gap/static/grid 四式分画。
    // 【2026-11-09 滚轮缩放→触屏 P0】dpr 乘超采样档（物理缓冲 = CSS × dpr ×
    // ss，setTransform 同倍率）。dpr 用面积预算裁剪后的等效值 renderDpr（见
    // applyViewport / quantizeSupersample），保证与缓冲尺寸严格同倍率。
    drawFrame(ctx2d, store.lastRender, store.faces, store.scene, extras, view, renderDpr * supersample);
    // 【2026-11-09 滚轮缩放】四角按钮 DOM 层的视图映射每帧跟手（原只在 resize
    // 设一次——zoom/pan 后 view.offset/scale 已变，按钮会脱离物品）：摆位 =
    // 画布左上角在 #stage 内偏移 + 当前 view（rect 均为 resize 缓存，零布局读）。
    if (canvasRect !== null && stageRect !== null) {
      const oaView = {
        offX: canvasRect.left - stageRect.left + view.offsetX,
        offY: canvasRect.top - stageRect.top + view.offsetY,
        scale: view.scale,
      };
      overlayButtons.setView(oaView);
      overlayActions.setView(oaView); // 【2026-11-09 P1】浮动工具条同款视图映射（漏设会退回 1:1 设计域直映——摆位飞出物品）
    }
    // 【2026-11-08 无框交互 v3】四角按钮 DOM 层摆位（跟手：手势预览四角透传）；
    // 手势/拖拽期间整层 pointer-events 让路给画布（按钮不截流 move 流）。
    const obLayout = overlayLayoutOf(store.lastRender, store.scene, store.faces, extras);
    overlayButtons.update(obLayout);
    overlayButtons.setPassive(store.gesture !== null || store.state !== 'Idle');
    // 【2026-11-09 P1 浮动工具条】横排命令钮摆位（单选显示；pinch 会话隐藏；
    // 物品手势/拖拽中 setPassive 让路同四角钮）。锚点几何见 actionsAnchorOf
    // 调用处的 actionsAnchor——与四角钮同源（handleCornersOf 手势预览透传）。
    overlayActions.update(actionsAnchor(extras, obLayout));
    overlayActions.setPassive(store.gesture !== null || store.state !== 'Idle');
    updateStatusbar();
    notifyStickerCountChanged();
  }

  /* ---- 贴纸数变化推送（2026-11-06 导出坞常开配套）：
   * 【波次2】事件总线改直接调用（消除 window 全局副作用）：不再 dispatch
   * 'ls-sticker-count'，改 panelApi.updateCounts(counts)（货架角标）+
   * dockHandle.updateCounts(count)（导出坞主按钮禁用态）点对点直推。
   * 【2026-11-06 分件计数】面板物品库要给每张卡画"用量角标"，counts
   * （Record<assetId,count>，billboard+decal 全量给，非货架件也在内）。检测从
   * "billboard 总数"改为"分件签名"（排序后 assetId:count join）——签名变化才
   * 推送，decal 增删/撤销归位都自然覆盖。 */
  function notifyStickerCountChanged(): void {
    const counts: Record<string, number> = {};
    let billboardCount = 0;
    /* 【2026-11-13 预览自动刷新】签名从"分件计数"扩展为"逐件特征"（assetId/
     * wPx/翻转/旋转）——套图预览的排版与格位随尺寸/翻转/旋转变化，不只是数量；
     * 位置不入签名（素材包是切割总览排版，与画布摆位无关）。 */
    const traits: string[] = [];
    for (const it of store.scene.items) {
      if (it.renderMode === 'billboard') billboardCount += 1;
      counts[it.assetId] = (counts[it.assetId] ?? 0) + 1;
      const wpx = it.renderMode === 'billboard' ? it.wPx : Math.round(it.w * 1000); // decal 用 UV 宽（×1e3 取整入签名）
      traits.push(`${it.id}:${it.assetId}:${wpx}:${it.renderMode === 'billboard' && it.flipX === true ? 1 : 0}:${it.rotationDeg ?? 0}:${it.renderMode === 'billboard' ? (it.yawDeg ?? 0) : 0}`);
    }
    const sig = Object.keys(counts).sort().map((k) => `${k}:${String(counts[k]!)}`).join(',') + '|' + traits.sort().join(';');
    if (sig !== lastStickerSig) {
      lastStickerSig = sig;
      panel.updateCounts(counts);
      dockHandle?.updateCounts(billboardCount);
      dockHandle?.notifySceneChanged(); // 【2026-11-13】素材包预览自动刷新（坞内防抖 700ms）
    }
  }

  /**
   * 手柄目标（任务书 A）：恰好选中一件时出手柄。
   * 【精简 2026-11-05·刀3】组员不出手柄的守卫已随 Connector 组删除移除——
   * 单选即出手柄。
   */
  function handleTargetId(): string | null {
    if (store.selectedIds.size !== 1) return null;
    const id = [...store.selectedIds][0]!;
    const item = store.scene.items.find((it) => it.id === id);
    if (item === undefined) return null;
    if (store.gesture !== null && store.gesture.itemId === id) return id; // 手势中保持
    return id;
  }

  /**
   * 浮动工具条锚点（【2026-11-09 P1 三件套】，设计域）：目标物四角屏幕 AABB
   * 顶边中点（renderer.handleCornersOf 与四角钮同源几何——手势预览透传，
   * 缩放/旋转中跟手不跳变）。四角钮的 ↶↷ 旋钮行在物品上方时（c.y < AABB 顶），
   * 锚点再上让到旋钮行下缘（半径 18 = renderer OVERLAY_BTN_R 同值，未导出，
   * 注释对齐），横条与旋钮不叠；旋钮行被画布顶压到腿行下方时（c.y > minY）
   * 取 min 自然回落物品顶边。null=隐藏（无单选目标 / pinch 双指会话中——
   * 触屏 P0 铁律：会话期纯视图操作，任何 UI 不来分流量）。
   */
  function actionsAnchor(
    extras: RenderExtras,
    obLayout: ReturnType<typeof overlayLayoutOf>,
  ): { readonly anchor: Vec2 } | null {
    if (extras.handleTargetId === null || touch.isLatched()) return null;
    const corners = handleCornersOf(store.lastRender, store.scene, store.faces, extras);
    if (corners === null) return null;
    let minY = Infinity;
    for (const q of corners) {
      if (q.y < minY) minY = q.y;
    }
    let avoidTopY: number | null = null;
    if (obLayout !== null) {
      for (const b of obLayout.buttons) {
        if ((b.kind === 'rot-ccw' || b.kind === 'rot-cw') && b.c.y < minY) {
          const topEdge = b.c.y - 18;
          if (avoidTopY === null || topEdge < avoidTopY) avoidTopY = topEdge;
        }
      }
    }
    return { anchor: actionsAnchorOf(corners, avoidTopY) };
  }

  function updateStatusbar(): void {
    // 【2026-11-05 可爱风改版】撤销/重做计数显示元素已删（按钮化）
    // 【2026-11-06 用户裁决】物品计数 chip 已删——数量看左侧贴纸卡 ×N 角标，
    // 本函数只剩画布光标态（denied/grabbing）同步；值变化才写 DOM（拖拽灵敏度
    // 注释沿用：每帧无条件写 className 会反复标脏触发样式/布局）
    const cls = store.pendingDenied ? 'denied' : store.state === 'Idle' ? '' : 'grabbing';
    if (canvas.className !== cls) canvas.className = cls;
    // 【2026-11-09 P1 视图 pill】缩放 % 直刷（与 btn-undo 同款 React 渲染 +
    // main.ts 按 id 直刷/绑事件模式）。zoomK=1 且 pan 归零 = "已归位"弱化态
    // （.is-home 降透明度）。值/态变化才写 DOM（同上每帧标脏纪律）。
    const pill = viewPillEl;
    if (pill !== null) {
      const pct = `${Math.round(zoomK * 100)}%`;
      const home = zoomK === 1 && panX === 0 && panY === 0;
      if (pill.textContent !== pct) pill.textContent = pct;
      if (pillHome !== home) {
        pillHome = home;
        pill.classList.toggle('is-home', home);
        pill.title = home ? '视图已归位（滚轮缩放/拖拽平移后点此复位）' : '重置视图（缩放/平移回默认）';
      }
    }
  }

  /* ==================== 管线调用（每帧唯一写入通道） ==================== */

  /** 组装 ctx 跑一帧管线；计时写状态栏；渲染缓存更新后重绘 */
  function runFrame(drag: { itemId: string; frame: PointerFrame } | null): void {
    const ctx: PipelineContext = {
      scene: store.scene,
      faces: store.faces,
      drag,
      options: { snapEnabled },
    };
    const t0 = performance.now();
    let result: PipelineResult;
    try {
      result = runPipeline(ctx, store.lastValid);
    } catch (e) {
      // 引擎对脏几何抛 FaceGeometryError 等：壳保持上一合法帧并提示（不崩溃）
      console.error('runPipeline 异常', e);
      return;
    }
    store.frameMs = performance.now() - t0;
    store.scene = result.scene;
    store.lastValid = result.lastValid;
    store.lastRender = result.render;
    renderFrame();
  }

  /** 静止帧提交（非拖拽的 scene 替换统一走这里）：required 断言过才采用 */
  function commitStatic(sceneNew: Scene): boolean {
    const result = runPipeline(
      { scene: sceneNew, faces: store.faces, drag: null, options: { snapEnabled } },
      store.lastValid,
    );
    if (result.lastValid.scene !== sceneNew) return false; // required 拒绝：引擎已回滚渲染
    store.scene = result.scene;
    store.lastValid = result.lastValid;
    store.lastRender = result.render;
    renderFrame();
    return true;
  }

  /* ==================== 拖拽状态机（§5.7） ==================== */

  /** pointerdown：命中四角按钮 → 腿缩放手势 / ↶↷ 步进旋转；命中物品 → Dragging；
   *  Shift 按住走多选累积（§5.4）。四角按钮已是 DOM 层
   *  （【2026-11-08 无框交互 v3】）：按钮的 pointerdown 到不了 canvas
   *  （overlay 截流），本函数只见真正的画布点击。 */
  function onPointerDown(p: Vec2, m: Modifiers): void {
    store.modifiers = m;
    store.lastPointer = p;
    if (store.state !== 'Idle') return;

    const drawOrder = computeDrawOrder(store.scene, store.faces);
    const hitId = hitTestItemContentAware(p, store.scene, drawOrder, store.faces);
    if (hitId === null) {
      if (!m.shift) store.selectedIds = new Set<string>(); // 点空白清选（Shift 保选）
      renderFrame();
      return;
    }
    // Shift+点击：多选累积/再点移除（§5.4 多选；不进入拖拽——多选是选择语义）
    if (m.shift) {
      const next = new Set(store.selectedIds);
      if (next.has(hitId)) next.delete(hitId);
      else next.add(hitId);
      store.selectedIds = next;
      renderFrame();
      return;
    }
    const item = store.scene.items.find((it) => it.id === hitId)!;
    /* 【自由贴纸模式 2026-11-05】billboard 分支：抓取偏移 = 着地点(x,y) − 指针
     * （拖拽帧喂 p+offset 给引擎，引擎 target=pointer=着地点合成位——抓哪拖哪，
     * 着地点=松手位置）。无面概念：跳过 mountType 白名单与 UV 中心投影。 */
    if (item.renderMode === 'billboard') {
      store.selectedIds = new Set<string>([hitId]);
      store.drag = {
        itemId: item.id,
        before: item,
        anchorPx: { w: item.wPx, h: item.wPx }, // billboard 无面：rebindFace 不消费，占位
        grabOffsetPx: { x: item.x - p.x, y: item.y - p.y },
      };
      store.state = 'Dragging';
      store.pendingFaceId = null;
      store.pendingDenied = false;
      return;
    }
    const face = store.faces[item.faceId]!;
    // §5.1 阶段 1 白名单在引擎 dragFrame 内也有一票否决；壳侧提前跳过可少走一帧
    if (!isMountAllowed(item.mountType, face.kind)) {
      store.selectedIds = new Set<string>();
      renderFrame();
      return;
    }
    // 普通点击：单选（多选集折叠为该件——拖拽语义对单件生效）
    store.selectedIds = new Set<string>([hitId]);
    // 抓取偏移 = 物品中心屏幕坐标 − 指针（拖拽帧喂 p+offset 给引擎，抓哪拖哪）
    const c = applyH(face.h, item.u + item.w / 2, item.v + item.h / 2);
    store.drag = {
      itemId: item.id,
      before: item,
      anchorPx: anchorPxOf(item, face),
      grabOffsetPx: { x: c.x - p.x, y: c.y - p.y },
    };
    store.state = 'Dragging';
    store.pendingFaceId = null;
    store.pendingDenied = false;
    // 【2026-11-05 修复】pointerdown 不再立即跑帧——原实现在此处跑一帧拖拽
    // 管线（引擎语义"中心跟随指针"），纯点击也会把物品中心吸到点击点并作为
    // 一次合法拖拽提交（用户报告的"点击后物品自动变位置"）。现在零移动=
    // 零帧=零位移，dragChangedScene 返回 false，松手不入 undo 栈。
  }

  /** 点到线段最近点（屏幕域） */
  function closestOnSeg(p: Vec2, a: Vec2, b: Vec2): Vec2 {
    const abx = b.x - a.x, aby = b.y - a.y;
    const t = Math.max(0, Math.min(1, ((p.x - a.x) * abx + (p.y - a.y) * aby) / (abx * abx + aby * aby || 1)));
    return { x: a.x + t * abx, y: a.y + t * aby };
  }

  /** 点在凸四边形内（同侧法） */
  function pointInQuad(p: Vec2, quad: readonly Vec2[]): boolean {
    let sign = 0;
    for (let i = 0; i < 4; i++) {
      const a = quad[i]!, b = quad[(i + 1) % 4]!;
      const cross = (b.x - a.x) * (p.y - a.y) - (b.y - a.y) * (p.x - a.x);
      const sgn = Math.sign(cross);
      if (sgn === 0) continue;
      if (sign === 0) sign = sgn;
      else if (sgn !== sign) return false;
    }
    return true;
  }

  /** 喂点钳制【2026-11-05 地面前缘贴边修复】：把拖拽喂入点钳到当前面 quad 的
   *  最近边界点。根因：真单应对 v=0 前缘存在"折叠"——指针越界后反解 UV 折回
   *  面内（越推越缩），物品永远贴不到边；钳到边界后物品顺边滑动、可贴任意边。
   *  在面内原样返回（零影响）；跨面判定（hitTestFace/即时换面）仍用原始锚点。 */
  function clampFeedToQuad(p: Vec2, quad: readonly Vec2[]): Vec2 {
    if (pointInQuad(p, quad)) return p;
    let best: Vec2 = p;
    let bestD = Infinity;
    for (let i = 0; i < 4; i++) {
      const c = closestOnSeg(p, quad[i]!, quad[(i + 1) % 4]!);
      const d = Math.hypot(c.x - p.x, c.y - p.y);
      if (d < bestD) { bestD = d; best = c; }
    }
    return best;
  }

  /** 屏幕尺寸意图（§4.2：w·kU / h·kV，即物品中心处局部比例尺 × UV 尺寸）。
   *  decal 专用（billboard 自由贴纸无面，pointerdown 分支不调用本函数）。 */
  function anchorPxOf(item: DecalItem, face: Face): { w: number; h: number } {
    // 用引擎 applyH 投影四角取屏幕距离（与 perspectiveScale 语义一致；位姿仍在引擎）
    const u1 = item.u + item.w;
    const v1 = item.v + item.h;
    const p = (u: number, v: number): Vec2 => {
      const r = applyH(face.h, u, v);
      return { x: r.x, y: r.y };
    };
    const a = p(item.u, item.v);
    const b = p(u1, item.v);
    const c = p(u1, v1);
    return { w: Math.hypot(b.x - a.x, b.y - a.y), h: Math.hypot(c.x - b.x, c.y - b.y) };
  }

  /** pointermove：resize/rotate 手势更新；Dragging→组帧调管线；跨面检测（§5.2/§5.7） */
  function onPointerMove(p: Vec2, m: Modifiers): void {
    store.modifiers = m;
    store.lastPointer = p;
    // 手势帧（【2026-11-08 无框交互 v5】：腿拉伸缩放 + 拖拽旋转回归）：只更新
    // pending 预览值并重绘——不动 scene、不走管线（§5.6 拒绝式：落位才引擎裁决）。
    if (store.gesture !== null) {
      if (store.gesture.kind === 'resize') updateScaleGesture(store.gesture, p, m);
      else updateRotateGesture(store.gesture, p, m);
      renderFrame();
      return;
    }
    if (store.state === 'Idle' || store.drag === null) {
      // 【2026-11-06 拖拽灵敏度】空闲移动不再全量重绘（视图/状态变化都经
      // resize()/shell onload 触发 renderFrame，指针空闲移动本身零变化）
      return;
    }
    const item = store.scene.items.find((it) => it.id === store.drag!.itemId);
    if (item === undefined) {
      cancelDrag();
      return;
    }
    /* 【自由贴纸模式 2026-11-05】billboard 跳过跨面 hitTestFace/rebindFace 整段
     * （无面概念：无跨面检测、无 mountType 白名单、无 quad 喂点钳制、无重定标/
     * 收缩兜底）——直接 runFrame，引擎 billboard 分支处理 target=pointer 与画布
     * 域钳制（吸附 V1 无屏幕空间吸附，引擎内跳过并留痕）。 */
    if (item.renderMode === 'billboard') {
      const grabBb = store.drag.grabOffsetPx;
      runFrame({
        itemId: item.id,
        frame: makeFrame({ x: p.x + grabBb.x, y: p.y + grabBb.y }, m),
      });
      return;
    }
    // 跨面处理【2026-11-05 二次重写·用户裁决"去掉限制，只留吸附"】：拆掉整套
    // CrossFacePending 状态机（pending 高亮/松手才换面/回弹），改为**即时换面**——
    // 锚点（指针+抓取偏移，与位姿同源）进入哪个面就当场 rebind 到哪个面：
    // - 物品全程跟手，无"卡死在最后合法位"（旧：反解出 quad 被 w 守卫拒）；
    // - 墙地交线两侧自由穿梭（墙上拖下来→落地；地面拖上墙→贴墙）；
    // - 尺寸经 anchorPx 屏幕连续重定标（视觉不突跳）；放不下就等比收缩到最大可放；
    // - 吸附（网格/对齐）照常由引擎在每帧拖拽管线里生效。
    // 中途换面写中间态场景（不入 undo——undo 基准仍是拖前 session.before，松手一条命令）。
    const grab = store.drag.grabOffsetPx;
    const anchorP = { x: p.x + grab.x, y: p.y + grab.y };
    const hitFace = hitTestFace(anchorP, store.faces);
    let dragItemId = item.id;
    if (hitFace !== null && hitFace !== item.faceId
        && isMountAllowed(item.mountType, store.faces[hitFace]!.kind)) {
      // 【2026-11-05 用户裁决·修正】挂载白名单恢复执法：floor 家具拖向墙面**不再
      // 翻 'any' 误挂上墙**——留在地面贴边滑动（正是"贴墙根"效果）。花瓶置顶失效
      // 的根因即误挂墙层后 zBias 被层间隙压死；类别匹配才换面（挂画上墙/下墙照常）。
      const targetFace = store.faces[hitFace]!;
      const from = store.faces[item.faceId];
      const rebound = rebindFace(item, targetFace, anchorP, store.drag.anchorPx, from);
      // clamp 就近落位；放不下（重定标后超面）→ 等比收缩到最大可放再钳
      let landed: SceneItem | null = null;
      const clamped = clampToFace(rebound, targetFace);
      if (clamped !== null) {
        landed = { ...rebound, u: clamped.u, v: clamped.v };
      } else {
        const CAP = 1 - 1e-4;
        const scale = Math.min(CAP / rebound.w, CAP / rebound.h, 1);
        const shrunk: SceneItem = { ...rebound, w: rebound.w * scale, h: rebound.h * scale };
        const reclamped = clampToFace(shrunk, targetFace);
        if (reclamped !== null) landed = { ...shrunk, u: reclamped.u, v: reclamped.v };
      }
      if (landed !== null) {
        store.scene = {
          ...store.scene,
          items: store.scene.items.map((it) => (it.id === landed.id ? landed : it)),
        };
        dragItemId = landed.id;
        store.state = 'Dragging';
        store.pendingFaceId = null;
        store.pendingDenied = false;
        store.drag = { ...store.drag, before: store.drag.before }; // before 不变（undo 基准=拖前）
      }
      // landed===null（极端几何）：保持现面继续拖——引擎 clamp 兜底，不阻断手势
    }
    // Alt/Shift/Ctrl 透传：makeFrame 原样带 modifiers（【精简 2026-11-05·盛放拆除】
    // Alt 原"禁用盛放"语义已随盛放拆除消失——modifiers 仅 Ctrl（禁吸附）有引擎
    // 消费方，Alt/Shift 原样透传不分支）
    // 抓取偏移合成：引擎语义"中心跟随指针"不变，喂"指针+偏移"= 中心跟随
    // "指针+偏移"= 抓取时的物品中心随指针平移（跟手不跳）。
    // 注意：跨面检测/面命中用原始 p（上一段 hitTestFace），偏移只进位姿帧。
    // 喂点钳制：物品贴当前面边界滑动（修复前缘折叠——越推越缩贴不到边）
    const dragItem = store.scene.items.find((it) => it.id === dragItemId);
    const feedP = dragItem !== undefined && dragItem.renderMode !== 'billboard'
      ? clampFeedToQuad(anchorP, store.faces[dragItem.faceId]!.quad)
      : anchorP;
    runFrame({
      itemId: dragItemId,
      frame: makeFrame(feedP, m),
    });
  }

  /**
   * pointerup（§5.2/§5.5/OQ-5）：
   *  - resize/rotate 手势 → commitGesture（引擎拒绝式裁决，成功=一条命令入栈）；
   *  - 跨面 pending 合法 → rebindFace 换面落位；否决=回弹；
   *  - 面内拖拽松手=提交（引擎快照即真源），有位移才 pushHistory 一次。
   *  【精简 2026-11-05·盛放拆除】原"盛放绑定/解绑事务"段（bindToSlot/unbindFromSlot
   *  + Alt=禁盛放语义）已删——人工放置不需要盛放（用户裁决）：松手即提交快照，
   *  不再写任何物品间关系。 */
  function onPointerUp(p: Vec2, m: Modifiers): void {
    store.modifiers = m;
    // 手势松手（§5.6 拒绝式）：引擎校验 → 合法才 immutable 提交 + history 入栈；
    // null 回弹原位姿（不 push）。
    if (store.gesture !== null) {
      // 【2026-11-08 v5】松手帧补喂最终指针位：快速甩动时中间 move 可能被 rAF
      // 合帧丢弃（程序化输入整批同帧派发同理）——用 up 事件自带坐标补一帧，
      // 保证落位 = 松手处（旋转/缩放都受益，纯点击补帧是 no-op 不触发步进误判：
      // pendingRotation 仍 == start，click-step 分支照常接管）。
      if (store.gesture.kind === 'resize') updateScaleGesture(store.gesture, p, m);
      else updateRotateGesture(store.gesture, p, m);
      commitGesture(store.gesture);
      return;
    }
    if (store.state === 'Idle' || store.drag === null) {
      cancelDrag();
      return;
    }
    const session = store.drag;
    // 面内松手：管线每帧已维护 lastValid，快照即真源（§5.1"松手提交"）。
    // 有位移才入 undo 栈：位姿与拖前一致 → 视作点击，不 push。
    const landed = dragChangedScene(session);
    if (landed) {
      store.history = pushHistory(store.history, store.scene);
      void onCommittedForPersist(); // 【多文档库】提交点挂钩：草稿门建档/debounce 保活
    }
    finishDrag();
  }

  /** 拖拽是否实际变更了场景（OQ-5：无位移点击不产生命令）。
   *  【自由贴纸模式】双形态：billboard 比 x/y（画布域位姿），decal 比 faceId/u/v。 */
  function dragChangedScene(session: NonNullable<ShellStore['drag']>): boolean {
    const item = store.scene.items.find((it) => it.id === session.itemId);
    if (item === undefined) return true; // 被删（异常路径）：保守算一条
    const b = session.before;
    if (item.renderMode === 'billboard' || b.renderMode === 'billboard') {
      if (item.renderMode !== 'billboard' || b.renderMode !== 'billboard') return true; // 形态漂移（异常）：保守算一条
      return item.x !== b.x || item.y !== b.y;
    }
    return item.faceId !== b.faceId || item.u !== b.u || item.v !== b.v;
  }


  /** 跨面否决/换绑失败回弹：恢复拖前面 id+位姿（§5.2），经静止帧管线校验后生效 */
  function rollbackToBefore(session: NonNullable<ShellStore['drag']>): void {
    const sceneNew: Scene = {
      ...store.scene,
      items: store.scene.items.map((it) => (it.id === session.itemId ? session.before : it)),
    };
    const result = runPipeline(
      { scene: sceneNew, faces: store.faces, drag: null, options: { snapEnabled } },
      store.lastValid,
    );
    store.scene = result.scene;
    store.lastValid = result.lastValid;
    store.lastRender = result.render;
  }

  function finishDrag(): void {
    store.drag = null;
    store.state = 'Idle';
    store.pendingFaceId = null;
    store.pendingDenied = false;
    renderFrame();
  }

  function cancelDrag(): void {
    store.drag = null;
    store.state = 'Idle';
    store.pendingFaceId = null;
    store.pendingDenied = false;
    renderFrame();
  }

  /* ==================== 四角按钮交互（【2026-11-08 无框交互 v3：DOM 层】，§5.6 拒绝式变体） ====================
   * 按钮已搬进 DOM 覆盖层（overlay-buttons.ts）——命中由 DOM 天然完成
   * （canvas 的按钮命中半径判定整机删除），壳只剩"意图→手势"的接线：
   *  - 腿（scale-l/r）→ beginCenterScaleGesture（腿拉伸缩放手势）；
   *  - ↶↷（rot-ccw/cw）→ beginRotateDragGesture（按住拖动自由旋转
   *    【v5 用户裁决】；纯点击未拖 = ±15° 步进，见 commitGesture rotate 分支）。 */

  /** DOM 按钮 pointerdown 意图回调（overlay-buttons.ts onAction）： */
  function onOverlayAction(kind: OverlayButton['kind']): void {
    if (store.state !== 'Idle' || store.gesture !== null) return;
    // 【2026-11-09 触屏 P0】双指会话期（pinch latch）不新手势：会话吞掉一切
    // 触屏 move，按钮手势会冻在起始 pending 直到悬挂（铁律：会话=纯视图操作）。
    // touch 在工厂尾部才武装，但本回调只由按钮事件触发（createEditor 返回后），无 TDZ。
    if (touch.isLatched()) return;
    if (store.modifiers.shift) return; // Shift=多选累积语义，按钮不参与（§5.4）
    const id = handleTargetId();
    if (id === null) return;
    const item = store.scene.items.find((it) => it.id === id);
    if (item === undefined) return;
    if (kind === 'scale-l' || kind === 'scale-r') {
      beginCenterScaleGesture(item, kind);
    } else {
      beginRotateDragGesture(item, kind === 'rot-cw' ? 1 : -1);
    }
  }

  /** 目标物当前四角屏幕坐标（渲染几何直读）：billboard=旋转后显示矩形四角
   *  （billboardRotatedCorners 与渲染同源），decal=引擎投影 cornersScreen。 */
  function overlayCornersOf(item: SceneItem): readonly [Vec2, Vec2, Vec2, Vec2] {
    if (item.renderMode === 'billboard') return billboardRotatedCorners(item);
    return itemCornersScreen(item, store.faces[item.faceId]);
  }

  /**
   * 建立腿拉伸缩放手势：抓腿瞬间冻结映射常量（cx0=AABB 中心 x、d0=腿到中心的
   * 水平距离、side=腿的左右侧），后续指针只按 |p.x−cx0|·side/d0 换算等比系数 s
   * （与可玩小样同一手感）。**不写 scene**——pending 本地预览，松手 commitGesture
   * 才引擎裁决。billboard=着地点不动（脚底生根），decal=UV 视觉中心不动。
   */
  function beginCenterScaleGesture(item: SceneItem, kind: 'scale-l' | 'scale-r'): void {
    const layout = overlayButtonsOf(overlayCornersOf(item));
    const leg = layout.buttons.find((b) => b.kind === kind)!;
    const side: -1 | 1 = leg.c.x >= layout.bbCenterX ? 1 : -1;
    const d0 = Math.max(Math.abs(leg.c.x - layout.bbCenterX), 8); // 贴边 clamp 后的下限防抖
    if (item.renderMode === 'billboard') {
      store.gesture = {
        kind: 'resize',
        itemId: item.id,
        before: item,
        centerScale: {
          cx0: layout.bbCenterX,
          d0,
          side,
          startW: item.wPx,
          startH: item.wPx,
          startX: item.x,
          startY: item.y,
          rotDeg: item.rotationDeg ?? 0,
          centerUv: { x: 0, y: 0 }, // billboard 无 UV 域，不消费
        },
        pendingBB: { wPx: item.wPx, x: item.x, y: item.y },
      };
    } else {
      const rad = (item.rotationDeg * Math.PI) / 180;
      const c = Math.cos(rad);
      const s = Math.sin(rad);
      store.gesture = {
        kind: 'resize',
        itemId: item.id,
        before: item,
        centerScale: {
          cx0: layout.bbCenterX,
          d0,
          side,
          startW: item.w,
          startH: item.h,
          startX: 0, // decal 不消费着地点
          startY: 0,
          rotDeg: item.rotationDeg,
          // UV 视觉中心（center(θ0)=锚点+R(θ0)·(w/2,h/2)，与引擎 centeredRotationAnchor 同约定）
          centerUv: { x: item.u + item.w / 2 * c + item.h / 2 * s, y: item.v - item.w / 2 * s + item.h / 2 * c },
        },
        pendingSize: { w: item.w, h: item.h, u: item.u, v: item.v },
      };
    }
    store.selectedIds = new Set<string>([item.id]);
    renderFrame();
  }

  /**
   * 缩放手势帧更新（【2026-11-08 无框交互】腿拉伸）：s = |p.x−cx0|·side/d0
   * （只取水平分量——等比缩放仅 1 自由度，竖向不分支）。
   *  - billboard：wPx = startW·s（钳 [MIN,MAX]），着地点保持 (startX,startY)；
   *  - decal：等比 w/h = start·s（下限 MIN_SIZE_UV、上限单边 ≤1），锚点按
   *    "视觉中心 centerUv 不动"反解（R(θ)·(w/2,h/2) 的逆式）；
   *  - 结果只写 pending（本地预览），不碰 scene。
   */
  function updateScaleGesture(g: GestureSession, p: Vec2, m: Modifiers): void {
    void m; // 腿拉伸恒等比（比例由按钮形态承载，修饰键不再分支）
    const item = store.scene.items.find((it) => it.id === g.itemId);
    const cs = g.centerScale;
    if (item === undefined || cs === undefined) {
      store.gesture = null; // 物品被删等异常：终止手势
      return;
    }
    const raw = ((p.x - cs.cx0) * cs.side) / Math.max(cs.d0, 4);
    /* 【2026-11-13 手指下限】最小尺寸不是常量——按当前视图反解：屏幕 44px
     * 折算到设计域 = 44 / view.scale（页面放大则下限变小、缩小则变大），
     * 再由 touch-sizing 的绝对下限兜底。见 touch-sizing.ts 头注。 */
    const minDesignPx = minItemDesignPx(view.scale);
    if (item.renderMode === 'billboard') {
      const s = Math.min(maxWPx() / cs.startW, Math.max(minDesignPx / cs.startW, raw));
      g.pendingBB = { wPx: cs.startW * s, x: cs.startX, y: cs.startY };
      return;
    }
    // decal：手指下限折算到该面的 UV 域（面宽 = quad 上下边均值，设计 px）
    const face = store.faces[item.faceId];
    const faceW = face !== undefined ? faceDesignWidth(face.quad) : 0;
    const minUv = minDecalSizeUv(faceW, view.scale);
    const s = Math.min(
      1 / Math.max(cs.startW, cs.startH),
      Math.max(minUv / Math.min(cs.startW, cs.startH), raw),
    );
    const w = cs.startW * s;
    const h = cs.startH * s;
    const rad = (cs.rotDeg * Math.PI) / 180;
    const c = Math.cos(rad);
    const sn = Math.sin(rad);
    g.pendingSize = {
      w,
      h,
      u: cs.centerUv.x - (w / 2 * c + h / 2 * sn),
      v: cs.centerUv.y - (-w / 2 * sn + h / 2 * c),
    };
  }

  /* ---- ↶↷ 拖拽旋转（【2026-11-08 v5 用户裁决：改回"按住拖动自由旋转"】）----
   *  按下任一旋钮 = 建立旋转手势（billboard 绕着地点屏幕测角；decal 绕视觉中心
   *  secant 解算）——指针拖到哪转到哪，与旧旋转柄同语义；**纯点击未拖**（松手时
   *  pending == start）按按钮方向步进 ±15°（快捷微调回退，一条命令）。 */

  function beginRotateDragGesture(item: SceneItem, dir: -1 | 1): void {
    // 抓取点 = 被按旋钮的中心（设计域）——"抓哪转哪"与旧旋转柄一致
    const layout = overlayButtonsOf(overlayCornersOf(item));
    const rotBtn = layout.buttons.find((b) => b.kind === (dir === -1 ? 'rot-ccw' : 'rot-cw'))!;
    const p = rotBtn.c;
    if (item.renderMode === 'billboard') {
      const pivot = { x: item.x, y: item.y - (item.liftPx ?? 0) };
      store.gesture = {
        kind: 'rotate',
        itemId: item.id,
        before: item,
        anchorScreen: pivot,
        startPointerDeg: (Math.atan2(p.y - pivot.y, p.x - pivot.x) * 180) / Math.PI,
        startRotation: item.rotationDeg ?? 0,
        pendingRotation: item.rotationDeg ?? 0,
        rotDir: dir,
      };
    } else {
      const face = store.faces[item.faceId]!;
      const rad = (item.rotationDeg * Math.PI) / 180;
      const c = Math.cos(rad);
      const s = Math.sin(rad);
      const hw = item.w / 2;
      const hh = item.h / 2;
      const centerUv = { x: item.u + hw * c + hh * s, y: item.v - hw * s + hh * c };
      const cs = applyH(face.h, centerUv.x, centerUv.y);
      const uv = screenToUvGuarded(face, p) ?? centerUv;
      store.gesture = {
        kind: 'rotate',
        itemId: item.id,
        before: item,
        centerUv,
        grabOffsetUv: { x: uv.x - centerUv.x, y: uv.y - centerUv.y },
        centerScreen: { x: cs.x, y: cs.y },
        lastSolveRad: 0,
        startRotation: item.rotationDeg,
        pendingRotation: item.rotationDeg,
        rotDir: dir,
      };
    }
    store.selectedIds = new Set<string>([item.id]);
    renderFrame();
  }

  /**
   * rotate 手势帧更新（拖拽自由旋转）：billboard=当前指针绕枢轴角 − 起始角
   * （屏幕域纯旋转，枢轴测角即精确跟手）；decal=secant 解算 θ 使"抓取 UV 点的
   * 投影"落在指针方向上（透视菱形面/斜墙自动收敛，g(θ) 单调正向单应保定向，
   * 上一帧解为初值 4~5 步收敛）。只写 pendingRotation（本地预览）。
   */
  function updateRotateGesture(g: GestureSession, p: Vec2, m: Modifiers): void {
    void m;
    const item = store.scene.items.find((it) => it.id === g.itemId);
    if (item === undefined) {
      store.gesture = null;
      return;
    }
    let next: number;
    if (item.renderMode === 'billboard') {
      if (
        g.anchorScreen === undefined ||
        g.startPointerDeg === undefined ||
        g.startRotation === undefined
      ) {
        store.gesture = null;
        return;
      }
      const curDeg = (Math.atan2(p.y - g.anchorScreen.y, p.x - g.anchorScreen.x) * 180) / Math.PI;
      next = g.startRotation + (curDeg - g.startPointerDeg);
    } else {
      if (
        g.centerUv === undefined ||
        g.grabOffsetUv === undefined ||
        g.centerScreen === undefined ||
        g.lastSolveRad === undefined ||
        g.startRotation === undefined
      ) {
        store.gesture = null;
        return;
      }
      const face = store.faces[item.faceId]!;
      const c = g.centerScreen;
      if (Math.hypot(p.x - c.x, p.y - c.y) < 1) return; // 指针贴中心：方向角未定义，保持
      const target = Math.atan2(p.y - c.y, p.x - c.x);
      // P(θ)（度域入参）：抓取 UV 点在 θ 下的前向投影（跨消失线无需守卫，全屏可解）
      const projAt = (deg: number): Vec2 => {
        const rr = (deg * Math.PI) / 180;
        const cc = Math.cos(rr);
        const ss = Math.sin(rr);
        const d = g.grabOffsetUv!;
        const r = applyH(face.h, g.centerUv!.x + d.x * cc + d.y * ss, g.centerUv!.y - d.x * ss + d.y * cc);
        return { x: r.x, y: r.y };
      };
      const angAt = (deg: number): number => {
        const q = projAt(deg);
        return Math.atan2(q.y - c.y, q.x - c.x);
      };
      const wrap = (x: number): number => Math.atan2(Math.sin(x), Math.cos(x)); // (−π,π]
      let t0 = g.lastSolveRad;
      let f0 = wrap(angAt((t0 * 180) / Math.PI) - target);
      let t1 = t0 + 0.05;
      let f1 = wrap(angAt((t1 * 180) / Math.PI) - target);
      for (let i = 0; i < 5; i++) {
        if (Math.abs(f1 - f0) < 1e-12) break;
        const step = Math.max(-0.6, Math.min(0.6, -f1 * ((t1 - t0) / (f1 - f0)))); // 步长限幅防拐飞
        t0 = t1;
        f0 = f1;
        t1 = t1 + step;
        f1 = wrap(angAt((t1 * 180) / Math.PI) - target);
      }
      g.lastSolveRad = t1;
      next = g.startRotation + (t1 * 180) / Math.PI;
    }
    g.pendingRotation = next;
  }

  /**
   * 物品当前四角屏幕坐标（渲染几何直读）：优先 lastRender 里引擎投影的
   * cornersScreen（与引擎 buildRenderPacket 同约定，UV 角序 (0,0)(1,0)(1,1)(0,1)；
   * billboard 自由贴纸=显示矩形四角，resize 手柄直接落立图边角）；
   * 手势预览中的物品 quad 已是预览形状，不再二次取。渲染器 drawHandles 用同一
   * 数据，两端命中/绘制点位严格一致。
   * face 参数仅 decal 防御分支消费（billboard 画布域位姿无需面，传 undefined）。
   */
  function itemCornersScreen(item: SceneItem, face: Face | undefined): readonly [Vec2, Vec2, Vec2, Vec2] {
    const rp = store.lastRender.items.find((r) => r.itemId === item.id);
    if (rp !== undefined) return rp.cornersScreen;
    // 防御分支：packet 漂移时按引擎同式重算（仍属渲染几何）——billboard=显示
    // 矩形（着地点=(x, y−liftPx)、宽=wPx、高=宽/aspectPx，与 run.ts billboard
    // 分支/hitTestItem 同式）；decal=四角单应投影。
    if (item.renderMode === 'billboard') {
      const widthPx = item.wPx;
      const aspect = item.aspectPx ?? 1;
      const heightPx = widthPx / (aspect > 0 ? aspect : 1);
      const anx = Math.min(Math.max(item.anchorX ?? 0.5, 0), 1);
      const any = Math.min(Math.max(item.anchorY ?? 1, 0), 1);
      const axEff = item.flipX === true ? 1 - anx : anx; // 【K】翻转后着地像素语义（与引擎同式）
      const gy = item.y - (item.liftPx ?? 0);
      const tlx = item.x - axEff * widthPx;
      const tly = gy - any * heightPx;
      return [
        { x: tlx, y: tly },
        { x: tlx + widthPx, y: tly },
        { x: tlx + widthPx, y: tly + heightPx },
        { x: tlx, y: tly + heightPx },
      ];
    }
    if (face === undefined) {
      // 脏数据防御：decal 物品缺面（与 computeDrawOrder 剔除策略一致）
      const z: Vec2 = { x: 0, y: 0 };
      return [z, z, z, z];
    }
    const u1 = item.u + item.w;
    const v1 = item.v + item.h;
    const q = (u: number, v: number): Vec2 => {
      const r = applyH(face.h, u, v);
      return { x: r.x, y: r.y };
    };
    return [q(item.u, item.v), q(u1, item.v), q(u1, v1), q(item.u, v1)];
  }

  /**
   * 手势落位（§5.6 拒绝式："四角全部合法才接受，否则保持原值"）：
   *  1. billboard 腿拉伸：pendingBB（wPx+着地点）immutable 提交（无面概念，不走
   *     clampToFace——画布域合法性与引擎 drag 同一钳制域）；
   *  2. decal 腿拉伸：pendingSize 经引擎 applyResizeLimits（min/max 语义复核）→
   *     clampToFace(it, face, undefined, rotationDeg) 拒绝式校验（rotationDeg 用
   *     物品当前角度——E3 第 4 参契约：非 0 时钳制域取旋转 footprint AABB）；
   *  3. 合法 → immutable 更新 + 静止帧 runPipeline 断言提交 + history 入栈一条
   *     命令（铁律 3）；null/断言拒绝 → 回弹原位姿（不 push）。
   *  4. rotate（【2026-11-08 v5 拖拽旋转回归】）：billboard 纯视觉姿态恒合法
   *     直接 immutable 提交（归零剥键）；decal 走 commitRotation 拒绝式（绕
   *     视觉中心）。**纯点击未拖**（pendingRotation == startRotation）→ 按
   *     rotDir 步进 ±15° 提交（快捷微调回退）。
   */
  function commitGesture(g: GestureSession): void {
    store.gesture = null; // 先清会话（无论成败，松手即手势结束）
    const item = store.scene.items.find((it) => it.id === g.itemId);
    if (item === undefined) {
      renderFrame();
      return;
    }
    // rotate 分支（billboard/decal 共用入口；拖拽=自由角度，点击=步进 ±15°）
    if (g.kind === 'rotate') {
      const start = g.startRotation ?? 0;
      const dir = g.rotDir ?? 1;
      let deg = g.pendingRotation ?? start;
      // 点击判据用 1° 阈值而非严格相等：松手补帧后 pending 总带亚度级浮点尾差
      // （指针 up 与 down 差 1px ≈ 0.1°）——严格相等会把纯点击误判成"已拖动"。
      const normDelta = Math.abs(((deg - start + 180) % 360 + 360) % 360 - 180);
      if (normDelta < 1) {
        // 纯点击未拖：按按钮方向步进（归一 [0,360)：满圈回 0 自然剥键）
        deg = (((start + dir * ROTATE_STEP_DEG) % 360) + 360) % 360;
        if (deg === start) {
          renderFrame(); // 步进后仍同角（理论不可达）：不产生命令
          return;
        }
      }
      if (item.renderMode === 'billboard') {
        commitItemsUpdate(item.id, (it) => {
          if (it.renderMode !== 'billboard') return it; // 形态漂移防御（不可达）
          if (deg === 0) {
            const { rotationDeg: _omit, ...rest } = it;
            void _omit;
            return rest as BillboardItem;
          }
          return { ...it, rotationDeg: deg };
        });
        return;
      }
      commitRotation(item as DecalItem, deg, store.faces[item.faceId]!);
      return;
    }
    /* 【2026-11-08 无框交互】billboard 腿拉伸提交：wPx 缩放 + 着地点（x/y 保持
     * 不动=脚底生根；等比由 aspectPx 承载；无面概念 → 不走 clampToFace——
     * 画布域合法性与引擎 drag 同一钳制域）。 */
    if (g.kind === 'resize' && item.renderMode === 'billboard') {
      const bbNext = g.pendingBB;
      if (bbNext === undefined) {
        renderFrame(); // 无变化（点击腿未拖）：不产生命令
        return;
      }
      // 【2026-11-13 手指下限】提交层同钳（手势层已有，此为最终防线；两条路径
      // 用同一个 minItemDesignPx 保证不变形）
      const minW = minItemDesignPx(view.scale);
      const wPx = Math.min(maxWPx(), Math.max(minW, bbNext.wPx));
      if (wPx === item.wPx && bbNext.x === item.x && bbNext.y === item.y) {
        renderFrame(); // 无变化（点击腿未拖）：不产生命令
        return;
      }
      commitItemsUpdate(item.id, (it) => {
        if (it.renderMode !== 'billboard') return it; // 形态漂移防御（不可达）
        return { ...it, wPx, x: bbNext.x, y: bbNext.y };
      });
      return;
    }
    if (item.renderMode === 'billboard') {
      renderFrame(); // billboard 无面手势（resize 已在上方提交）——防御
      return;
    }
    const face = store.faces[item.faceId]!;

    // decal 腿拉伸提交：等比 w/h + 居中反解锚点 → 引擎拒绝式校验
    const pending = g.pendingSize ?? { w: item.w, h: item.h, u: item.u, v: item.v };
    if (pending.w === item.w && pending.h === item.h) {
      renderFrame(); // 无变化（点击腿未拖）：不产生命令
      return;
    }
    // 尺寸界限复核（引擎导出 applyResizeLimits：min/max/非法输入拒绝式）。
    // max 取 1（面域上限），真正"放不放得下"由 clampToFace 一票否决。
    // 【2026-11-13】min 随视图反解（手指下限，同 updateScaleGesture）——两层
    // 都钳是刻意的：手势层管实时预览手感，提交层是最终防线（防 pending 被
    // 其他路径写入、或窗口在拖拽中改尺寸）。
    const faceW = faceDesignWidth(face.quad);
    const minUv = minDecalSizeUv(faceW, view.scale);
    const limited = applyResizeLimits(pending.w, pending.h, {
      minW: minUv,
      maxW: 1,
      minH: minUv,
      maxH: 1,
    });
    if (limited === null) {
      renderFrame(); // 拒绝式：非法意图直接回弹预览
      return;
    }
    const clamped = clampToFace(
      { u: pending.u, v: pending.v, w: limited.w, h: limited.h },
      face,
      undefined,
      item.rotationDeg,
    );
    if (clamped === null) {
      renderFrame(); // §5.6：不合法则保持原值
      return;
    }
    commitItemsUpdate(
      item.id,
      (it) => ({
        ...it,
        w: limited.w,
        h: limited.h,
        u: clamped.u,
        v: clamped.v,
      }),
    );
  }

  /**
   * 旋转落位（【2026-11-05 旋转手感重做】：引擎 rotateItemAroundCenter 拒绝式，
   * null 回弹原角度+原锚点）。
   * 绕**视觉中心**旋转（手势建立/预览同语义）：引擎把锚点换算到"中心不动"的
   * 等价位姿后走与 rotateItem 相同的 clampToFace 零修正裁决——旋转约定（R(θ)、
   * 顺时针为正、UV 平面内）仍是引擎唯一权威，壳零自行旋转数学。
   */
  function commitRotation(item: DecalItem, deg: number, face: Face): void {
    const accepted = rotateItemAroundCenter(item, face, deg);
    if (accepted === null) {
      renderFrame(); // 回弹原角度（§5.6 保持原值）
      return;
    }
    commitItemsUpdate(item.id, () => accepted);
  }

  /**
   * 物品 immutable 更新（不 push history）：map 更新该物品 → 静止帧 runPipeline
   * 断言（required 一票否决则整体回弹并返回 false）。步进旋转（↶↷ 连转批处理）
   * 步进旋转（↶↷ 纯点击回退）同样消费本函数落位。
   */
  function applyItemsUpdate(id: string, update: (it: SceneItem) => SceneItem): boolean {
    const before = store.scene;
    const sceneNew: Scene = {
      ...before,
      items: before.items.map((it) => (it.id === id ? update(it) : it)),
    };
    if (!commitStatic(sceneNew)) {
      renderFrame(); // required 拒绝：commitStatic 已保持上一合法帧（回弹语义）
      return false;
    }
    return true;
  }

  /**
   * 手势/操作结果 immutable 提交：applyItemsUpdate + history 入栈一条命令
   * （铁律 3：松手成功=一条命令）。
   */
  function commitItemsUpdate(id: string, update: (it: SceneItem) => SceneItem): void {
    const before = store.scene;
    if (applyItemsUpdate(id, update)) {
      store.history = pushHistory(store.history, before);
      void onCommittedForPersist(); // 【多文档库】提交点挂钩（缩放/翻转/角度归零共用入口）
    }
  }

  /* ==================== 键盘（§5.6 修饰键总表） ==================== */

  window.addEventListener('keydown', (e) => {
    store.modifiers = readModifiers(e);
    // 【2026-11-09 滚轮缩放】输入框焦点时空格/0 归输入（编辑器页当前无文本
    // 输入，防御未来加表单时不被快捷键劫持）
    const t = e.target;
    if (t instanceof HTMLElement && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)) {
      return;
    }
    // 空格按住 = pan 修饰（+左键拖拽平移视图；按住期间光标 grab）
    if (e.key === ' ') {
      e.preventDefault(); // 防页面滚动
      if (!spaceDown) {
        spaceDown = true;
        if (panDrag === null) canvas.style.cursor = 'grab';
      }
      return;
    }
    // 0 / Ctrl+0：视口重置（zoom=1、pan 归零回 fit；Ctrl+0 拦截浏览器整页缩放）
    if (e.key === '0') {
      e.preventDefault();
      zoomK = 1;
      panX = 0;
      panY = 0;
      applyViewport();
      return;
    }
    // Ctrl+Z / Ctrl+Y：undo / redo（§5.6；Cmd 合并进 ctrl 语义，input.readModifiers）
    if (store.modifiers.ctrl && (e.key === 'z' || e.key === 'Z')) {
      e.preventDefault();
      onUndo();
      return;
    }
    if (store.modifiers.ctrl && (e.key === 'y' || e.key === 'Y')) {
      e.preventDefault();
      onRedo();
      return;
    }
    if (e.key === 'Delete' || e.key === 'Backspace') {
      e.preventDefault();
      onDelete();
    }
    // 层级快捷键（2026-11-05 用户易用性）：]=置顶 [=置底（单选生效）
    if (e.key === ']' && !store.modifiers.ctrl) {
      e.preventDefault();
      onSetZBias(false);
    }
    if (e.key === '[' && !store.modifiers.ctrl) {
      e.preventDefault();
      onSetZBias(true);
    }
    // F=翻转（【K 2026-11-05 镜像翻转】：单选 billboard flipX 取反，一条 undo 命令）
    if ((e.key === 'f' || e.key === 'F') && !store.modifiers.ctrl) {
      e.preventDefault();
      onFlip();
    }
    // Ctrl（拖拽中按住）= 临时禁吸附：PointerFrame.modifiers 内透传（引擎
    // solveSnap 消费，§5.6），拖拽中按住的下一帧自动生效，壳无需分支。
    // 【精简 2026-11-05·盛放拆除】Alt 原"禁用盛放"语义已随盛放拆除消失。
  });
  window.addEventListener('keyup', (e) => {
    store.modifiers = readModifiers(e);
    // 【2026-11-09 滚轮缩放】空格松开：pan 修饰解除（在途 pan 手势由 pointerup 收）
    if (e.key === ' ') {
      spaceDown = false;
      if (panDrag === null) canvas.style.cursor = '';
    }
  });
  // 失焦兜底：空格卡死（alt+tab 期间 keyup 丢失）会让左键一直变 pan——blur 强制解除
  window.addEventListener('blur', () => {
    spaceDown = false;
    if (panDrag === null) canvas.style.cursor = '';
  });

  /* ==================== undo / redo（§5.5 命令模式·宿主持栈） ==================== */

  /** 恢复历史快照：静止帧断言提交 */
  function restoreScene(scene: Scene): boolean {
    const keepSeq = store.lastValid;
    const result = runPipeline(
      { scene, faces: store.faces, drag: null, options: { snapEnabled } },
      { seq: keepSeq.seq, scene },
    );
    if (result.lastValid.scene !== scene) return false; // 快照被断言拒绝（理论不可达：入栈前均合法）
    store.scene = result.scene;
    store.lastValid = result.lastValid;
    store.lastRender = result.render;
    store.selectedIds = new Set<string>();
    store.drag = null;
    store.state = 'Idle';
    store.pendingFaceId = null;
    store.pendingDenied = false;
    /* 【P0 修复 2026-11-06 审计发现】原此处残留 btn-undo/btn-redo 监听注册——
     * 每次 undo/redo 恢复都会再追加一对监听（第 N 次恢复后一次点击触发 N+1 步
     * 撤销）。已移至「事件绑定」区一次性注册。 */
    renderFrame();
    return true;
  }

  function onUndo(): void {
    if (store.state !== 'Idle') return; // 拖拽中不撤销（会话未提交）
    if (!canUndo(store.history)) return;
    const r = undoHistory(store.history, store.scene);
    if (r === null) return;
    if (!restoreScene(r.restore)) return;
    store.history = r.history;
    // 【多文档库】撤销也改变了当前场景：同样标脏保活。不挂钩会出现"保存了 A
    // 又撤销、刷新还原回未撤销态"的错档（库里的永远是最后一次提交的快照）。
    markDirty();
  }

  function onRedo(): void {
    if (store.state !== 'Idle') return;
    if (!canRedo(store.history)) return;
    const r = redoHistory(store.history, store.scene);
    if (r === null) return;
    if (!restoreScene(r.restore)) return;
    store.history = r.history;
    markDirty(); // 【多文档库】同 undo：恢复出来的场景也要保活
  }

  /* ==================== 删除 / 双击（§5.5） ==================== */

  /* ==================== 层级一键置顶/置底（2026-11-05 用户易用性） ==================== */

  /** 单选物品 zBias 一键置顶(+64)/置底(-64)：面内 1 档压制全部自动深度，
   *  拖拽位置（v 深浅）不再影响它与同面它物的先后。一条 undo 命令。 */
  function onSetZBias(back: boolean): void {
    if (store.selectedIds.size !== 1) {
      panel.notify('Select an item first (click it) to bring to front / send to back');
      return;
    }
    const id = [...store.selectedIds][0]!;
    const item = store.scene.items.find((it) => it.id === id);
    if (item === undefined) return;
    const before = store.scene;
    const sceneNew: Scene = {
      ...before,
      items: before.items.map((it) => (it.id === id ? { ...it, zBias: back ? -64 : 64 } : it)),
    };
    if (!commitStatic(sceneNew)) {
      panel.notify('Layer change was rejected by validation');
      return;
    }
    store.history = pushHistory(store.history, before);
    void onCommittedForPersist(); // 【多文档库】提交点挂钩
    panel.notify(back ? 'Sent to back' : 'Brought to front');
  }

  /** 「⇋ 翻转」（【K 2026-11-05 镜像翻转】：单选 billboard flipX 取反，一条 undo
   *  命令经 commitItemsUpdate；取消翻转时剥键回归缺省形态。decal 无 flipX 域
   *  （铁律 2 零改动）——非 billboard/多选时提示不生效。快捷键 F 同入口。 */
  function onFlip(): void {
    if (store.selectedIds.size !== 1) {
      panel.notify('Select an item first (click it) to flip');
      return;
    }
    const id = [...store.selectedIds][0]!;
    const item = store.scene.items.find((it) => it.id === id);
    if (item === undefined) return;
    if (item.renderMode !== 'billboard') {
      panel.notify('Flip is only available for free stickers (not face-mounted items)');
      return;
    }
    const flippingTo = item.flipX !== true; // false/缺省 → true；true → false（剥键）
    commitItemsUpdate(item.id, (it) => {
      if (it.renderMode !== 'billboard') return it; // 形态漂移防御（不可达）
      if (!flippingTo) {
        const { flipX: _omit, ...rest } = it;
        void _omit;
        return rest as BillboardItem;
      }
      return { ...it, flipX: true };
    });
    panel.notify(flippingTo ? 'Flipped horizontally' : 'Flip canceled');
  }

  /** ⧉ 复制选中物品（2026-11-13 用户裁决：工具条磁铁开关换复制钮）：
   *  **同尺寸**克隆原件（wPx/aspectPx/rotation/flip/anchor 全保——用户点名
   *  "复制相同大小的物品"），落点错开一截可分辨；新件接管选中——连按即连续
   *  阶梯铺开（每份相对上一份再错位）。billboard：设计域 (+28,+28) 钳画布内；
   *  decal：UV 域错位经 clampToFace（放不进=拒绝式回弹）。与 addItemAt 同款
   *  提交模式：先选后提交 → pushHistory 一条命令（Ctrl+Z 可撤）→ 保活钩子。 */
  function duplicateSelected(): void {
    const id = handleTargetId();
    if (id === null) return; // 工具条只在单选浮现；防御（无目标即无操作）
    const item = store.scene.items.find((it) => it.id === id);
    if (item === undefined) return;
    const before = store.scene;
    const tag = catalog.get(item.assetId)?.tag ?? 'dup';
    let next: SceneItem;
    if (item.renderMode === 'billboard') {
      const cv = designCanvas();
      const OFF = 28; // 设计域错位（≈手机一指宽，视觉可分辨）
      next = {
        ...item,
        id: `it_${tag}_${nextIdSeq()}`,
        x: Math.min(cv.width - 1, Math.max(0, item.x + OFF)),
        y: Math.min(cv.height - 1, Math.max(0, item.y + OFF)),
      };
    } else {
      const face = store.faces[item.faceId];
      if (face === undefined) return; // 面缺失（防御）：拒绝式无操作
      const clamped = clampToFace(
        { u: item.u + item.w * 0.3, v: item.v + item.h * 0.15, w: item.w, h: item.h },
        face,
        undefined,
        item.rotationDeg,
      );
      if (clamped === null) {
        renderFrame(); // 面上放不下（极小面/边缘）：拒绝式回弹
        return;
      }
      next = { ...item, id: `it_${tag}_${nextIdSeq()}`, u: clamped.u, v: clamped.v };
    }
    const sceneNew: Scene = { ...before, items: [...before.items, next] };
    store.selectedIds = new Set<string>([next.id]); // 先选后提交（首帧四角钮就位）
    if (!commitStatic(sceneNew)) {
      store.selectedIds = new Set<string>();
      return;
    }
    store.history = pushHistory(store.history, before); // 提交型操作（一条 undo 命令）
    void onCommittedForPersist(); // 【多文档库】提交点挂钩
  }

  /* ◧◨ yaw 微调常量（【2026-11-12 伪 3D 视角】）：步进 5°（轻调——4 次到顶）
   * 与上限 ±15°（等距素材第四面无像素的物理边界，yaw.ts YAW_LIMIT_DEG 同值
   * ——渲染侧另有钳制，此处钳制是为了"到顶再点不产生 undo 命令"） */
  const YAW_STEP_DEG = 5;
  const YAW_MAX_DEG = 20;

  /** ◧◨ yaw 微调（浮动工具条 yaw-l/r 钮）：billboard 单选物品步进 ±5° 钳
   *  ±15°。纯视觉姿态恒合法 → commitItemsUpdate 直接提交（与旋转步进同模式，
   *  一点一条 undo 命令）；归 0 剥键（序列化精简）；到顶/非 billboard/decal
   *  无操作（decal 无 yaw 语义——面内贴图由面单应管辖）。全贴纸开放（用户
   *  裁决"行不行自己选"）：检出 plan 走面分解重投影，其余走全局渐变退化
   *  变形（renderer/yaw.ts fallbackStrips）。 */
  function nudgeSelectedYaw(dir: 1 | -1): void {
    const id = handleTargetId();
    if (id === null) return;
    const item = store.scene.items.find((it) => it.id === id);
    if (item === undefined || item.renderMode !== 'billboard') return;
    const cur = item.yawDeg ?? 0;
    const next = Math.max(-YAW_MAX_DEG, Math.min(YAW_MAX_DEG, cur + dir * YAW_STEP_DEG));
    if (next === cur) return; // 到顶再点：同值不产生命令（rotationDeg 同惯例）
    commitItemsUpdate(item.id, (it) => {
      if (it.renderMode !== 'billboard') return it;
      if (next === 0) {
        const { yawDeg: _y, ...rest } = it;
        void _y;
        return rest as BillboardItem;
      }
      return { ...it, yawDeg: next };
    });
  }

  /** Delete / 🗑 删除钮：删除多选集每件（removeSubtree 子树原子移除+入回收站，
   *  §5.5。【2026-11-06】回收站 UI 已移除，数据域保留——撤销 Ctrl+Z 兜底恢复） */
  function onDelete(): void {
    if (store.selectedIds.size === 0) return;
    const before = store.scene;
    let scene = before;
    const removedAll: SceneItem[] = [];
    // 【精简 2026-11-05·盛放拆除】删除=单件删除（removeSubtree 无盛放后代闭包、
    // 无槽连带清理）；原 H3 removedSlots 槽快照随条目入回收站的逻辑一并退役。
    for (const id of store.selectedIds) {
      if (!scene.items.some((it) => it.id === id)) continue; // 已被删除（防御）
      const { scene: next, removed } = removeSubtree(scene, id);
      scene = next;
      removedAll.push(...removed);
    }
    const entries: RecycleBinEntry[] = removedAll.map((item) => ({
      itemId: item.id,
      reason: 'user-delete' as const,
      item,
      deletedAtSeq: ++store.binSeq,
    }));
    const withBin: Scene = { ...scene, recycleBin: { entries: [...scene.recycleBin.entries, ...entries] } };
    if (!commitStatic(withBin)) {
      panel.notify('Delete was rejected by validation');
      return;
    }
    store.history = pushHistory(store.history, before); // 提交型操作（成功后入栈）
    void onCommittedForPersist(); // 【多文档库】提交点挂钩
    store.selectedIds = new Set<string>();
  }

  /** 双击空白：指针处新增随机物品（仅桌面——触屏随机加件 2026-11-11 同禁，
   *  用户裁决"只保留拖一个放一个"）；双击物品：角度归零（拒绝式，任务书 A）。 */
  function onDoubleClick(p: Vec2, fromTouch = false): void {
    const drawOrder = computeDrawOrder(store.scene, store.faces);
    const hitId = hitTestItemContentAware(p, store.scene, drawOrder, store.faces);
    if (hitId !== null) {
      // 双击物品（§5.6 拒绝式）：0° 归零也要过引擎裁决——旋转 0° 后 footprint
      // 需能放进面（通常恒成立，但超大物品旋转域外接矩形可能越界）；null 保持原角度。
      // 【K 2026-11-05 billboard 旋转解禁】双击归零对 billboard 恢复意义：角度归零
      // +取消翻转（纯视觉恒合法，一条 undo 命令）；decal 路径原样（铁律 2）。
      // 【精简 2026-11-05·刀3】组员跳过守卫已随 Connector 组删除移除。
      const item = store.scene.items.find((it) => it.id === hitId)!;
      if (item.renderMode === 'billboard') {
        // 【2026-11-12 yaw】归零一并剥 yawDeg（纯视觉姿态整组复位，一条命令）
        if ((item.rotationDeg ?? 0) !== 0 || item.flipX === true || (item.yawDeg ?? 0) !== 0) {
          commitItemsUpdate(item.id, (it) => {
            if (it.renderMode !== 'billboard') return it;
            const { rotationDeg: _r, flipX: _f, yawDeg: _y, ...rest } = it;
            void _r;
            void _f;
            void _y;
            return rest as BillboardItem;
          });
        }
        return;
      }
      if (item.rotationDeg !== 0) {
        commitRotation(item, 0, store.faces[item.faceId]!);
      }
      return;
    }
    // 空白：桌面 dblclick 保留随机加件（能力入口）；触屏双 tap 无操作——
    // 触屏加件唯一通道是卡片垂直拖放（audit §四裁决 + v2 方向仲裁）
    if (!fromTouch) addRandomItemAt(p);
  }

  /* ==================== 物品库新增 ==================== */

  /** 面板物品库点击：在最近指针位置（或面中心）新增该类物品 */
  function addAssetFromLibrary(assetId: string): void {
    addItemAt(assetId, store.lastPointer);
  }

  /** 双击空白：随机类型新增（【波次2】从当前项目货架 catalog 取——写死
   *  ASSET_LIBRARY 已删；空货架（旧 shells/*.json）无可 spawn 件，静默返回） */
  function addRandomItemAt(p: Vec2): void {
    const entries = [...catalog.values()];
    if (entries.length === 0) return;
    const preset = entries[Math.floor(Math.random() * entries.length)]!;
    addItemAt(preset.assetId, p);
  }

  /** 新增物品（自由贴纸模式 2026-11-05 双形态）：
   *  billboard：x/y = 指针 design 坐标（clamp 画布内）、wPx = preset.defaultWPx；
   *  decal：hitTestFace 定面→白名单不符换 C 面→中心跟随落点→clamp 落位→静止帧提交 */
  function addItemAt(assetId: string, p: Vec2): void {
    const preset = catalog.get(assetId); // 【波次2】目录来自项目文档（assetOf 写死查库已删）
    if (preset === undefined) return;
    /* 【2026-11-11 按需加载】新落件立即拉取本张 sprite：未 ensure 过的 id
     * （如双击空白随机加件——货架卡可能从未进过视口）首次上画布会一直停在
     * 色块。已 ensure 过则去重空转（textures.ensureSprite 契约）。落定后的
     * aspectPx 实测校正由 correctAspectsFromMeasured 兜（addItemAt 当时
     * getSpriteAspect 可能未就绪，先用手填值占位）。 */
    void ensureSprite(assetId).then(correctAspectsFromMeasured);
    const before = store.scene;
    let next: SceneItem;
    if (preset.renderMode === 'billboard') {
      // 自由贴纸：着地点=指针（画布内钳制；无面概念），显示宽取库条目默认值。
      // aspectPx 优先取 sprite 裁边实测值（getSpriteAspect）【2026-11-06 比例修复】：
      // preset 手填值可能含图片隐形边——启动期校正只覆盖当时已在场景的物品，
      // 之后新落件的物品若仍用手填值会以"全图比例"拉伸"裁边位图"→ 变形。
      const measured = getSpriteAspect(assetId);
      const aspectPx = measured ?? preset.aspectPx;
      next = {
        id: `it_${preset.tag}_${nextIdSeq()}`,
        assetId: preset.assetId,
        renderMode: 'billboard',
        x: Math.min(designCanvas().width, Math.max(0, p.x)),
        y: Math.min(designCanvas().height, Math.max(0, p.y)),
        wPx: preset.defaultWPx ?? 100,
        ...(aspectPx !== undefined ? { aspectPx } : {}),
        ...(preset.anchorX !== undefined ? { anchorX: preset.anchorX } : {}),
        ...(preset.anchorY !== undefined ? { anchorY: preset.anchorY } : {}),
      };
    } else {
      if (preset.mountType === undefined || preset.w === undefined || preset.h === undefined) return; // 库条目缺 decal 域字段（配置错误）
      let faceId = hitTestFace(p, store.faces);
      if (faceId === null) faceId = 'C';
      if (!isMountAllowed(preset.mountType, store.faces[faceId]!.kind)) faceId = 'C'; // 库类落不进当前面→地面
      const face = store.faces[faceId]!;
      // 中心跟随落点（与拖拽同一锚定语义）：u = uv.x − w/2。
      // 反解用引擎 screenToUvGuarded（含消失线 w 守卫）；指针在面外/跨消失线时回退面中心。
      const resolved2 = screenToUvGuarded(face, p);
      const uv = resolved2 ?? { x: 0.5, y: 0.5 };
      const raw: SceneItem = {
        id: `it_${preset.tag}_${nextIdSeq()}`,
        assetId: preset.assetId,
        mountType: preset.mountType,
        faceId,
        u: uv.x - preset.w / 2,
        v: uv.y - preset.h / 2,
        w: preset.w,
        h: preset.h,
        rotationDeg: 0,
        // decal 资产 renderMode 缺省 undefined=现有行为，不写保持序列化精简
        ...(preset.mountType === 'wall' ? { tags: ['wall-mount-layer'] as const } : {}),
      };
      const clamped = clampToFace(raw, face);
      if (clamped === null) {
        console.warn('新增物品放不进目标面');
        return;
      }
      next = { ...raw, u: clamped.u, v: clamped.v };
    }
    // 【精简 2026-11-05·盛放拆除】原 slotsTemplate 槽生成段已删——物品库条目
    // 不再携带槽模板，Scene.slots 契约退役。
    const sceneNew: Scene = { ...before, items: [...before.items, next] };
    // 【2026-11-08 无框交互 v3】先选后提交：commitStatic 内的 renderFrame 首帧
    // 就按"已选中"出四角按钮（原顺序选中设在提交后，首帧按钮层拿不到目标）。
    // 提交被拒时选中指向不存在物品——handleTargetId 查无此件自然回 null，安全。
    store.selectedIds = new Set<string>([next.id]);
    if (!commitStatic(sceneNew)) {
      console.warn('新增物品被 required 断言拒绝');
      store.selectedIds = new Set<string>();
      return;
    }
    store.history = pushHistory(store.history, before); // 提交型操作（成功后入栈）
    void onCommittedForPersist(); // 【多文档库】提交点挂钩
  }

  function nextIdSeq(): number {
    return ++idSeq;
  }

  /* ==================== 序列化 ==================== */


  /* ==================== 项目应用（启动与热切换共用，计划 08 §3 步骤 5） ====================
   * 即原 loadShellParam 主体（?shell= 加载链）的泛化：项目文档替代壳包，
   * 正式载入链之外再刷货架目录/卡片/贴图批。启动（createEditor 尾部）与运行时
   * 热切换（EditorApi.applyProject）共用——贴图常换 = 再次 applyProject 即换。 */

  /** 【裁边校正】对场景中 billboard 物品做一次 aspectPx 校正（手填值→sprite
   *  裁边实测值）+ 重渲一帧。幂等（差值 <1e-3 跳过）：applyProject 的场景子集
   *  落定批与 addItemAt 的单张 ensure 落定后都可安全重跑。仅校正内存态场景
   *  （不写 undo 栈：视觉校正不是用户命令）。 */
  function correctAspectsFromMeasured(): void {
    let patched = 0;
    store.scene = {
      ...store.scene,
      items: store.scene.items.map((it) => {
        if (it.renderMode !== 'billboard') return it;
        const measured = getSpriteAspect(it.assetId);
        if (measured === null || Math.abs((it.aspectPx ?? 0) - measured) < 1e-3) return it;
        patched++;
        return { ...it, aspectPx: measured };
      }),
    };
    if (patched > 0) {
      // 静止帧断言通过才替换（校正后位姿不变，只改显示比例字段，required 无感）
      const r = runPipeline(
        {
          scene: store.scene, faces: store.faces, drag: null,
          options: { snapEnabled },
        },
        store.lastValid,
      );
      store.scene = r.scene;
      store.lastValid = r.lastValid;
    }
    renderFrame();
  }

  /**
   * 把一份规范化项目文档落到编辑器：场景走正式载入链（loadScene 形状校验+迁移
   * → deriveFaces 构造性校验 → validateRequired 必选断言 → runPipeline 取首帧
   * 渲染包），随后整体换背景壳 / 货架目录 / 货架卡片 / 贴图批（initSprites 可
   * 重入，热切换重载新清单）。
   * session（2026-11-08 多文档库）提供时同步文档归属态：docState 整体替换 +
   * 抽屉标题 + lastDocId——抽屉 openDoc 经此换档；不传 = 归属不变（启动首调）。
   *
   * 失败路径：校验任一步抛错时 store 仍持旧场景（校验全过才开始改壳状态），
   * notify 提示后原样上抛——boot 启动期接住显示错误页；热切换调用方可感知失败。
   */
  function applyProject(next: ResolvedProject, session?: EditorSessionPatch): void {
    try {
      // 【2026-11-10 每文档画布】先注入画布再 loadScene：sanitize 值域/深度归一/
      // 拖拽钳制全部按本文档画布校验（normalizeProject 已注入过，此处幂等兜底——
      // 手工构造 ResolvedProject 的旧调用方/测试不经过 normalizeProject 也成立）。
      if (next.canvas !== undefined) setDesignCanvas(next.canvas.x, next.canvas.y);
      // 场景侧全走正式载入链：loadScene 形状校验+迁移 → 构造性校验 → required 断言
      const scene = loadScene(next.scene);
      const faces = deriveFaces(scene.geometry, scene.projectionMode);
      const violations = validateRequired(scene, faces);
      if (violations.length > 0) {
        throw new Error(`required 违例 ${violations.length} 条（首条：${violations[0]!.message}）`);
      }
      const result = runPipeline(
        { scene, faces, drag: null, options: { snapEnabled } },
        { seq: 0, scene },
      );
      /* —— 校验全过，从此处开始改壳状态（"抛错前保持旧场景可用"的保证）—— */
      projectBackground = next.background;
      setRoomShell(next.background); // 背景壳换图重载（applyProject 必在首帧前调用）
      store.scene = result.scene;
      store.lastValid = result.lastValid;
      store.faces = faces;
      store.lastRender = result.render;
      store.drag = null;
      store.gesture = null; // 场景整体替换：进行中的手势会话必然失效（防御性清空）
      // 【2026-11-11 空白手势】项目切换同理：在途背景拖拽/空白仲裁随旧背景作废
      cancelBlankTouch();
      cancelBgDrag();
      // 【多文档库】项目切换 = 新撤销时间线：无条件清空 undo/redo 栈。栈里的
      // 快照属于上一个项目（faceId/资产引用都可能已失效，跨项目恢复无意义）；
      // 启动首调时本就为空，无害。
      // pushHistory 属于旧项目，这里一并作废。
      store.history = emptyHistory();
      // 【多文档库】脏标记随文档归属作废：归属不变（无 session）时旧文档的在
      // 途改动也不该拿"新场景"当快照写回（换场景=快照基底已换）；归属要换
      // （session）时旧改动应由 openDoc 的 flushNow 先行落库。不清则会把新
      // 场景污染进旧记录。
      cancelPendingFlush();
      docDirty = false;
      store.state = 'Idle';
      store.pendingFaceId = null;
      store.pendingDenied = false;
      store.selectedIds = new Set<string>();
      lastStickerSig = null; // 强制下一渲染帧重推计数（货架随项目整体替换）
      // 货架目录整体重建（renderer/export 的查找经 catalogLookup 闭包自动跟手）
      catalog = new Map(next.assets.map((a) => [a.assetId, a] as const));
      appliedProject = next; // 快照投影兜底的基底跟随"当前生效的项目"
      /* 【多文档库】session 提供时同步文档归属态（校验全过之后——失败路径不碰
       * docState，"打开失败保留当前场景"才成立）：
       *  - docState 整体替换：此后快照/保活写的是新档（rawDoc=库内原始 JSON，
       *    保活直通展开，scene 每次现拍）；
       *  - 抽屉标题：已入库（docId 非空）显标题；草稿归属显占位（与初始接线
       *    的 `docState.id ? title : null` 语义一致）；
       *  - lastDocId：打开即"最近"（docId 为 null 的草稿归属不写——没有 id
       *    可指，也不该清掉用户上一次的有效指针）。 */
      if (session !== undefined) {
        docState.id = session.docId;
        docState.rawDoc = session.rawDoc;
        docState.origin = session.origin;
        docState.title = session.title ?? docState.title;
        docState.createdAt = session.createdAt ?? null;
        docState.thumb = session.thumb; // 缩略图随归属走：旧档的 thumb 不能串到新档
        drawerHandle.setDocTitle(session.docId !== null ? docState.title : null);
        if (session.docId !== null) void dbSetMetaSafe(META_LAST_DOC_ID, session.docId);
      }
      /* A2 真实 sprite 渐进接入（原启动逻辑原样内移，随项目文档参数化；
       * 【2026-11-11 按需加载】initSprites 只注册清单不再整批拉取——真正的
       * 拉取分两路：① 下方对**场景实际引用的 assetId 集合**批量 ensureSprite
       * （画布上已有的贴纸立即加载，不能等用户滚货架）；② 货架卡片进近视口
       * 懒 ensure（panel.ts 的 IntersectionObserver）。渐进策略不变：不阻塞
       * 首帧——首帧立即渲染（真实 sprite 未就绪时 renderer.drawItem 自动回落
       * preset 色块，画面已完整可用），ensure 落定后重渲一帧自然替换；失败时
       * 无需任何额外回滚逻辑。initSprites 可重入（textures.ts 契约）：热切换
       * 重调即清旧重登记。
       * 【顺序约束】initSprites 必须先于 ensureSprite/panel.setAssets——注册
       * 表是拉取的前提；货架卡的缩略图链是 ensureSprite(id).then(getThumbUrl)，
       * 先注册再重建卡片，卡片链才能挂上新批、烘好即换白边缩略图。 */
      (window as any).__texturesCall = Date.now();
      void initSprites(next.assets.map((a) => ({ id: a.assetId, src: a.src })));
      // 场景实际引用的 assetId 集合：画布上的贴纸立即加载（不等用户滚货架）
      const sceneSpriteIds = [...new Set(store.scene.items.map((it) => it.assetId))];
      for (const id of sceneSpriteIds) void ensureSprite(id);
      // 货架卡片热切换重建（panel.ts 契约：setAssets 全量替换卡组，与启动
      // opts.assets 同一条卡片生成路径；缩略图烘焙链挂上上方 initSprites 新批）
      panel.setAssets(toPanelAssets(next.assets));
      /* 【裁边校正】textures.ts 加载期已把每张 sprite 裁到内容 bbox（用户反馈
       * "图片边太大"），裁后实测宽高比存 getSpriteAspect——落定后对场景中
       * billboard 物品做一次 aspectPx 校正（手填值→实测值），保证"内容不变形"。
       * 【2026-11-11 收窄】等待对象从"全清单落定"（texturesReady 全批语义）
       * 收窄为"场景引用子集落定"（awaitSprites，audit §2.4 P1）——未引用
       * sprite 的加载/超时不再拖住校正帧。仅校正内存态场景（不写 undo 栈：
       * 视觉校正不是用户命令）；用户此后拖拽出的新物品在 addItemAt 处同样
       * 以实测值覆盖。 */
      void awaitSprites(sceneSpriteIds).then(correctAspectsFromMeasured);
      renderFrame();
    } catch (e) {
      panel.notify(`Failed to load project (kept the current scene): ${(e as Error).message}`);
      throw e;
    }
  }

  /* ==================== 事件绑定 ==================== */

  /* 【2026-11-06 拖拽灵敏度】坐标换算用缓存 rect（resize()/启动期刷新）；
   * pointermove 经 rAF 合帧（见 schedulePointerMove 头注），down/up/dblclick
   * 保持同步处理（时序：同步 down 先于挂起 move 应用）。 */

  /** 设计坐标换算（rect 缓存；cache 未就绪时兜底直读一次布局） */
  function toDesign(e: MouseEvent): Vec2 {
    return eventToDesign(e, canvasRect ?? canvas.getBoundingClientRect(), view);
  }

  /* ==================== 触屏手势接线（【2026-11-09 触屏 P0】，纯逻辑 touch-gestures.ts） ====================
   * 状态/数学全在 touch-gestures.ts（单测覆盖），这里只做 DOM 接线：
   *  - 双指追踪器：canvas 的 touch 指针 down/move/up 先经其仲裁；
   *  - pinch 视口 rAF 合帧（schedulePointerMove 同模式：事件只存末值——数学
   *    无状态逐帧从会话基线直算，末值即终值）；
   *  - 双 tap 自实现：pointerup 判定后调 onDoubleClick 同一入口。 */

  /** 双指会话的待应用视口（rAF 合帧存末值；会话结束即作废） */
  let pendingPinch: { zoom: number; panX: number; panY: number } | null = null;
  let pinchRafPending = false;
  /** 双 tap 判定的上次 up（client 域；null=无候选——消费后清空防三连击串味） */
  let lastTap: { t: number; x: number; y: number } | null = null;
  /** 自实现双 tap 触发后的合成 dblclick 短路窗（performance.now() 时戳）：
   *  Chromium 对触屏双 tap 仍会补发 dblclick——不短路会双触发 onDoubleClick */
  let suppressDblclickUntil = 0;

  /** 双指进场时收尾在途单指会话（审计定稿语义，onSessionStart 钩子）：
   *  - 物品拖拽：有位移=就地提交（onPointerUp 内 dragChangedScene 裁决，正常
   *    up 语义；无位移=纯点击不入 undo 栈）；
   *  - 四角手势：提交 pending（pointerleave"等同松手"既有语义类推）；
   *  - panDrag / 空白手势（blankTouch/bgDrag）：清。收尾幂等（会话重开时通常无事可做）。 */
  function finalizeSingleTouchSession(): void {
    pendingMove = null; // 丢弃挂起的单指 move（会话已被双指取代）
    if (store.gesture !== null || store.state !== 'Idle') {
      onPointerUp(store.lastPointer, store.modifiers);
    }
    if (panDrag !== null) {
      panDrag = null;
      canvas.style.cursor = spaceDown ? 'grab' : '';
    }
    cancelBlankTouch();
    cancelBgDrag(); // pinch 抢占：背景拖拽不提交（回弹到原位）
  }

  /* ==================== 触屏空白手势（2026-11-11 audit §五 → v2 真机反馈） ====================
   * 重标定后背景矩形 = 画布矩形（bg {0,0,960,H}），hitTest 未命中物品即"按住
   * 背景/空白"。仲裁按**视图状态**分派（v2：用户真机反馈——pinch 放大后按住
   * 拖动，期望的是平移视口看放大的其他区域，却被 400ms 长按拐进"移动背景"
   * 模式、且 ±25% 钳制感觉"被固定成一个大小范围"）：
   *  - **zoomK > 1（放大态）：按住拖动一律 = pan 视口**（clampViewPan 允许在
   *    放大内容范围内自由平移，能看到全部被裁部分）——长按不武装移背景；
   *  - zoomK = 1（100% 视图）：短拖（>8px）= pan；长按 ≥400ms 且未动 =
   *    进入背景拖拽（bgDrag）——此时视口=整个画布，pan 无意义，用户意图才
   *    是调整背景构图。实时偏移经 renderer.setShellDragOffset（blit 增量
   *    平移，不重烘缓存），松手落定 setRoomShell 换 cfg + 落库；**独立单级
   *    undo**（用户裁决：不进主撤销栈——History 快照只存 Scene），toast
   *    「撤销」只记上一次位置；
   *  - 移背景偏移钳制 ±25% 画布（bg 矩形=画布，任何移动都露底——限幅控损）；
   *  - pinch 抢占 / pointercancel → 双双取消（bgDrag 回弹不提交）。 */
  const BLANK_PAN_DIST_PX = 8;
  const BG_LONG_PRESS_MS = 400;
  const BG_DRAG_MAX_RATIO = 0.25;
  /** 空白触点会话（非 null = 空白单指在册，等待长按/短拖仲裁） */
  let blankTouch: { id: number; x: number; y: number } | null = null;
  let blankLiftTimer = 0;
  /** 背景拖拽在途（长按触发）：startX/Y=触点起点（client），origX/Y=按下时背景矩形 */
  let bgDrag: { pointerId: number; startX: number; startY: number; origX: number; origY: number } | null = null;

  function cancelBlankTouch(): void {
    blankTouch = null;
    if (blankLiftTimer !== 0) {
      window.clearTimeout(blankLiftTimer);
      blankLiftTimer = 0;
    }
  }

  /** 取消在途背景拖拽：不提交、偏移归零回弹（pinch 抢占 / pointercancel / leave） */
  function cancelBgDrag(): void {
    if (bgDrag === null) return;
    bgDrag = null;
    setShellDragOffset(0, 0);
    canvas.style.cursor = spaceDown ? 'grab' : '';
    renderFrame();
  }

  /** 空白 down 的手势域武装：长按计时器（先于它的 >8px 位移=pan，在 move 分支）。
   *  放大态（zoomK > 1）不武装——长按也归 pan（用户放大后要的是浏览视口，
   *  不是移背景；见上方 v2 注释）。 */
  function armBlankTouch(e: PointerEvent): void {
    cancelBlankTouch();
    blankTouch = { id: e.pointerId, x: e.clientX, y: e.clientY };
    if (zoomK > 1.001) return; // 放大态：纯 pan 会话，无移背景分支
    blankLiftTimer = window.setTimeout(() => {
      blankLiftTimer = 0;
      if (blankTouch === null || bgDrag !== null) return;
      const bg = projectBackground;
      if (bg === null) return; // 无背景项目（透明底）无物可移
      bgDrag = {
        pointerId: blankTouch.id,
        startX: blankTouch.x,
        startY: blankTouch.y,
        origX: bg.x,
        origY: bg.y,
      };
      blankTouch = null;
      lastTap = null; // 长按波次不参与双 tap 判定
      try {
        navigator.vibrate?.(10); // 触觉确认（best-effort）
      } catch { /* vibrate 支持差异不致命 */ }
      canvas.style.cursor = 'grabbing';
    }, BG_LONG_PRESS_MS);
  }

  /** 背景拖拽偏移计算与实时预览（含 ±25% 画布钳制） */
  function bgDragOffsetOf(cx: number, cy: number): { dx: number; dy: number } {
    if (bgDrag === null) return { dx: 0, dy: 0 };
    const cv = designCanvas();
    const mx = cv.width * BG_DRAG_MAX_RATIO;
    const my = cv.height * BG_DRAG_MAX_RATIO;
    const dx = Math.min(mx, Math.max(-mx, (cx - bgDrag.startX) / view.scale));
    const dy = Math.min(my, Math.max(-my, (cy - bgDrag.startY) / view.scale));
    return { dx, dy };
  }

  /** 背景矩形落定提交：三处真源同批换新（运行时/投影基底/rawDoc 快照基底），
   *  同 src 的 setRoomShell 不重载位图；persist 走提交钩子（500ms debounce）。 */
  function commitBackgroundRect(x: number, y: number): void {
    if (projectBackground === null) return;
    const next = { ...projectBackground, x, y };
    projectBackground = next;
    appliedProject = { ...appliedProject, background: next };
    const raw = docState.rawDoc;
    if (raw !== null && typeof raw === 'object' && !Array.isArray(raw)) {
      docState.rawDoc = { ...(raw as Record<string, unknown>), background: next };
    }
    setRoomShell(next);
    renderFrame();
    void onCommittedForPersist();
  }

  /** 松手落定：偏移转 cfg + 单级 undo toast（bgLastRect 只记上一次位置） */
  function commitBgDrag(cx: number, cy: number): void {
    const d = bgDrag;
    bgDrag = null;
    setShellDragOffset(0, 0);
    canvas.style.cursor = spaceDown ? 'grab' : '';
    if (d === null) return;
    const { dx, dy } = bgDragOffsetOf(cx, cy);
    if (projectBackground === null) {
      renderFrame();
      return;
    }
    bgLastRect = { x: d.origX, y: d.origY }; // 单级 undo：覆盖式只留上一位置
    commitBackgroundRect(d.origX + dx, d.origY + dy);
    showBgUndoToast();
  }

  /** 背景移动的单级撤销 toast（撤销钮回滚到 bgLastRect；5s 自隐） */
  let bgToastEl: HTMLDivElement | null = null;
  let bgToastTimer = 0;
  let bgLastRect: { x: number; y: number } | null = null;
  function showBgUndoToast(): void {
    if (bgToastEl === null) {
      bgToastEl = document.createElement('div');
      bgToastEl.className = 'bg-undo-toast';
      const span = document.createElement('span');
      span.textContent = '背景已移动';
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.textContent = '撤销';
      btn.addEventListener('click', () => {
        if (bgLastRect !== null) {
          commitBackgroundRect(bgLastRect.x, bgLastRect.y);
          bgLastRect = null; // 单级：撤销一次后无再撤销
        }
        bgToastEl?.classList.remove('on');
      });
      bgToastEl.append(span, btn);
      stage.appendChild(bgToastEl);
    }
    bgToastEl.classList.add('on');
    window.clearTimeout(bgToastTimer);
    bgToastTimer = window.setTimeout(() => bgToastEl?.classList.remove('on'), 5000);
  }

  /** pinch 视口 rAF 合帧应用（每帧至多一次 applyViewport；双指期间零引擎管线） */
  function schedulePinchApply(): void {
    if (pinchRafPending) return;
    pinchRafPending = true;
    requestAnimationFrame(() => {
      pinchRafPending = false;
      const v = pendingPinch;
      pendingPinch = null;
      if (v === null) return; // 会话已清（onSessionEnd 丢弃）
      zoomK = v.zoom;
      panX = v.panX;
      panY = v.panY;
      applyViewport(); // 视图合成开销极小，同步直渲（不入引擎 rAF 管线）
    });
  }

  /** 事件坐标 → 画布 CSS 域（pinch 锚定数学的坐标域，同 wheel/zoomAnchorPan；
   *  rect 缓存同 toDesign） */
  function toCanvasCss(e: MouseEvent): { x: number; y: number } {
    const rect = canvasRect ?? canvas.getBoundingClientRect();
    return { x: e.clientX - rect.left, y: e.clientY - rect.top };
  }

  /** 触屏双 tap：与上次 up 间隔 ≤300ms 且位移 ≤40px → onDoubleClick 同一入口
   *  （桌面鼠标仍走原生 dblclick，两路互斥：本函数只在 touch pointerup 调用）。
   *  fromTouch=true：onDoubleClick 空白分支的随机加件在触屏已禁（2026-11-11
   *  裁决——触屏加件唯一通道是长按卡片拖放），物品角度归零保留。 */
  function maybeDoubleTap(e: PointerEvent): void {
    const now = performance.now();
    if (lastTap !== null && isDoubleTap(lastTap, now, e.clientX, e.clientY)) {
      lastTap = null; // 消费掉：防第三击与第二次 up 再凑一对
      suppressDblclickUntil = now + 500; // 短路紧随其后的合成 dblclick（防重）
      onDoubleClick(toDesign(e), true);
    } else {
      lastTap = { t: now, x: e.clientX, y: e.clientY };
    }
  }

  /** 双指追踪器（只认 touch 指针；鼠标路径零感知） */
  const touch = createTouchTracker({
    onSessionStart: () => {
      finalizeSingleTouchSession();
      // 【2026-11-09 P1 浮动工具条】pinch 会话即隐（不等下一渲染帧——双指
      // 起手立刻让位；会话期 actionsAnchor 的 isLatched 守卫兜住后续帧）
      overlayActions.update(null);
    },
    onSessionEnd: () => {
      pendingPinch = null; // 会话已终：丢弃未应用视口（视图停在最后一帧）
      lastTap = null; // pinch 波次不参与双 tap 判定
    },
    onViewport: (v) => {
      pendingPinch = v;
      schedulePinchApply();
    },
  }, () => ({ fit: fitBase(), view, zoom: zoomK }));

  canvas.addEventListener('pointerdown', (e) => {
    // 【2026-11-09 触屏 P0】触屏指针先进双指追踪器仲裁（鼠标零变化）：
    //  - 凑满两指（pinch-start）：onSessionStart 已同步收尾在途单指会话，本
    //    down 不进单指管线（第二指落在物品上也不抢拖拽）；
    //  - 会话期多余指（ignored）：同样吞掉。
    if (e.pointerType === 'touch') {
      const r = touch.down(e.pointerId, toCanvasCss(e));
      if (r !== 'single') return;
      // 四角钮手势在途（他指在钮上起手）：不抢管线（桌面单指针不可达此分支）
      if (store.gesture !== null) return;
    }
    // 【2026-11-09 滚轮缩放】pan 手势优先拦截（中键 / 空格+左键）：setPointerCapture
    // 保证拖出画布仍连续收 move/up；pan 期间不进引擎管线（拖的是视图不是物品）。
    if (e.button === 1 || (spaceDown && e.button === 0)) {
      e.preventDefault();
      panDrag = { lastX: e.clientX, lastY: e.clientY };
      try {
        canvas.setPointerCapture(e.pointerId);
      } catch {
        /* 旧浏览器无 capture：拖出画布即停（pointerup 兜底清态） */
      }
      canvas.style.cursor = 'grabbing';
      return;
    }
    /* 【2026-11-13 用户反馈：左键拖背景图应能平移】鼠标左键按在**空白/背景**
     * （hit-test 未命中物品）上拖动 = pan 视口——与触屏空白拖同语义，也与
     * 中键/空格+左键的既有 pan 一致（那些路径保留）。
     * 只在命中空白时接管，点中物品仍是选中/拖物品（hit-test 先行分流）；
     * 阈值化为"按下即 pan"而非"移动超阈值才 pan"：鼠标没有滚动歧义（货架
     * 不在此 canvas 上），按下即 grab 光标、移动即平移最直观。
     * 触屏不走这里（走 armBlankTouch 的三态仲裁：短拖 pan / 长按移背景）。 */
    if (e.pointerType === 'mouse' && e.button === 0 && !spaceDown) {
      const p = toDesign(e);
      const hitId = hitTestItemContentAware(p, store.scene, computeDrawOrder(store.scene, store.faces), store.faces);
      if (hitId === null) {
        e.preventDefault();
        // 空白点击的既有语义（清选）必须保留：先走一次 onPointerDown（内部
        // 未命中即清选并 return），再进 pan 会话。
        onPointerDown(p, readModifiers(e));
        panDrag = { lastX: e.clientX, lastY: e.clientY };
        try {
          canvas.setPointerCapture(e.pointerId);
        } catch { /* 旧浏览器：拖出画布即停 */ }
        canvas.style.cursor = 'grabbing';
        return;
      }
    }
    /* 【2026-11-11 触屏空白手势域】空白（=背景——重标定后 bg 矩形=画布）单指
     * down：先照常进单指管线（清选，state 保持 Idle），随后武装手势仲裁
     * （armBlankTouch：短拖→pan、长按→移动背景）；后续 move 在下方空白分支
     * 截流，不喂引擎管线（Idle 本也 no-op，但避免污染 pendingMove）。 */
    if (e.pointerType === 'touch' && e.button === 0) {
      const p = toDesign(e);
      const hitId = hitTestItemContentAware(p, store.scene, computeDrawOrder(store.scene, store.faces), store.faces);
      if (hitId === null) {
        onPointerDown(p, readModifiers(e));
        armBlankTouch(e);
        try {
          canvas.setPointerCapture(e.pointerId);
        } catch { /* 旧浏览器：触屏隐式捕获兜底 */ }
        return;
      }
    }
    pendingMove = null; // 丢弃挂起旧 move（位置≈down 点，先 down 后处理避免回退）
    onPointerDown(toDesign(e), readModifiers(e));
    /* 【2026-11-09 触屏 P0】进入物品拖拽/选中路径（state=Dragging）时显式
     * capture：拖出画布 move/up 不断流（触屏本有隐式捕获，显式补一道防边
     * 缘）；pointerleave 的"提交"语义在触屏由 capture+pointerup 取代——capture
     * 期间 leave 不派发，up 必达 canvas。空白点击（未入拖拽）不捕获，行为如旧。 */
    if (e.pointerType === 'touch' && store.state === 'Dragging') {
      try {
        canvas.setPointerCapture(e.pointerId);
      } catch {
        /* 旧浏览器兜底：隐式捕获仍在，up 亦可达 */
      }
    }
  });
  canvas.addEventListener('pointermove', (e) => {
    if (e.pointerType === 'touch') {
      touch.move(e.pointerId, toCanvasCss(e)); // 双指齐活时经 onViewport 发视口
      if (touch.isLatched()) return; // 会话期（含余指游走）：吞掉，不进单指管线
    }
    // 【2026-11-11 空白手势】背景拖拽在途：实时偏移预览（不进引擎管线；
    // 非本会话指针（他指）忽略）
    if (bgDrag !== null) {
      if (e.pointerId === bgDrag.pointerId) {
        const { dx, dy } = bgDragOffsetOf(e.clientX, e.clientY);
        setShellDragOffset(dx, dy);
        renderFrame();
      }
      return;
    }
    // 空白按住等待仲裁：位移超阈值 → 转 pan 会话（panDrag 槽，后续 move 走
    // 既有 pan 分支）；未超（含 8px 内微动）不喂引擎——长按窗口保得住
    if (blankTouch !== null && e.pointerId === blankTouch.id) {
      if (Math.hypot(e.clientX - blankTouch.x, e.clientY - blankTouch.y) > BLANK_PAN_DIST_PX) {
        cancelBlankTouch();
        panDrag = { lastX: e.clientX, lastY: e.clientY };
        canvas.style.cursor = 'grabbing';
      }
      return;
    }
    if (panDrag !== null) {
      panX += e.clientX - panDrag.lastX;
      panY += e.clientY - panDrag.lastY;
      panDrag.lastX = e.clientX;
      panDrag.lastY = e.clientY;
      applyViewport(); // 视图合成开销极小，同步直渲（不入引擎 rAF 管线）
      return;
    }
    pendingMove = { p: toDesign(e), m: readModifiers(e) };
    schedulePointerMove();
  });
  canvas.addEventListener('pointerup', (e) => {
    if (e.pointerType === 'touch') {
      const r = touch.up(e.pointerId);
      // 【2026-11-11 空白手势收尾】背景拖拽落定（先于 panDrag——两会话互斥）；
      // 空白 tap（未满长按窗即抬手）解除武装，随后的双 tap 判定照常
      if (bgDrag !== null) {
        if (e.pointerId === bgDrag.pointerId) commitBgDrag(e.clientX, e.clientY);
        else cancelBgDrag();
        return;
      }
      if (blankTouch !== null && e.pointerId === blankTouch.id) cancelBlankTouch();
      if (panDrag !== null) {
        // 空格+触屏 pan 的收尾（与鼠标同款；pan 非 tap，不做双 tap 判定）
        panDrag = null;
        canvas.style.cursor = spaceDown ? 'grab' : '';
        return;
      }
      if (r !== 'single-end') return; // 双指会话在途/收尾：不进单指管线
      pendingMove = null; // 松手即终态：挂起 move 作废
      onPointerUp(toDesign(e), readModifiers(e));
      // 双 tap 判定在正常 up 之后（同桌面"两次完整点击+dblclick"时序）
      maybeDoubleTap(e);
      return;
    }
    if (panDrag !== null) {
      panDrag = null;
      canvas.style.cursor = spaceDown ? 'grab' : '';
      return;
    }
    pendingMove = null; // 松手即终态：挂起 move 作废
    onPointerUp(toDesign(e), readModifiers(e));
  });
  /* 【2026-11-09 滚轮缩放】滚轮 = zoom-to-cursor（画布无滚动语义可冲突）；
   * deltaMode 归一（行模式 ×33px 等价），指数步进（每格 ≈×1.16，触控板平滑）；
   * 触控板捏合（浏览器合成 ctrl+wheel）走同一路径。 */
  canvas.addEventListener(
    'wheel',
    (e) => {
      e.preventDefault();
      const rect = canvasRect ?? canvas.getBoundingClientRect();
      const norm = e.deltaMode === 1 ? e.deltaY * 33 : e.deltaY;
      const next = clampZoom(zoomK * Math.exp(-norm * 0.0015));
      const anchor = zoomAnchorPan(
        fitBase(),
        view,
        { x: e.clientX - rect.left, y: e.clientY - rect.top },
        next,
      );
      zoomK = next;
      panX = anchor.panX;
      panY = anchor.panY;
      applyViewport();
    },
    { passive: false },
  );
  /* 【2026-11-09 触屏 P0】中断松手语义：系统接管手势（缺 touch-action 拦截、
   * 来电/通知插入、 palm 误触等）时 up/leave 不再来，指针流就此掐断（实测：
   * 单指拖物品 2 个 move 后 pointercancel）——不收尾会悬挂会话毒化后续点击。
   * 语义=pointerleave 同款"等同松手"：拖拽有位移就地提交（onPointerUp 内
   * dragChangedScene 裁决）；四角手势提交 pending；panDrag/pinch 全清。 */
  canvas.addEventListener('pointercancel', (e) => {
    if (e.pointerType === 'touch') {
      touch.cancelAll(); // 双指会话全会话清（曾开会话则发 onSessionEnd）
      lastTap = null;
      cancelBlankTouch();
      cancelBgDrag(); // 系统打断：背景拖拽回弹不提交
    }
    pendingMove = null;
    if (panDrag !== null) {
      panDrag = null;
      canvas.style.cursor = spaceDown ? 'grab' : '';
    }
    if (store.state !== 'Idle' || store.gesture !== null) {
      // 手势也在途一并收口（pointerleave 旧实现对 store.gesture 有同款悬挂
      // 缺口——中断松手这里直接堵死，防悬挂手势毒化后续点击）
      onPointerUp(store.lastPointer, store.modifiers);
    }
  });
  canvas.addEventListener('pointerleave', (e) => {
    // 指针离开画布：等同松手（避免悬挂拖拽/↶↷ 连转会话）
    pendingMove = null;
    // 触屏兜底：全会话清（capture 下触屏 leave 鲜达，多在 up 后补发——
    // 彼时会话已清，此处 no-op；无 capture 的触屏路径由此兜住）
    if (e.pointerType === 'touch') {
      touch.cancelAll();
      cancelBlankTouch();
      cancelBgDrag();
    }
    if (store.state !== 'Idle') onPointerUp(store.lastPointer, store.modifiers);
  });
  /* Android 长按画布会派发原生 contextmenu（iOS 由 CSS -webkit-touch-callout
   * 兜底）——长按已是"移动背景/提起贴纸"的应用手势，浏览器菜单必须拦掉；
   * 画布右键本无任何语义，桌面一并无感。 */
  canvas.addEventListener('contextmenu', (e) => e.preventDefault());
  canvas.addEventListener('dblclick', (e) => {
    // 【2026-11-09 触屏 P0】触屏双 tap 走自实现（maybeDoubleTap，pointerup 上
    // 判定）；Chromium 对双 tap 仍合成 dblclick——自实现触发后的短窗内短路，
    // 防 onDoubleClick 双触发。桌面鼠标不经过此窗（零回归）。
    if (performance.now() < suppressDblclickUntil) return;
    onDoubleClick(toDesign(e), false);
  });
  // ↩/↪ 立体圆钮（【P0 修复 2026-11-06 审计发现】原误挂在 restoreScene 内——
  // 每次撤销/重做追加一对监听、一次点击触发 N+1 步；现一次性注册）
  document.getElementById('btn-undo')?.addEventListener('click', () => onUndo());
  document.getElementById('btn-redo')?.addEventListener('click', () => onRedo());
  // 【2026-11-09 P1 视图 pill】重置视口（缩放/平移回 fit 默认）：键盘 0 同入口
  // （keydown '0' 分支），applyViewport 内同步 renderFrame → pill 立即回 100%
  viewPillEl?.addEventListener('click', () => {
    zoomK = 1;
    panX = 0;
    panY = 0;
    applyViewport();
  });
  /* 【2026-11-11 缩放 ± 钮】view-pill 右侧 −/+（React 骨架 EditorPage 渲染、
   * 本壳绑事件——view-pill 同模式）。与滚轮完全同参：一步长 = 一格滚轮
   * （wheel: exp(-100·0.0015)=exp(-0.15)，此处 ±0.15 同值），锚点=视口中心
   * （按钮无光标位置，中心是最自然锚；坐标域=画布 CSS 域，同 wheel 事件路径）。
   * null 防御：旧宿主/测试壳无此钮时零影响。 */
  const zoomStepByButton = (dir: 1 | -1): void => {
    const rect = canvasRect ?? canvas.getBoundingClientRect();
    const next = clampZoom(zoomK * Math.exp(dir * 0.15));
    const anchor = zoomAnchorPan(
      fitBase(),
      view,
      { x: rect.width / 2, y: rect.height / 2 },
      next,
    );
    zoomK = next;
    panX = anchor.panX;
    panY = anchor.panY;
    applyViewport();
  };
  document.getElementById('view-zoom-out')?.addEventListener('click', () => zoomStepByButton(-1));
  document.getElementById('view-zoom-in')?.addEventListener('click', () => zoomStepByButton(1));
  /* 【2026-11-06 画布变形修复】画布几何持续跟踪：#stage 尺寸变化（导出坞开合
   * 让位、窗口缩放、面板布局调整）→ ResizeObserver 回调（浏览器每帧合并、
   * 布局后派发）→ rAF 去重后跑 resize() 重算位图+视图。旧法只靠导出坞展开时
   * 一次性 window resize 广播，广播后布局再变（CSS 过渡/异步布局）就读到过期
   * clientWidth，位图被拉伸变形；持续跟踪顺带覆盖跨屏拖动的 dpr 变化等场景。 */
  let resizePending = false;
  function queueResize(): void {
    if (resizePending) return;
    resizePending = true;
    requestAnimationFrame(() => {
      resizePending = false;
      resize();
    });
  }
  const stageResizeObserver = new ResizeObserver(queueResize);
  stageResizeObserver.observe(stage);
  window.addEventListener('resize', queueResize);

  /* ==================== 启动（createEditor 尾部） ====================
   * 正式载入项目（含背景壳/货架/贴图批），再跑首帧 resize——applyProject 必在
   * 首帧前 setRoomShell（renderer 背景缺省 null，无写死回落）。原 ensureRoomShell
   * 独立调用已并入 setRoomShell 内部（壳图加载不依赖 sprite 批的修复语义保留）。 */
  applyProject(resolved);
  resize();

  /* 调试口（2026-11-05）：__lsDebug() 读壳状态机快照（选中集/手势/状态）——
   * 手势排障用（E2E 依赖；工厂内赋值，单例钩子随实例就绪） */
  (window as any).__lsDebug = () => ({
    selected: [...store.selectedIds],
    state: store.state,
    gesture: store.gesture === null ? null : { kind: store.gesture.kind, itemId: store.gesture.itemId, centerScale: store.gesture.centerScale ?? null, pendingBB: store.gesture.pendingBB ?? null, pendingSize: store.gesture.pendingSize, pendingRotation: store.gesture.pendingRotation ?? null, rotDir: store.gesture.rotDir ?? null },
    historyLen: store.history.undoStack.length,
  });

  // 【多文档库】flushNow 一并暴露：宿主/调试可强制立即落盘（正常路径走 debounce）
  /* 【2026-11-12 方案 C 首屏门】见 EditorApi.whenSceneReady 头注。 */
  function whenSceneReady(): Promise<void> {
    const first = firstSpriteIds(FIRST_SPRITE_BATCH);
    for (const id of first) void ensureSprite(id); // 门批立即拉（幂等去重）
    const gate = Promise.all([roomShellReady(), awaitSprites(first)]).then(() => undefined);
    const cap = new Promise<void>((resolve) => {
      window.setTimeout(resolve, 4000); // 弱网兜底：渐进渲染好过盯门
    });
    return Promise.race([gate, cap]).then(() => {
      ensureAllSprites(); // 门后全量预取（fire-and-forget，不抢首屏带宽）
    });
  }

  return { applyProject, flushNow, whenSceneReady, assetProgress: spriteProgress };
}
