/* ===== 契约层：docs/07 §3.1 唯一权威类型（并行开发共享，修改需评审） ===== */

export type FaceId = 'A' | 'B' | 'C';             // A=左墙 B=右墙 C=地面
export type FaceKind = 'wall' | 'floor';
export type MountType = 'wall' | 'floor' | 'any'; // 类别-面白名单
export type ConstraintLevel = 'required' | 'strong' | 'weak';

/** 2D 向量：屏幕系为像素（y 向下）；UV 系分量 ∈ [0,1] */
export interface Vec2 { x: number; y: number; }

/** 3×3 单应矩阵，行主序；由 DLT 从 4 对点解出；约定 H[8]=1 */
export type Mat3 = readonly [
  number, number, number,
  number, number, number,
  number, number, number,
];

/** 四边形：4 角固定按 UV 角 (0,0)(1,0)(1,1)(0,1) 的对应序给出 */
export type Quad = readonly [Vec2, Vec2, Vec2, Vec2];

/** 7 个场景控制点（命名与归属见 docs/07 §3.2） */
export type SevenPointName =
  | 'pInnerBottom'       // 三面公共内角（内竖边下端，场景最深处）
  | 'pInnerTop'          // 左右墙共享内竖边上端
  | 'pOuterLeftTop'      // 左墙 A 外侧上角
  | 'pOuterLeftBottom'   // 左墙 A 外侧下角，同时是地面 C 左角
  | 'pOuterRightTop'     // 右墙 B 外侧上角
  | 'pOuterRightBottom'  // 右墙 B 外侧下角，同时是地面 C 右角
  | 'pNearCenter';       // 地面 C 近相机顶点（菱形前缘）

export interface SceneGeometry {
  /** 7 点屏幕坐标；编辑器拖点后重建 H 缓存 */
  points: Record<SevenPointName, Vec2>;
}

export interface FaceSizeMm { widthMm: number; heightMm: number; }

export interface Face {
  readonly id: FaceId;
  readonly kind: FaceKind;
  /** 由 7 点按 §3.2 归属导出的屏幕四边形（UV 角对应序） */
  readonly quad: Quad;
  /** 深度基数：A/B=0（d 值域 [0,1]），C=2（值域 [2,3]），两层不交叠，
      保证"墙→挂画→地面物"总绘制序（§4.8） */
  readonly faceDepth: number;
  /** 缓存：UV→屏幕单应；quadVersion 变更时失效重建 */
  readonly h: Mat3;
  /** 缓存：屏幕→UV（H⁻¹，换源重解而非矩阵求逆），拾取用 */
  readonly hInv: Mat3;
  /** 缓存版本戳：7 点几何变更时 +1 */
  readonly quadVersion: number;
  /** 可选物理尺寸（mm），启用物理系时用于换算（OQ-1） */
  readonly sizeMm?: FaceSizeMm;
}

/* ---------- 物品 ---------- */

/**
 * 设计画布逻辑尺寸（billboard 自由贴纸 x/y/wPx 的值域基准；与宿主
 * preset.DEFAULT_CANVAS 同一量纲——设计 px，渲染层按容器 letterbox 缩放，§2.1）。
 * 引擎此前无画布尺寸概念（decal 全程 UV 归一化域）；自由贴纸模式（2026-11-05
 * 用户裁决）把立式物品的着地点直接表达为设计画布坐标，值域由此常量权威定义。
 *
 * 【2026-11-10 画布参数化】画布改为**每文档**属性（房间裁切区等比满屏，宽恒
 * 960、高随模板）：本常量退为 **legacy 兜底默认**——不经 normalizeProject 注入
 * 的直载旧场景（1280×720 空间）按旧画布校验/钳制照常成立；产线一切文档经
 * normalizeProject（画布重标定迁移）→ setDesignCanvas 注入实际画布，引擎全部
 * 读 designCanvas()（深度归一化/拖拽钳制/序列化值域/required 断言）。
 */
export const DESIGN_CANVAS = { width: 1280, height: 720 } as const;

/** 当前生效画布（宿主注入；缺省 = legacy DESIGN_CANVAS）。模块级单例——单实例
 *  编辑器（用户裁决）+ normalizeProject 先于一切 loadScene 的时序保证其一法。
 *  对象只在本模块内替换（引用恒定返回当前值），外部不得改写。 */
let activeDesignCanvas: { readonly width: number; readonly height: number } = DESIGN_CANVAS;

/**
 * 注入当前文档画布（宿主 main/normalizeProject 在 loadScene 之前调用）：
 * 有限正数大声失败（画布是几何契约，坏尺寸不该被静默吞掉——§4.9 同基调）。
 * 幂等：同尺寸重复注入无害（热切换链每文档都会跑一遍）。
 */
export function setDesignCanvas(width: number, height: number): void {
  if (
    typeof width !== 'number' || !Number.isFinite(width) || width <= 0 ||
    typeof height !== 'number' || !Number.isFinite(height) || height <= 0
  ) {
    throw new Error(`setDesignCanvas：画布尺寸应为有限正数，收到 ${String(width)}×${String(height)}`);
  }
  activeDesignCanvas = { width, height };
}

/** 读当前生效画布（引擎内部唯一画布尺寸来源；宿主渲染/导出同源消费） */
export function designCanvas(): { readonly width: number; readonly height: number } {
  return activeDesignCanvas;
}

/** 两类物品的公共字段（判别联合的共享半区；白名单重建字段序见 serialize/scene.ts） */
interface SceneItemBase {
  readonly id: string;
  readonly assetId: string;
  /** 面内局部置前/置后档（整数，默认 0，钳 ±64；仅面内层内生效，§4.8/OQ-7）。
   *  billboard（自由贴纸）：同键域内的置顶/置底微调（y 深度键之上的档位）。 */
  zBias?: number;
  /** 手动抬升【2026-11-05 用户裁决】：billboard 贴图向上偏移（设计像素，≥0，钳 500）。
   *  人工放置范式下的"垫高度"——花瓶摆到柜前按 ↑ 抬到柜面观感。纯渲染偏移：
   *  约束/排序/命中全部无感（仅 renderer drawItemBillboard 消费），无宿主关系。 */
  liftPx?: number;
  /** 业务标签：深度层标志（如 'wall-mount-layer'，仅 decal 消费）等 */
  tags?: readonly string[];
  /** 锁定项：不参与 snap 写入与传播更新 */
  locked?: boolean;
}

/**
 * decal（平贴物，挂画/地毯/墙皮肤等）：位姿/尺寸真源在所在面的 UV 域，
 * 渲染时图片四角跟随面单应变形（"本来就平贴在面上"的物品）。三面透视系统
 * （mountType 白名单/面内钳制/跨面换绑/吸附）只对此形态生效。
 */
export interface DecalItem extends SceneItemBase {
  mountType: MountType;
  /** 位姿真源：u,v 为物品 UV 外接矩形左下角锚点（即 UV 角 (0,0) 侧角） */
  faceId: FaceId;
  u: number;
  v: number;
  /** 尺寸真源：UV 域宽高（w,h>0，required 校验范围） */
  w: number;
  h: number;
  /** 面内旋转角（度，绕锚点；resize/rotate 拒绝式校验通过后整体写入） */
  rotationDeg: number;
  /** 形态判别（缺省 = 'decal'，向后兼容 v2 档的省写） */
  renderMode?: 'decal';
}

/**
 * billboard（自由贴纸，2026-11-05 用户裁决"脱离三面约束"）：立式物品
 * （家具/花瓶/杯子）成为 1280×720 设计画布上的自由贴纸——画布任意位置拖放，
 * 着地点=松手位置；无面、无挂载白名单、无贴边钳制、无收缩兜底。
 *
 * 位姿真源：
 * - x,y = 着地点（图片内锚点像素）的设计画布坐标，clamp ∈ [0,1280]×[0,720]；
 * - wPx = 显示宽度（设计 px）；显示高 = wPx / aspectPx（按图片宽高比，不变形）。
 * 渲染：着地点屏幕位 = (x, y − liftPx)，显示矩形左上 = 着地点 − (anchorX×wPx,
 * anchorY×hPx)；不做面单应透视变形。
 * 遮挡：按着地点屏幕 y 自动判定（深度键 = 2 + y/720，y 大=近=后绘；越靠下越
 * 靠前），zBias 保留做微调，置顶/置底照常。无 faceId/u/v/w/h/mountType；
 * 不参与吸附/面钳制/传播。
 * 【K 2026-11-05 billboard 旋转+翻转解禁】rotationDeg（绕着地点、顺时针为正）
 * 与 flipX（水平镜像）为**纯渲染姿态**：不影响 y 深度排序、画布钳制与真源
 * 位姿（x/y/wPx），消费点=renderer 变换绘制 / hitTestItem 逆变换精确命中 /
 * serialize 白名单。decal 的 rotationDeg（required 必填、面内 UV 域语义）不受
 * 影响——两形态各自独立。
 */
export interface BillboardItem extends SceneItemBase {
  renderMode: 'billboard';
  /** 着地点（图片内锚点像素）设计画布 x ∈ [0,1280] */
  x: number;
  /** 着地点（图片内锚点像素）设计画布 y ∈ [0,720] */
  y: number;
  /** 显示宽度（设计 px，∈(0,1280]）；显示高按 aspectPx 保比例 */
  wPx: number;
  /** 显示宽高比（图片 pxW/pxH，宿主注入；缺省 1） */
  aspectPx?: number;
  /**
   * 图片内锚点（归一化，0..1 相对裁后内容；缺省 (0.5, 1)=底边中点）。
   * 语义：图片中"真正着地的那个点"——如桌子的某条腿尖、条案的最低脚。
   * (x,y) 即该像素的画布坐标；非对称图片姿态由此正确。
   */
  anchorX?: number;
  anchorY?: number;
  /** 旋转角（度，绕着地点 (x, y−liftPx)，顺时针为正；缺省 0）。纯视觉姿态：
   *  恒合法（无面域可越），不进深度键、不进钳制。 */
  rotationDeg?: number;
  /** 伪 3D 视角偏转（度，水平 yaw，∈[-15,15]，缺省 0）。纯视觉姿态（与
   *  rotationDeg 同语义域）：检出侧板带的箱体贴纸走面分解重投影，其余贴纸
   *  走全局渐变退化变形（全贴纸开放，效果用户自选）——两路同产等宽条带表，
   *  外框/命中/深度零影响，见 yaw.ts。 */
  yawDeg?: number;
  /** 水平镜像翻转（缺省 false）。渲染期 scale(-1,1) 镜像贴图；图片内锚点取
   *  镜像语义 anchorXeff = 1−anchorX（翻转后着地像素不跳位）。 */
  flipX?: boolean;
}

/**
 * 场景物品判别联合（自由贴纸模式 2026-11-05）：
 * - faceId 存在 = decal（face 物品，三面透视系统管辖）；
 * - faceId 不存在 + renderMode='billboard' = billboard（自由贴纸，画布 px 域）。
 * 消费方以 renderMode 判别收窄后各取位姿域（TS 判别联合静态保证 billboard
 * 不携带 faceId/u/v/w/h/mountType——grep 复核由类型系统兜底；billboard 的
 * rotationDeg/flipX 是自有渲染姿态域，与 decal 的 rotationDeg 各自独立）。
 */
export type SceneItem = DecalItem | BillboardItem;

/* ---------- 管线级数据结构（§4） ---------- */

/** 角点锚定半平面钳制："特定角不越线"的通用化表达（§4.3） */
export interface AnchorClamp {
  readonly anchor: 'll' | 'lr' | 'ul' | 'ur' | 'center';  // 物品 footprint 锚角
  readonly n: Vec2;          // 合法半平面法向（UV 域）
  readonly c: number;        // dot(n,p)+c ≥ 0 为合法
  readonly level: ConstraintLevel;
}

/** 参考线（屏幕域，仅渲染；求解与渲染分离，§4.4）。
 *  【精简 2026-11-05·刀4】'gap'/'slot' 成员已随 gap 等距候选/盛放槽磁吸删除收窄。 */
export interface GuideLine {
  readonly kind: 'align' | 'static';
  readonly p1: Vec2; readonly p2: Vec2;
  readonly axis: 'x' | 'y';
}

/** 吸附结果：nudge 叠加于拖拽位移，guides 仅渲染（§4.4） */
export interface SnapResult {
  readonly nudge: Vec2;
  readonly guides: readonly GuideLine[];
}

/* ---------- 回收站（数据形状在引擎；UI 归宿主，OQ-3） ---------- */

export interface RecycleBinEntry {
  readonly itemId: string;
  readonly reason: 'support-removed' | 'user-delete';
  readonly item: SceneItem;      // 入站时完整真源，恢复时原样回填
  readonly deletedAtSeq: number;
}
export interface RecycleBin { entries: readonly RecycleBinEntry[]; }

/* ---------- 场景与快照 ---------- */

export interface Scene {
  readonly id: string;
  /** 投影模式：伪透视（真单应）或等距（仿射特化，§4.1） */
  projectionMode: 'perspective' | 'isometric';
  geometry: SceneGeometry;
  items: readonly SceneItem[];
  recycleBin: RecycleBin;
  /* 【精简 2026-11-05】advancedMode（刀1）/constraints（刀3：显式约束收官，required
   *    只剩隐式不变量）/connectors（刀3：Connector 组整删）/slots（盛放机制整体
   *    拆除：人工放置不需要盛放——"杯子放桌上"由用户手动拖+置顶层级覆盖）
   *    已随 schema v2 迁移链定版——v1 旧档四键由 migration[1] 统一丢弃。 */
}

/** 快照：一次合法落位后的场景深拷贝（不可变）；required 断言失败回滚基准 */
export interface Snapshot {
  readonly seq: number;          // 单调递增
  readonly scene: Scene;
}

/* ---------- 每帧管线输入/输出（宿主→core 的唯一通道） ---------- */

export interface PointerFrame {
  readonly pointer: Vec2;                        // 屏幕像素
  readonly modifiers: { alt: boolean; shift: boolean; ctrl: boolean };
}
export interface RenderItemPacket {
  readonly itemId: string;
  readonly cornersScreen: readonly [Vec2, Vec2, Vec2, Vec2]; // 投影后四角（decal=面变形四角；billboard=竖立屏幕矩形四角）
  readonly depthKey: number;
  /** billboard 附加信息（decal 缺省）：宿主据此画"竖立不变形的图片"。
      cornersScreen 仍给出包围四角（=显示矩形），宿主可直接 clip+drawImage 到该矩形。 */
  readonly billboard?: {
    /** 图片内锚点像素的屏幕坐标（=footprint 中心投影；图片按 anchorX/Y 悬挂于此点） */
    readonly anchorScreen: Vec2;
    /** 屏幕显示宽（px）与显示高（px，按 aspectPx 保持图片比例） */
    readonly widthPx: number;
    readonly heightPx: number;
    /** 显示矩形左上角屏幕坐标（= anchorScreen − anchor×显示宽高；宿主 drawImage 原点）。
        cornersScreen[0] 与此相等（保留 cornersScreen 契约不变）。 */
    readonly topLeftScreen: Vec2;
  };
}
export type HighlightKind =
  /* 【精简 2026-11-05·刀4】{type:'snap'; target} 变体已删：吸附目标由 guides
   *  参考线表达（两遍法第二遍产物原样透传），宿主少一条渲染分支。
   *  【精简 2026-11-05·盛放拆除】'slot-preview' 变体已删：唯一发射方 findDropTargets
   *  随盛放机制整体拆除（人工放置不需要盛放——宿主高亮归壳自渲染）。 */
  | { type: 'face-preview'; faceId: FaceId }     // 换面预高亮
  | { type: 'clamp-edge'; faceId: FaceId }       // 沿边滑动指示
export interface RenderPacket {
  readonly frameId: number;
  readonly items: readonly RenderItemPacket[];   // 已按层序（远→近）排列=绘制序
  readonly highlights: readonly HighlightKind[];
  /** 吸附参考线（§4.4 两遍法第二遍产物，屏幕域线段；求解与渲染分离的渲染半区）。
      C2 报告的契约缺口，集成者裁决补：solveSnap 的 guides 原样透传，宿主直接画 */
  readonly guides: readonly GuideLine[];
}

/* ---------- 单向约束传播图（§4.6） ---------- */

/* 【精简 2026-11-05·盛放拆除】PropagationEdge 已删：placement 边（唯一边来源，
 *  connector 刀3 先删）随盛放机制拆除——传播图恒为空图（buildPropagationGraph
 *  恒等实现）。edges 保留契约形状（恒空数组），管线⑥调用点不动。 */
export interface PropagationGraph {
  readonly topoOrder: readonly string[];         // 拓扑序（无环时=items 出现序）
  readonly edges: readonly [];
}

/* ---------- 定稿占位（原 §3.6 占位，并行开发前冻结） ---------- */

/** required 断言失败描述（§4.9 validateRequired 输出） */
export interface ConstraintViolation {
  readonly constraintId: string;
  readonly itemId: string;
  /* 【精简 2026-11-05·刀3】'half-plane'/'connector-rigid' 已随显式约束/Connector 组
   *  删除收窄。【精简 2026-11-05·盛放拆除】'propagation'（唯一发射方=placement
   *  引用完整性/盛放字段有限性校验）随盛放机制拆除收窄——required 只剩隐式
   *  不变量发射的四类。 */
  readonly kind:
    | 'inside-face'
    | 'size-range'
    | 'mount'
    /** G3-P1-4（开源审计）：字段值域非法（如 renderMode 枚举错/aspectPx 非有限正数/
        anchorX、anchorY 非有限或越 [0,1]）。这些字段不参与既有几何判定的分类，
        独立成类避免把"渲染字段坏值"误报成 inside-face/size-range 等几何维度的违例。 */
    | 'invalid-field';
  readonly message: string;
}

/** 吸附求解帧上下文（§4.4；solveSnap 唯一入参）。
 *  【精简 2026-11-05·刀4】slotAnchors（波 3 磁吸第 5 类候选）与 snapState（滞回
 *  lockedTarget 跨帧回写通道）已随槽磁吸/滞回机制删除——solveSnap 无跨帧状态。 */
export interface DragCtx {
  /** 被拖物（decal 平贴物：吸附是三面 UV 域语义，billboard 自由贴纸在管线
   *  入口早退、不入 snap 路径——V1 无屏幕空间吸附） */
  readonly dragged: DecalItem;
  readonly face: Face;                              // 被拖物当前所在面
  readonly faces: Record<FaceId, Face>;
  /** 同面参考物（调用方已剔除被拖物自身、锁定件与 billboard 件） */
  readonly sameFaceItems: readonly DecalItem[];
  /** 被拖物 4 角 + 中心（屏幕域，按 §4.4 探测点序） */
  readonly probePtsScreen: readonly Vec2[];
  readonly modifiers: { ctrl: boolean };
}

/** 面几何构造性错误（§4.1：凸性/共线/消失线判据失败） */
export class FaceGeometryError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'FaceGeometryError';
  }
}

/** 管线上下文/结果（§3.6；runPipeline 契约）。
 *  options【精简 2026-11-05·刀2】只留 snapEnabled——collisionEnabled/collisionMode
 *  已随碰撞阶段删除（碰撞/避让归用户品味，用户裁决）。 */
export interface PipelineContext {
  scene: Scene;
  faces: Record<FaceId, Face>;
  drag: { itemId: string; frame: PointerFrame } | null;
  options: {
    snapEnabled: boolean;
  };
}
export interface PipelineResult {
  scene: Scene;
  render: RenderPacket;
  lastValid: Snapshot;
}
export interface SceneDocument {
  schemaVersion: number;
  scene: Scene;
}
