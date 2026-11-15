/**
 * Canvas2D 渲染器（docs/07 §2.1 渲染器消费 RenderPacket / §2.2 渲染层可插拔）。
 *
 * 职责纪律：只读 RenderPacket + faces[id].quad + 场景元数据（配色/标签/组合关系）
 * 绘制，绝不计算物品位姿、绝不回写场景（docs/07 §7 风险表"渲染层回写位姿"禁令）。
 * 深度序直接用 RenderPacket.items 数组序（管线已按绘制序远→近排列）。
 *
 * D2 四项升级落点：
 *  - A 真实参考线：drawGuides 按 RenderPacket.guides 画（align=青实线 /
 *    static=蓝灰细线 + kind 旁标小字），替换旧"snap 十字示意"；
 *    【精简 2026-11-05·刀4】gap/slot 两式已随引擎 GuideLine.kind 收窄删除；
 *  - B 碰撞红染（【精简 2026-11-05·刀2】已删）：collision 高亮变体随引擎碰撞阶段
 *    移除，红染/橙描边路径一并退役；
 *  - C 多选集逐件白框已随【2026-11-08 无框交互】删除——物品本体零装饰，
 *    选中指示完全交给四角按钮（用户裁决"不要四周的边框"）；组视觉联动
 *    已随刀3 Connector 组删除退役；
 *  - E 程序化贴图：drawItem clip 四角 path 后 drawImage 纹理适配包围盒，
 *    未命中纹理表回落 preset 色块。
 *  - A2 真实图片测试专项：真实 sprite 优先轨——getTexture 命中项目注入的
 *    贴图批（initSprites 加载）则贴图（同 clip + drawImage 拉伸 AABB），未命中
 *    回落 preset 色块（两级降级）。【2026-11-06 波次2】原"程序化纹理 textureOf"
 *    中间轨随参数化拆除：TEXTURE_PAINTERS 的 key 全是已退役 asset_* id，对
 *    项目注入清单全是死代码；素材假定已处理好，降级链收直为 sprite → 色块。
 *
 * 【精简 2026-11-05·盛放拆除】原"波 3 契约化 slot-preview 槽高亮"整链已删
 * （drawSlotHighlight/COLOR_SLOT_PREVIEW/RenderExtras.dragId）——slot-preview
 * 变体随引擎 HighlightKind 收窄退役；"杯子放桌上"由用户手动拖+置顶层级覆盖。
 *
 * B1 billboard 专项落点：
 *  - drawItem 双分支：RenderItemPacket.billboard 存在（引擎已算好竖立屏幕矩形）
 *    时**不做透视 clip**——sprite/程序化纹理直接 drawImage 到屏幕矩形
 *    （cornersScreen[0]/[2] 即左上/右下，矩形 = anchor.x−width/2, anchor.y−height,
 *    widthPx, heightPx），描边/选中角标/G 徽标画在同一屏幕矩形上；
 *    decal 物品（缺省）保持"四角 path clip + AABB"路径逐位不变。
 *  - 手势预览：billboard 物品 resize 预览按引擎同式重算竖立矩形
 *    （previewBillboardCorners：锚=UV 底边中点投影、宽=w×kU、高=宽/aspectPx），
 *    不再走 UV 四角透视投影（那是"拍扁到地面"的错误预览）。
 */
import { applyH, designCanvas, type DecalItem, type Face, type FaceId, type GuideLine, type HighlightKind, type RenderItemPacket, type RenderPacket, type Scene, type Vec2 } from './constraints';
import type { AssetPreset } from './preset';
import { getTexture, getYawPlan } from './textures';
import { fallbackStrips, yawStrips, type YawStrip } from './yaw';

/* ==================== 配色（任务书 A/B/C 逐条对应） ==================== */

const COLOR_FACE_A = '#2b3245';
const COLOR_FACE_B = '#322b41';
const COLOR_FACE_C = '#26333a';
const COLOR_FACE_EDGE = '#55607a';
const COLOR_PREVIEW_OK = 'rgba(77,216,230,0.28)'; // 合法换面预高亮（§5.2）
const COLOR_PREVIEW_BAD = 'rgba(160,160,160,0.30)'; // mountType 否决=灰高亮（§5.2）
const COLOR_CLAMP = '#ff9f43'; // 橙色沿边滑动指示（clamp-edge 保留）

/** 参考线样式（任务书 A + E1/V1 grid 四式）：align=青色实线、static=蓝灰细线、
 * 【精简 2026-11-05】gap/slot/grid 三键已随网格吸附删除与引擎 GuideLine.kind
 *  收窄（'align'|'static'）移除。 */
const GUIDE_STYLE: Record<GuideLine['kind'], { color: string; width: number; dash: readonly number[] }> = {
  align: { color: '#4dd8e6', width: 1.5, dash: [] },
  static: { color: '#8a9bb4', width: 1, dash: [] },
};

/** 物品装饰（【2026-11-08 无框交互】）：物品本体零装饰——选中指示完全交给
 *  四角按钮（用户裁决"不要四周的边框"）；旧白框/柔光/四角白点/组金框/
 *  slot-preview 金框全部退役。 */

/** 画布视图变换：设计坐标（当前文档画布，designCanvas()）→ 容器 CSS 尺寸；
 *  渲染全程只经此缩放 */
export interface ViewTransform {
  readonly scale: number;
  readonly offsetX: number;
  readonly offsetY: number;
}

/** 由画布元素实际 CSS 尺寸计算 letterbox 视图变换（【2026-11-10 画布参数化】
 *  设计画布 = 当前文档画布 designCanvas()，normalizeProject 注入随文档切换）。
 *  【2026-11-15 fit 钳制 ≤1（壳图清晰度升级批）】fit 基底 scale 钳 ≤1：大屏
 *  （4K 等）不再把 1152 源的壳图上采样拉伸（1.8× 上采样 = 糊），改为居中留白
 *  （画布外是页面底色，预期行为）。只钳 fit 基底——用户手动 zoom>1 的放大看
 *  细节路径（composeZoomView 基底×zoom）不受影响。 */
export function computeView(cw: number, ch: number): ViewTransform {
  const cv = designCanvas();
  const scale = Math.min(1, cw / cv.width, ch / cv.height);
  return { scale, offsetX: (cw - cv.width * scale) / 2, offsetY: (ch - cv.height * scale) / 2 };
}

/* ==================== 滚轮缩放（2026-11-09）====================
 * 架构裁定：ViewTransform 是渲染(setTransform)/输入(eventToDesign)/覆盖层摆位
 * 三侧的唯一视图真源——用户缩放只改 view 的值（fit 基底 × zoom + 像素平移），
 * 引擎/场景/吸附/参考线全在设计坐标域零感知，"物品跟着缩放"与"指针交互随
 * zoom 精确"都由现有双侧变换自动保证。画布元素 CSS 尺寸恒为 fit（不溢出
 * #stage 布局）；物理缓冲随 zoom 超采样保清晰（main.ts applyViewport）。 */

/** zoom 钳制范围：0.25×（全场景四分之一角）– 4×（贴纸细节）。 */
export const ZOOM_MIN = 0.25;
export const ZOOM_MAX = 4;

export function clampZoom(z: number): number {
  return Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, z));
}

/** fit 基底 × 用户视口（zoom 倍率 + 相对基底的像素平移）→ 视图变换。 */
export function composeZoomView(
  base: ViewTransform,
  zoom: number,
  panX: number,
  panY: number,
): ViewTransform {
  return { scale: base.scale * zoom, offsetX: base.offsetX + panX, offsetY: base.offsetY + panY };
}

/** zoom-to-cursor 锚定数学：给定当前 view、fit 基底、鼠标 CSS 坐标（相对画布
 *  左上角）与目标 zoom，反解 pan 使鼠标所指的设计坐标点缩放后保持屏幕位置
 *  不动（滚轮缩放的标准体验）。纯函数供单测（不动点性质见 tests）。 */
export function zoomAnchorPan(
  base: ViewTransform,
  view: ViewTransform,
  pointerCss: { x: number; y: number },
  nextZoom: number,
): { panX: number; panY: number } {
  const ax = (pointerCss.x - view.offsetX) / view.scale;
  const ay = (pointerCss.y - view.offsetY) / view.scale;
  const s = base.scale * nextZoom;
  return { panX: pointerCss.x - ax * s - base.offsetX, panY: pointerCss.y - ay * s - base.offsetY };
}

/** 视口 pan 钳制（【2026-11-13 二次修正：允许放大后自由平移看更大范围】）。
 *
 * 历史（两轮）：
 *  - 【2026-11-11】首版钳制：要求「内容矩形恒覆盖视口」——放大后不能把内容
 *    移出视口，只能贴着边看。用户真机反馈"放大后拖动，被固定在一个大小范围"：
 *    这条钳制把**平移也锁死了**（内容已盖满视口时 pan 被完全钳回 0，拖不动）。
 *  - 【2026-11-13】改为**宽松边界**：只为"防丢"兜底（保证内容至少有一部分
 *    留在视口内可点回来），不再强制覆盖。放大后可以自由拖到任意区域——包括
 *    看到设计画布之外的空白（画布外是页面底色，不是"渲染失败"）。
 *
 * 语义：
 *  - 内容 ≥ 视口：pan 允许范围 = 让内容任一边缘仍与视口相交（留存 = 视口尺寸的
 *    1/4，保证有实体可抓回），即 left ∈ [−(w − keep), cw − keep]；
 *  - 内容 < 视口（zoom<1 缩小档）：居中（缩小态没有"看更大范围"的语义）。
 * 纯函数，wheel/pinch/panDrag 三条输入路径经 main.applyViewport 单点生效。 */
export function clampViewPan(
  base: ViewTransform,
  zoom: number,
  panX: number,
  panY: number,
  cw: number,
  ch: number,
): { panX: number; panY: number } {
  const cv = designCanvas();
  const s = base.scale * zoom;
  const w = cv.width * s;
  const h = cv.height * s;
  // 防丢留存：内容至少保留视口的 1/4 在屏内（可抓回来）
  const keepX = Math.min(w, Math.max(64, cw * 0.25));
  const keepY = Math.min(h, Math.max(64, ch * 0.25));
  let px: number;
  let py: number;
  if (w >= cw) {
    // 内容左缘允许 [−(w − keepX), cw − keepX]（更宽松：可把内容大部分推出视口）
    const left = base.offsetX + panX;
    px = Math.min(cw - keepX, Math.max(-(w - keepX), left)) - base.offsetX;
  } else {
    px = (cw - w) / 2 - base.offsetX; // 内容窄于视口：居中（两侧留白对称）
  }
  if (h >= ch) {
    const top = base.offsetY + panY;
    py = Math.min(ch - keepY, Math.max(-(h - keepY), top)) - base.offsetY;
  } else {
    py = (ch - h) / 2 - base.offsetY;
  }
  return { panX: px, panY: py };
}

/** 渲染附加态（壳状态机算好传入；渲染只画不算） */
export interface RenderExtras {
  /** 跨面 pending 目标面（半透明预高亮） */
  readonly pendingFaceId: FaceId | null;
  /** pending 面是否被 mountType 白名单否决（灰 vs 亮） */
  readonly pendingDenied: boolean;
  /** 按钮目标（【2026-11-08 无框交互】）：单选时渲染四角按钮（腿×2+↶↷×2）；
   *  null=无按钮（多选/未选中）。按钮屏幕位置由渲染端从 quad 推（纯渲染几何） */
  readonly handleTargetId: string | null;
  /** 背景网格预览的目标面（任务书 B 性能纪律：只画被拖物/手柄目标所在一面；null=不画） */
  /**
   * 手势本地预览（任务书 A，§5.6 拒绝式变体）：resize/rotate 手势期间壳持
   * pending 值本地渲染，不动 scene（落位才引擎裁决）。
   * 【自由贴纸模式 2026-11-05】双形态：billboard 预览 wPx/x/y/rotationDeg
   *   （【2026-11-06 缩放跟手】resize 抓角缩放以对角为锚，着地点随缩放平移——
   *   x/y 是手势预览意图，非手势缺省仍读 scene 真源），
   *   decal 预览 UV w/h/u/v/rotation（四角经 face.h 投影，旋转预览自行 R(θ)，
   *   与引擎 buildRenderPacket 同约定）。
   */
  readonly gesturePreview:
    | { kind: 'billboard'; itemId: string; wPx: number; x?: number; y?: number; rotationDeg?: number }
    | { kind: 'decal'; itemId: string; w: number; h: number; u: number; v: number; rotationDeg: number }
    | null;
}

/** 一次性绘制整帧（Canvas2D 即时模式，每帧全量重绘）。 */
export function drawFrame(
  ctx: CanvasRenderingContext2D,
  packet: RenderPacket,
  faces: Record<FaceId, Face>,
  scene: Scene,
  extras: RenderExtras,
  view: ViewTransform,
  dpr = 1,
): void {
  const { scale, offsetX, offsetY } = view;
  ctx.save();
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height);
  ctx.setTransform(scale * dpr, 0, 0, scale * dpr, offsetX * dpr, offsetY * dpr);

  drawFaces(ctx, faces, extras, view, dpr);

  // E1/V1 网格预览（任务书 B 加分项）：开启时在被拖物（或手柄目标）所在面画淡格点；
  // 性能纪律：只画一个面、步长≥0.05（≤400 点/面），且只描点不画线。

  // 物品：数组序=绘制序（远→近）；四角 path 来自引擎投影（cornersScreen）。
  // 手势预览（A）：非 null 时该物品四角改由预览位姿重投影（壳把预览尺寸/角度
  // 算好递进来，投影仍是 face.h 单应——渲染端只做"位姿→屏幕"直读，不算意图）。
  // 【自由贴纸模式 2026-11-05】billboard：绘制直读 item.x/y/wPx（drawItemBillboard
  // 形态分支），手势预览换 pending wPx（x/y 位姿在手势中不动）。
  const byId = new Map(scene.items.map((it) => [it.id, it] as const));
  for (const rp of packet.items) {
    const item = byId.get(rp.itemId);
    if (item === undefined) continue; // 防御：packet 与场景短暂漂移
    let corners = rp.cornersScreen;
    // 【K 2026-11-05】billboard 手势预览位姿（wPx/x/y/rotationDeg）透传给绘制分支
    // ——sprite/白框按预览值画（旧实现 resize 预览只换手柄四角、sprite 不跟随，
    // 此处一并修正：预览矩形与 sprite 同源；【2026-11-06 缩放跟手】x/y 为抓角
    // 缩放的着地点预览意图，缺省读真源）
    let bbPreview: { wPx: number; x?: number; y?: number; rotationDeg: number } | null = null;
    if (
      extras.gesturePreview !== null &&
      extras.gesturePreview.itemId === rp.itemId
    ) {
      if (extras.gesturePreview.kind === 'billboard' && item.renderMode === 'billboard') {
        const gp = extras.gesturePreview;
        corners = billboardRectOf(item, gp.wPx, gp.x !== undefined || gp.y !== undefined ? { x: gp.x ?? item.x, y: gp.y ?? item.y } : undefined).corners;
        bbPreview = {
          wPx: gp.wPx,
          x: gp.x,
          y: gp.y,
          rotationDeg: gp.rotationDeg ?? item.rotationDeg ?? 0,
        };
      } else if (extras.gesturePreview.kind === 'decal') {
        corners = previewCorners(item as DecalItem, extras.gesturePreview, faces);
      }
    }
    drawItem(
      ctx,
      item,
      corners,
      bbPreview,
    );
  }

  /* --- A：真实参考线（RenderPacket.guides，引擎 §4.4 两遍法产物原样画） --- */
  drawGuides(ctx, packet.guides);

  drawHighlights(ctx, faces, packet.highlights, extras);

  // 【2026-11-08 无框交互 v3】四角按钮不再由 canvas 绘制——搬进 DOM 覆盖层
  // （overlay-buttons.ts，真 SVG+CSS 动效；壳每帧经 overlayLayoutOf 取摆位）。
  // canvas 只画场景（房间+物品+参考线），UI 控件归 DOM。

  ctx.restore();
}

/**
 * 手势预览四角投影（任务书 A）：预览位姿 (u,v 保持 scene 真源，w/h/rotation 用
 * 预览值) 的 footprint 四角经 face.h 投影。
 *
 * 旋转投影约定（与引擎 buildRenderPacket 对齐，约定以引擎为准）：rotationDeg=0 时
 * 直接用未旋转 UV 四角（与引擎管线 cornersScreen 逐位同式）；非 0 时四角绕锚点
 * (u,v)（SceneItem 注释"u,v 为左下角锚点，rotationDeg 绕锚点"）在 UV 域做 R(θ)
 * 后再投影——引擎 rotFootprintAabb（E3）落地后若约定不同，以引擎实现为准修正
 * （注释留痕：渲染四角必须与引擎旋转投影同约定）。
 */
function previewCorners(
  item: DecalItem,
  preview: { itemId: string; w: number; h: number; u: number; v: number; rotationDeg: number },
  faces: Record<FaceId, Face>,
): readonly [Vec2, Vec2, Vec2, Vec2] {
  const face = faces[item.faceId];
  if (face === undefined) return [] as unknown as readonly [Vec2, Vec2, Vec2, Vec2];
  const rad = (preview.rotationDeg * Math.PI) / 180;
  const cos = Math.cos(rad);
  const sin = Math.sin(rad);
  // 四角 UV（相对预览锚点 (u,v) 与预览 w/h）：rotationDeg 绕锚点。
  /* 【G5-P1-1 修复·开源审计】旋转式必须与引擎权威定义一致：clamp.ts 头注
   * "rotationDeg 顺时针为正——R(θ)·(x,y) = (x·cosθ + y·sinθ, −x·sinθ + y·cosθ)"。
   * 原壳实现用 (x·cos−y·sin, x·sin+y·cos)（数学标准逆时针），与引擎**镜像相反**：
   * 手势预览逆时针转、松手 rotateItem 裁决落位后变顺时针——预览跳变。
   * 此处改为引擎同式（顺时针），与 run.ts 旋转投影分支/faces 命中/aabb 凸包一致。 */
  const local: readonly Vec2[] = [
    { x: 0, y: 0 },
    { x: preview.w, y: 0 },
    { x: preview.w, y: preview.h },
    { x: 0, y: preview.h },
  ];
  const corners = local.map((d): Vec2 => {
    const ru = d.x * cos + d.y * sin;
    const rv = -d.x * sin + d.y * cos;
    const r = applyH(face.h, preview.u + ru, preview.v + rv);
    return { x: r.x, y: r.y }; // applyH 返回含分母 w 的齐次结果，渲染只取 xy
  });
  return [corners[0]!, corners[1]!, corners[2]!, corners[3]!];
}

/**
 * billboard 自由贴纸显示矩形（与引擎 run.ts billboard 投影分支/hitTestItem 同式）：
 * 着地点 = ptOverride ?? (x, y − liftPx)（【2026-11-06 缩放跟手】resize 抓角缩放
 * 以对角为锚，着地点随缩放平移——手势预览传 pending 着地点，缺省读真源）；
 * 宽 = wPxOverride ?? wPx（resize 预览传 pending 值）；
 * 高 = 宽 ÷ aspectPx（缺省 1）；矩形左上 = 着地点 − anchorXeff×宽 − anchorY×高
 * （【K 2026-11-05】anchorXeff = flipX ? 1−anchorX : anchorX——镜像后着地像素
 * 语义，与引擎投影分支同式；未翻转时逐位同旧式）。
 * 返回竖立屏幕矩形四角（左上/右上/右下/左下，与引擎 cornersScreen 契约同序）
 * + 等价的 {anchorScreen,widthPx,heightPx,topLeftScreen}。
 */
function billboardRectOf(
  item: Scene['items'][number] & { renderMode: 'billboard' },
  wPxOverride?: number,
  ptOverride?: { x: number; y: number },
): { corners: readonly [Vec2, Vec2, Vec2, Vec2]; rect: NonNullable<RenderItemPacket['billboard']> } {
  const widthPx = wPxOverride ?? item.wPx;
  const aspect = item.aspectPx ?? 1;
  const heightPx = widthPx / (aspect > 0 ? aspect : 1);
  const anx = Math.min(Math.max(item.anchorX ?? 0.5, 0), 1);
  const any = Math.min(Math.max(item.anchorY ?? 1, 0), 1);
  const axEff = item.flipX === true ? 1 - anx : anx;
  const gx = ptOverride !== undefined ? ptOverride.x : item.x;
  const gy = ptOverride !== undefined ? ptOverride.y : item.y - (item.liftPx ?? 0);
  const tlx = gx - axEff * widthPx;
  const tly = gy - any * heightPx;
  return {
    corners: [
      { x: tlx, y: tly },                       // 左上
      { x: tlx + widthPx, y: tly },             // 右上
      { x: tlx + widthPx, y: tly + heightPx },  // 右下
      { x: tlx, y: tly + heightPx },            // 左下
    ],
    rect: {
      anchorScreen: { x: gx, y: gy },
      widthPx,
      heightPx,
      topLeftScreen: { x: tlx, y: tly },
    },
  };
}

/* ---------------- 背景三面 ---------------- */

/** 房间壳背景图（applyProject → setRoomShell 注入的项目背景）。
 *  铺底后三面只画极淡描边+面标签——墙纸/地板纹理全部来自壳图本身，
 *  物品投影、billboard 比例尺与背景墙线自然一致（投影重对齐专项）。 */
let roomShellImg: HTMLImageElement | null = null;
let roomShellLoaded = false;
/** 壳图加载失败标记（【2026-11-11 加载优化】此前 404/网络失败无 onerror：
 * roomShellReady 傻等满 10s 超时，画布静默透明底无任何线索）。失败也算"落定"
 * ——与 sprite 批"失败剔除不阻塞导出"同一降级哲学。 */
let roomShellFailed = false;
/** 运行时壳配置（【2026-11-06 波次2】初始 null——preset.ROOM_SHELL 缺省已随
 *  数据搬家删除，背景完全来自项目文档；applyProject 必在首帧前 setRoomShell
 *  注入。null 期间 drawShell 空守卫不画壳（透明底），绝不回落写死背景）。
 *  crop 恒为 **1152 源像素空间**量测（project.template.json 原样）——1448 高清档
 *  的源区换算在 drawShellImage 绘制时按档位完成，cfg 本体不变形（文档态纯净）。 */
let roomShellCfg: Readonly<{ src: string; x: number; y: number; w: number; h: number; crop?: readonly [number, number, number, number] }> | null = null;

/* ---------------- 高清壳动态选图（2026-11-15 壳图清晰度升级批） ----------------
 * 现役六套 shell.webp 全是 1152×864 源；大屏（4K/视网膜）fit 渲染要 1.8× 上
 * 采样 → 糊。壳域新增同目录 shell-1448.webp（1448×1086，四角透明）；加载按
 * 需求动态选档：
 *  - 屏幕档：画布可用宽 × devicePixelRatio > SHELL_HIRES_THRESHOLD（=1152×1.2，
 *    渲染需求超过 1152 源才算高清屏——普通笔记本 dpr=1 宽<1382 不拉，手机不受
 *    影响）→ 拉 shell-1448.webp；404 静默回落 1152 原档（老缓存/未同步模板零硬
 *    依赖）。首载定档，跨屏拖动不翻转（最小实现；导出恒用大图兜底画质）。
 *  - 导出档：export 两处出口先 ensureHiresShellReady() 恒升级 1448（缺失则保持
 *    现档照常导出）——full/background 与屏幕同一 roomShellImg，升级即全链受益。
 *  - crop 换算：roomShellHiRes 时 drawShellImage 把 1152 空间 crop ×1448/1152
 *    后再用（源区随图走，绘制矩形/几何零变化）。 */

/** 高清档判定阈值：渲染需求（设备像素宽）超过它才拉 1448 源。 */
const SHELL_HIRES_THRESHOLD = 1152 * 1.2;
/** 1448 源 / 1152 源的尺寸比（drawShellImage 源区换算系数）。 */
const SHELL_HIRES_SCALE = 1448 / 1152;
/** 当前 roomShellImg 是否 1448 高清档（false = 1152 原档/回落档）。 */
let roomShellHiRes = false;
/** 壳图加载代数（竞态守卫）：导出升级（ensureHiresShellReady）可能在 1152 首载
 *  在途时并发拉 1448——晚到的旧代 onload 不得覆盖已就位的新代位图。 */
let shellLoadGen = 0;

/** 项目文档壳 src（…/shell.webp）→ 同目录高清档（…/shell-1448.webp）；
 *  非 shell.webp 形态（用户自定义背景）返回 null——高清档只对模板壳存在。 */
function hiresSrcOf(src: string): string | null {
  if (!src.endsWith('/shell.webp')) return null;
  return src.slice(0, -'shell.webp'.length) + 'shell-1448.webp';
}

/** 屏幕高清档需求判定：画布可用宽（#stage 内容盒，同 resize() 口径）× dpr
 *  是否超过 1152 源的 1.2 倍冗余线。 */
function shellWantsHiRes(): boolean {
  const stageEl = document.getElementById('stage');
  if (stageEl === null) return false;
  const cs = getComputedStyle(stageEl);
  const availW = Math.max(0, stageEl.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight));
  const dpr = window.devicePixelRatio || 1;
  return availW * dpr > SHELL_HIRES_THRESHOLD;
}

/** 单次壳图加载（src + 可选回落档）：高清 404 时静默换回落 src 再试一次；
 *  两级都失败才置 roomShellFailed（透明底降级，与既有语义一致）。
 *  代数守卫：onload 只在仍是当前代（未被 setRoomShell/导出升级取代）时落位。 */
function loadShellImg(src: string, fallbackSrc: string | null): void {
  const gen = ++shellLoadGen;
  const img = new Image();
  img.onload = () => {
    if (gen !== shellLoadGen) return; // 旧代晚到：新代位图已接管，丢弃
    roomShellImg = img;
    roomShellHiRes = fallbackSrc !== null; // 走了高清档（fallback 在手 = src 是 1448）
    roomShellLoaded = true;
    /* 【2026-11-06 视觉走查 WARN 修复】渲染是事件驱动的：壳图晚于首帧就绪时，
     * 若此后无任何输入事件，画布停在"家具悬空在空白底"——广播一次 resize 让
     * 壳的 resize()→renderFrame() 把带壳帧补画出来（重算 letterbox 无副作用）。 */
    window.dispatchEvent(new Event('resize'));
  };
  img.onerror = () => {
    if (gen !== shellLoadGen) return; // 旧代晚到：失败也作废
    if (fallbackSrc !== null) {
      console.warn(`[editor] 高清壳缺失，回落 1152 版: ${src}`);
      loadShellImg(fallbackSrc, null);
      return;
    }
    roomShellFailed = true;
    console.warn(`[editor] 背景壳图加载失败（透明底渲染/导出背景为空）: ${roomShellCfg?.src ?? '(无配置)'}`);
  };
  img.src = src;
}

export function ensureRoomShell(): void {
  if (roomShellCfg === null || roomShellLoaded || roomShellFailed) return;
  const hi = hiresSrcOf(roomShellCfg.src);
  if (hi !== null && shellWantsHiRes()) {
    loadShellImg(hi, roomShellCfg.src); // 高清屏：1448 优先，404 回落 1152
  } else {
    loadShellImg(roomShellCfg.src, null);
  }
}

/**
 * 导出恒用大图（【2026-11-15 壳图清晰度升级批】export 两处出口调用）：
 * 当前壳已是 1448 档（或项目背景非模板壳/1448 缺失）立即落定；否则拉 1448 并
 * **热替换** roomShellImg（drawShellImage 按档位换算 crop，绘制几何零变化；
 * shellBlitCache 按 img 引用失效自动重烘）。1448 加载失败 resolve(false)——
 * 导出照常走当前档，不阻塞（与 roomShellReady 超时放行同一降级哲学）。
 */
export async function ensureHiresShellReady(): Promise<boolean> {
  if (roomShellCfg === null) return false;
  const hi = hiresSrcOf(roomShellCfg.src);
  if (hi === null) return false; // 非模板壳：无高清档概念
  if (roomShellHiRes) return true;
  const gen = ++shellLoadGen; // 升级即换代：在途 1152 首载落位时被代数守卫丢弃
  roomShellLoaded = false;
  roomShellFailed = false;
  return await new Promise<boolean>((resolve) => {
    const img = new Image();
    img.onload = () => {
      roomShellImg = img;
      roomShellHiRes = true;
      roomShellLoaded = true;
      window.dispatchEvent(new Event('resize')); // 屏幕帧同步吃高清（blit 缓存按 img 引用失效）
      resolve(true);
    };
    img.onerror = () => {
      if (gen === shellLoadGen) roomShellFailed = true; // 无回落档可回：按失败落定（导出照常透明底哲学）
      resolve(false);
    };
    img.src = hi;
  });
}

/** 替换背景壳（src/绘制矩形）并触发重载；调用方须保证新几何（七点）与图对齐。
 * 【2026-11-11 背景拖拽】src 未变的换参（仅挪 x/y 的落定提交）不重载位图——
 * 同图重解码会造成一帧透明闪烁且毫无必要，浏览器 HTTP 缓存命中也要走解码。 */
export function setRoomShell(cfg: { src: string; x: number; y: number; w: number; h: number; crop?: readonly [number, number, number, number]; }): void {
  if (cfg.src === roomShellCfg?.src && roomShellLoaded) {
    roomShellCfg = cfg; // 同图热更新：位图与失败标记原样保留
    return;
  }
  roomShellCfg = cfg;
  roomShellLoaded = false;
  roomShellFailed = false;
  roomShellImg = null;
  roomShellHiRes = false;
  shellLoadGen++; // 作废在途旧代加载（换壳语义）
  ensureRoomShell();
}

/* ---------------- 背景拖拽实时偏移（2026-11-11 触屏长按移动背景） ----------------
 * 长按背景拖动期间，偏移只加在壳图 blit 的屏幕平移上（shellBlitCache 缓存键
 * 不含偏移——纯平移对 blit 是仿射增量，无需重烘"最大单帧成本"的全幅位图）；
 * 松手落定时由宿主 setRoomShell 换 cfg 固化（同 src 不重载）。drawShellImage
 * 本体（导出/bake 路径）保持无偏移——拖拽是屏幕态，不是文档态。 */
let shellDragOffset = { x: 0, y: 0 };
export function setShellDragOffset(x: number, y: number): void {
  shellDragOffset = { x, y };
}

/* ==================== 导出专项（素材包导出复用壳绘制；屏幕路径零改动） ==================== */

/** 壳图就绪等待超时（ms）：加载失败/挂起时到点放行——导出继续（壳缺失时
 *  背景为透明，不阻塞导出管线；与 textures 的单张超时哲学一致）。 */
const ROOM_SHELL_READY_TIMEOUT_MS = 10000;

/**
 * 仅画房间背景壳（导出 background.png 用；【导出专项 2026-11-05】）：
 * 与 drawFaces 的壳绘制段**同一实现**（drawShellImage），保证导出背景与屏幕
 * 渲染逐位一致。调用方须先把 ctx 变换设为设计坐标空间（如
 * ctx.setTransform(scale, 0, 0, scale, 0, 0)——当前文档画布 → 输出像素；
 * 【2026-11-10 画布重标定】画布=房间裁切区等比满屏（bg 矩形 {x:0,y:0,w:960,h:H}），
 * 本函数公式自适应：s = bg.h/crop.h = 960/cw、dx' = (960 − cw·s)/2 ≈ 0、dy' = 0。
 * 壳图未加载时本函数不画（透明底）——导出侧应先 await roomShellReady()。
 */
export function drawShellBackground(ctx: CanvasRenderingContext2D): void {
  drawShellImage(ctx);
}

/**
 * 等待房间壳图就绪（导出侧用；【导出专项 2026-11-05】）：
 *  - 已加载（roomShellImg 就位）→ 立即 resolve；
 *  - 未加载 → 先 ensureRoomShell()（幂等：未启动则启动加载），再 50ms 轮询等待；
 *  - 超时（ROOM_SHELL_READY_TIMEOUT_MS）也 resolve（不 reject）——导出继续，
 *    与"单张素材失败不阻塞整批"的降级哲学一致。
 * 注意：不缓存 promise——setRoomShell 换壳后再次调用会重新等待新图就位。
 * 【2026-11-15 导出恒用大图】等待前先 ensureHiresShellReady()：屏幕档是 1152
 * （普通笔记本）时导出升级拉 1448 并热替换 roomShellImg；1448 缺失/失败落定
 * false，照常走当前档导出（不阻塞）。已加载成功路径同样先升级——导出坞展开
 * 时即换（早于任何绘制消费），full/background 与屏幕全链受益。
 */
export function roomShellReady(): Promise<void> {
  const upgrade = ensureHiresShellReady(); // fire-first-then-wait：升级先行，不等它拦路
  if (roomShellImg !== null || roomShellFailed) {
    return Promise.resolve(upgrade.then(() => undefined));
  }
  ensureRoomShell(); // 幂等：未启动则启动加载
  return new Promise<void>((resolve) => {
    const t0 = Date.now();
    const tick = (): void => {
      if (roomShellImg !== null || roomShellFailed || Date.now() - t0 >= ROOM_SHELL_READY_TIMEOUT_MS) {
        void upgrade.then(() => resolve());
        return;
      }
      window.setTimeout(tick, 50);
    };
    window.setTimeout(tick, 50);
  });
}

/**
 * 壳图铺底（【导出专项 2026-11-05】原 drawFaces 内联壳绘制段**原样抽取**成私有
 * 函数——屏幕路径（drawFaces）与导出路径（drawShellBackground）两处复用同一
 * 实现，保证导出背景与屏幕渲染逐位一致；语句仅移动不改写，屏幕渲染行为不变）。
 * 【2026-11-06 波次2】空守卫：roomShellCfg 初始 null（背景完全来自项目文档，
 * applyProject 必在首帧前 setRoomShell 注入）——未配置/未加载时不画壳（透明底）。
 */
function drawShellImage(ctx: CanvasRenderingContext2D): void {
  // 背景壳图铺底（letterbox 区外仍是暗底；图按项目量测矩形精确绘制）
  if (roomShellImg === null || roomShellCfg === null) return;
  const cfg = roomShellCfg;
  if (cfg.crop) {
    // 【2026-11-05 等比缩放版】源区 = 房间内容区；等比缩放使**高度**对齐画布
    // 上下边（不变形），水平方向居中、两侧留纸色空白（用户裁决：别变形、左右留白）
    // 【2026-11-15 高清壳】crop 恒为 1152 空间量测；1448 高清档按 1448/1152
    // 等比放大源区（绘制矩形 dx/dy/dw/dh 公式不动，几何零变化）。
    const [sx0, sy0, sw0, sh0] = cfg.crop;
    const k = roomShellHiRes ? SHELL_HIRES_SCALE : 1;
    const [sx, sy, sw, sh] = [sx0 * k, sy0 * k, sw0 * k, sh0 * k];
    // 【2026-11-05 用户定稿】高度贴合：等比缩放使房间内容**上下边贴满画布**
    // （全屋完整可见），水平居中、两侧留纸色空白；等比、不变形。
    const s = cfg.h / sh;
    const dw = sw * s, dh = sh * s;
    const dx = cfg.x + (cfg.w - dw) / 2;
    const dy = cfg.y;
    ctx.drawImage(roomShellImg, sx, sy, sw, sh, dx, dy, dw, dh);
  } else {
    ctx.drawImage(roomShellImg, cfg.x, cfg.y, cfg.w, cfg.h);
  }
}

/* ---------------- 壳图设备像素缓存（2026-11-06 拖拽灵敏度专项） ----------------
 * 每帧对大壳图 PNG 做 crop+缩放 drawImage 是全量重绘的最大单帧成本；预渲染到
 * 离屏画布后每帧只做一次设备像素 blit。缓存键 = 壳配置 + 画布尺寸 + 图引用。
 * 【2026-11-09 pinch-pan 修正】原实现按"烘焙时刻 view"预烘 + identity 1:1
 * blit，缓存键不含 view——pan 时壳图停在旧位置。修正：缓存记录烘焙 view，
 * blit 时按 当前view∘烘焙view⁻¹ 的增量仿射绘制。
 * 【2026-11-13 平移露白修复（用户真机反馈：放大后拖动，新露出的区域没渲染）】
 * 上一条修正只解决了"壳图跟不跟手"，**没解决覆盖面**：烘焙画布恰好=视口大小，
 * 平移把这块像素整体挪走后，原来在视口外、现在进入视口的区域没有任何像素 →
 * 露白。修复=**超采样外的 overscan**：烘焙一块比视口更大的区域（按面积预算
 * 放大到 2.5 倍以内），平移在边距内是纯 blit（零成本），越出边距才重烘。
 * 于是"拖着看更大范围"始终有内容，而连续拖动只在跨过边距时付一次重烘。 */
let shellBlitCache: {
  key: string;
  img: HTMLImageElement;
  canvas: HTMLCanvasElement;
  /** 烘焙基准视图（blit 增量变换的真源） */
  bakedView: ViewTransform;
  /** 烘焙画布相对"视口左上角"的额外边距（设备 px；烘焙画布比视口大出的部分
   *  左右/上下各一半）。blit 时它参与平移量，越出覆盖范围即重烘。 */
  padX: number;
  padY: number;
} | null = null;

/** 增量 blit 的重烘容差：|k−1| 超过它即以当前 view 重烘（上下采样 ≤±40%，
 *  视觉无损区间；跨超采样档/画布尺寸变化走 key 失效本来就会重烘）。 */
const SHELL_BLIT_REFRESH_TOL = 0.4;
/** 烘焙画布相对视口的面积倍率上限（overscan）。越大平移越耐拖、单次重烘越贵；
 *  2.5 倍 ≈ 每边多出 ~29% 视口，常见拖动幅度内基本只在缩放时重烘。 */
const SHELL_BAKE_AREA_FACTOR = 2.5;
/** 烘焙画布的绝对像素面积上限（设备 px²）。与 touch-gestures 的
 *  MAX_BACKING_AREA（12M，iOS canvas 上限余量）同量级——烘焙画布是额外一张
 *  离屏 canvas，超限会让整个缓冲不可用，宁可不放大边距也要保住可用性。 */
const SHELL_BAKE_MAX_AREA = 12_000_000;

/**
 * 帧底：壳图缓存 blit + 跨面 pending 高亮。
 * 【2026-11-06 拖拽灵敏度】view/dpr 由 drawFrame 传入：壳图按烘焙时刻的
 * transform（scale·dpr + letterbox offset）预渲染到设备像素画布。
 * 【2026-11-09 pinch-pan】blit 携带 view 增量变换（见上方缓存头注）。
 */
function drawFaces(
  ctx: CanvasRenderingContext2D,
  faces: Record<FaceId, Face>,
  extras: RenderExtras,
  view: ViewTransform,
  dpr: number,
): void {
  const { scale, offsetX, offsetY } = view;
  const cw = ctx.canvas.width;
  const ch = ctx.canvas.height;
  if (roomShellImg !== null && roomShellCfg !== null) {
    const cfg = roomShellCfg;
    const key = `${cfg.src}|${cfg.x},${cfg.y},${cfg.w},${cfg.h}|${cfg.crop !== undefined ? cfg.crop.join(',') : '-'}|${cw}x${ch}`;
    // 增量比 k = 当前 scale / 烘焙 scale：|k−1| 超容差（连续 zoom 漂移）时重烘
    const zoomStale =
      shellBlitCache === null ||
      shellBlitCache.key !== key ||
      shellBlitCache.img !== roomShellImg ||
      Math.abs(view.scale / shellBlitCache.bakedView.scale - 1) > SHELL_BLIT_REFRESH_TOL;
    /* 【2026-11-13】覆盖面检查：当前视口是否仍落在烘焙画布覆盖范围内。
     * blit 变换 p_c = k·p_b + t（见下），烘焙像素范围 [0,bakeW]×[0,bakeH] ⇒
     * 覆盖 [t, t+k·bakeW]；要求 t ≤ 0 且 t+k·bakeW ≥ cw（Y 同）。
     * 越界 = 平移/缩放把视口带出了烘焙好的那块像素 → 必须重烘（否则新露出的
     * 区域没有像素，就是用户看到的"没渲染出来"）。 */
    const coverageStale = (cache: NonNullable<typeof shellBlitCache>): boolean => {
      const baked = cache.bakedView;
      const kk = view.scale / baked.scale;
      const tx = dpr * (view.offsetX + view.scale * shellDragOffset.x - kk * baked.offsetX) - kk * cache.padX;
      const ty = dpr * (view.offsetY + view.scale * shellDragOffset.y - kk * baked.offsetY) - kk * cache.padY;
      return (
        tx > 0.5 || ty > 0.5 ||
        tx + kk * cache.canvas.width < cw - 0.5 ||
        ty + kk * cache.canvas.height < ch - 0.5
      );
    };
    const stale = zoomStale || (shellBlitCache !== null && coverageStale(shellBlitCache));
    if (stale) {
      /* overscan：烘焙画布比视口大（比例受面积预算约束），多出的部分左右/上下
       * 各一半作为可自由平移的边距。绘制时整体平移 +pad，于是烘焙像素 p_b 对应
       * 设计点：p_b = d·s_b·dpr + off_b·dpr + pad。 */
      const ratio = Math.min(
        Math.sqrt(SHELL_BAKE_AREA_FACTOR),
        Math.sqrt(SHELL_BAKE_MAX_AREA / Math.max(1, cw * ch)),
      );
      const bakeW = Math.max(cw, Math.round(cw * Math.max(1, ratio)));
      const bakeH = Math.max(ch, Math.round(ch * Math.max(1, ratio)));
      const padX = Math.round((bakeW - cw) / 2);
      const padY = Math.round((bakeH - ch) / 2);
      const c = document.createElement('canvas');
      c.width = bakeW;
      c.height = bakeH;
      const cx = c.getContext('2d');
      if (cx !== null) {
        cx.setTransform(
          scale * dpr, 0, 0, scale * dpr,
          offsetX * dpr + padX,
          offsetY * dpr + padY,
        );
        drawShellImage(cx);
      }
      shellBlitCache = { key, img: roomShellImg, canvas: c, bakedView: view, padX, padY };
    }
    // 增量 blit：烘焙像素 p_b → 当前画布像素
    //   p_b = d·s_b·dpr + off_b·dpr + pad  ⇒  p_c = k·p_b − k·pad + dpr·(off_c − k·off_b)
    // （pan 时 k=1 → 纯平移；【2026-11-11 背景拖拽】偏移作为设计域平移叠加在
    //  屏幕平移上，不进缓存键。）
    const cache = shellBlitCache;
    if (cache !== null) {
      const baked = cache.bakedView;
      const k = view.scale / baked.scale;
      ctx.save();
      ctx.setTransform(1, 0, 0, 1, 0, 0);
      ctx.transform(
        k,
        0,
        0,
        k,
        dpr * (view.offsetX + view.scale * shellDragOffset.x - k * baked.offsetX) - k * cache.padX,
        dpr * (view.offsetY + view.scale * shellDragOffset.y - k * baked.offsetY) - k * cache.padY,
      );
      ctx.drawImage(cache.canvas, 0, 0);
      ctx.restore();
    }
  }
  // 【2026-11-05 用户裁决】面描边与 A/B/C 标签已删——壳图即视觉，约束面
  // 高亮只在跨面 pending 时出现（下方 pendingFaceId 分支）
  // 跨面 pending：目标面整面半透明预高亮（§5.2）
  if (extras.pendingFaceId !== null) {
    const f = faces[extras.pendingFaceId];
    if (f !== undefined) {
      quadPath(ctx, f.quad);
      ctx.fillStyle = extras.pendingDenied ? COLOR_PREVIEW_BAD : COLOR_PREVIEW_OK;
      ctx.fill();
    }
  }
}

/* ---------------- 物品（E 贴图 + C 组视觉） ---------------- */

/* 货架目录查找器（计划 08 §3 步骤 5：assetOf 从模块 import 改注入）：
 * 目录真源随项目文档在 main 侧（catalog Map，applyProject 时整体重建），
 * 渲染器不持目录——只持 main 注入的查找闭包（读 main 侧 let 变量，热切换
 * 重建 Map 后无需再次通知，下次 drawItem 自然取到新目录）。drawItem 的色块
 * 回落（无素材/贴图未就绪时的兜底填色）与标签来源都经它查。 */
let catalogLookup: (assetId: string) => AssetPreset | undefined = () => undefined;

/** 注入目录查找器（main 工厂初始化时调用一次：setCatalog((id) => catalog.get(id))） */
export function setCatalog(lookup: (assetId: string) => AssetPreset | undefined): void {
  catalogLookup = lookup;
}

/**
 * 物品绘制：形态分流【自由贴纸模式 2026-11-05】——billboard 走 drawItemBillboard
 * （直读 item.x/y/wPx；【K】手势预览 wPx/x/y/rotationDeg 经 bbPreview 透传），
 * decal 保持"四角 path clip + AABB"路径逐位不变。
 * 【2026-11-08 无框交互】选中态不再在物品本体上画任何描边/柔光/角标
 * （用户裁决"不要四周的边框"）——选中指示完全交给四角按钮。
 */
function drawItem(
  ctx: CanvasRenderingContext2D,
  item: Scene['items'][number],
  corners: readonly [Vec2, Vec2, Vec2, Vec2],
  bbPreview?: { wPx: number; x?: number; y?: number; rotationDeg: number } | null,
): void {
  if (item.renderMode === 'billboard') {
    drawItemBillboard(
      ctx,
      item,
      billboardRectOf(
        item,
        bbPreview?.wPx,
        bbPreview?.x !== undefined || bbPreview?.y !== undefined
          ? { x: bbPreview?.x ?? item.x, y: bbPreview?.y ?? item.y }
          : undefined,
      ).rect,
      bbPreview?.rotationDeg,
    );
    return;
  }
  const preset = catalogLookup(item.assetId);
  // 真实 sprite 优先（A2：initSprites 已加载的项目贴图）；未命中/未就绪回落色块
  const sprite = getTexture(item.assetId);

  quadPath(ctx, corners); // 四角 path：clip 与描边共用（引擎投影序 (0,0)(1,0)(1,1)(0,1)）
  ctx.save();
  ctx.clip();
  if (sprite !== null) {
    // A2 真实 sprite：四角 path clip（透视形状）+ drawImage 拉伸适配 quad 包围
    // AABB（UV 包围盒投影后的屏幕 AABB）。保持长宽比不是硬约束——形变由场景
    // UV 尺寸控制，图片只提供纹理内容（UV 尺寸由场景数据决定，拉伸填充即可）。
    const bb = quadBounds(corners);
    ctx.drawImage(sprite, bb.minX, bb.minY, bb.maxX - bb.minX, bb.maxY - bb.minY);
  } else {
    // 回落：preset 色块（贴图未命中/环境不支持 canvas 的防御分支；【波次2】
    // 原程序化纹理中间轨已随参数化拆除——见文件头 A2 段注释）
    ctx.fillStyle = preset?.color ?? '#999999';
    ctx.fill();
  }
  ctx.restore();
}

/**
 * billboard（自由贴纸）物品绘制【2026-11-05 直读位姿真源】：**不做透视 clip**
 * ——sprite/程序化纹理直接 drawImage 到 item.x/y/wPx 算出的显示矩形
 * （着地点=(x, y−liftPx)、宽=wPx、高=宽/aspectPx、左上=着地点−anchor×宽/高，
 * billboardRectOf 与引擎 run.ts 投影分支/hitTestItem 同式——命中/手柄同源）；
 * 描边/选中角标等装饰画在同一屏幕矩形上。
 * 纹理降级与 decal 路径一致（【波次2】收直两级）：真实 sprite → preset 色块。
 *
 * 【K 2026-11-05 旋转+翻转】rotationDeg≠0 或 flipX 时走**变换路径**：
 *   translate(着地点) → rotate(θ)（canvas 顺时针为正，与 hitTestItem 逆变换/
 *   decal R(θ) 同约定）→ scale(-1,1)（镜像），再 drawImage。
 *   图片内锚点像素 (anchorXeff×w, anchorYeff×h) 对齐平移原点（着地点）：
 *   dx = −anchorXeff×w、dy = −anchorYeff×h——该式与翻转与否无关（镜像改变
 *   的是贴图内容朝向与矩形横向跨度，锚点对齐式不变；anchorXeff 已按翻转取
 *   1−anchorX，保证翻转前后着地像素不跳位。推导+浏览器截图双重验证）。
 *   选中态不画本体描边（【2026-11-08 无框交互】按钮即指示）。
 *   rotationDegOverride：rotate 手势预览角（pendingRotation），非手势缺省 undefined。
 *
 * 【2026-11-12 yaw】yawDeg≠0 且有 sprite 时：整图 drawImage 换成 drawYawStrips
 *   条带重投影（等宽框内变形，见 yaw.ts）——检出面分解 plan 的贴纸走侧带/正面
 *   位移场，无 plan 走全局渐变退化场（用户裁决：全贴纸开放，效果用户自选）；
 *   与旋转/翻转正交复合：条带在局部坐标绘制，外层 translate/rotate/scale 不变。
 */
function drawItemBillboard(
  ctx: CanvasRenderingContext2D,
  item: Scene['items'][number] & { renderMode: 'billboard' },
  rect: NonNullable<RenderItemPacket['billboard']>,
  rotationDegOverride?: number,
): void {
  const preset = catalogLookup(item.assetId);
  const sprite = getTexture(item.assetId); // 轨 1：真实 sprite 优先
  const widthPx = rect.widthPx;
  const heightPx = rect.heightPx;
  const rotationDeg = rotationDegOverride ?? item.rotationDeg ?? 0;
  const flipX = item.flipX === true;
  // 【2026-11-12 yaw】伪 3D 视角微调（用户裁决：全贴纸开放，效果好坏用户自选）：
  // 检出面分解 plan 的贴纸走侧带/正面重投影（yawStrips）；无 plan（曲面/平板/
  // 异形）走全局渐变变形退化路径（fallbackStrips）——两条路同产等宽条带表，
  // 引擎/命中/深度零影响（见 yaw.ts 模块头）。
  const yawDeg = item.yawDeg ?? 0;
  const yawStripsOn = yawDeg !== 0 && sprite !== null;

  if (rotationDeg !== 0 || flipX || yawStripsOn) {
    // ---- 变换路径（旋转/翻转/yaw；缺省物品不走此路径，直绘路径逐位不变）----
    const anx = Math.min(Math.max(item.anchorX ?? 0.5, 0), 1);
    const any = Math.min(Math.max(item.anchorY ?? 1, 0), 1);
    const axEff = flipX ? 1 - anx : anx; // 翻转后着地像素 = (1−anchorX, anchorY)
    const dx = -axEff * widthPx; // 锚点像素对齐平移原点（着地点）
    const dy = -any * heightPx;
    ctx.save();
    ctx.translate(rect.anchorScreen.x, rect.anchorScreen.y);
    if (rotationDeg !== 0) ctx.rotate((rotationDeg * Math.PI) / 180);
    if (flipX) ctx.scale(-1, 1);
    if (sprite !== null) {
      if (yawStripsOn) {
        const plan = getYawPlan(item.assetId);
        const strips = plan !== null
          ? yawStrips(plan, yawDeg)
          : fallbackStrips(sprite.width, yawDeg);
        drawYawStrips(ctx, sprite, strips, dx, dy, widthPx, heightPx);
      } else {
        ctx.drawImage(sprite, dx, dy, widthPx, heightPx);
      }
    } else {
      ctx.fillStyle = preset?.color ?? '#999999';
      ctx.fillRect(dx, dy, widthPx, heightPx);
    }
    ctx.restore();
    return;
  }

  // ---- 缺省直绘路径（rotation=0 且未翻转：与旧实现逐位一致）----
  // 屏幕矩形（位姿真源直读，不再经 packet 契约字段换算）：
  const { x, y } = {
    x: rect.topLeftScreen.x,
    y: rect.topLeftScreen.y,
  };

  if (sprite !== null) {
    // 轨 1：真实图直绘显示矩形——宽高已按 aspectPx 保持图片比例，drawImage
    // 整图拉伸无透视变形（billboard 的核心语义）
    ctx.drawImage(sprite, x, y, widthPx, heightPx);
  } else {
    // 轨 2：preset 色块矩形（防御分支；【波次2】原程序化纹理轨已拆除）
    ctx.fillStyle = preset?.color ?? '#999999';
    ctx.fillRect(x, y, widthPx, heightPx);
  }
  // 选中态不画本体描边（【2026-11-08 无框交互】用户裁决"不要四周的边框"）
}

/**
 * yaw 条带重投影绘制（drawItemBillboard 变换路径 + export.paintItemSource
 * 共用，【2026-11-12】——屏幕与导出贴纸同一渲染的纪律落点）：
 * 条带表（yawStrips 面分解场 / fallbackStrips 全局渐变场同构）逐条 drawImage
 * （条带内线性仿射，9 参重载）。坐标系：条带 src/dst 域 = 裁后 canvas 内容
 * 坐标（contentW === sprite.width，trimSprite 保证），dst 域 [0, contentW) 等宽
 * → 显示宽线性映射 scale = widthPx/contentW；全高直绘（yaw 只影响水平）。
 */
export function drawYawStrips(
  ctx: CanvasRenderingContext2D,
  sprite: HTMLImageElement | HTMLCanvasElement,
  strips: readonly YawStrip[],
  baseX: number,
  baseY: number,
  widthPx: number,
  heightPx: number,
): void {
  const contentW = strips.length > 0 ? strips[strips.length - 1].dstX + strips[strips.length - 1].dstW : sprite.width;
  const scale = widthPx / Math.max(1e-6, contentW);
  const srcH = sprite.height;
  /* ±20° 放宽配套：高质量插值（Chromium 下为双三次级），拉伸区细节/描边
   * 保真度显著优于默认双线性（真浏览器三变体盲检 V2 最优）。save/restore
   * 包住——不渗漏影响同帧其他绘制。 */
  ctx.save();
  ctx.imageSmoothingQuality = 'high';
  /* 抗接缝（2026-11-12 用户实测反馈"变换后有条纹"）：相邻条带各自独立
   * drawImage 采样，边界处各留半像素采样空隙——显示放大（scale>1）后成为
   * 可见竖纹（29 带全图性）。标准修法=半像素重叠：每带 src 向两侧各外扩
   * 0.5 源像素（等比扩 dst），后画覆盖前画——边界两侧采样连续，纹消除。
   * 数学契约不变：yaw.ts 条带表的"无缝无重叠"是位移场性质，本处是绘制级
   * 抗锯齿扩展（±0.5px 对整体几何无可感知影响）。 */
  const OVERLAP_PX = 0.75; // ±20° 放宽配套：重叠加大进一步盖住边界错位（盲检定标）
  for (const s of strips) {
    const srcX0 = Math.max(0, s.srcX - OVERLAP_PX);
    const srcX1 = Math.min(sprite.width, s.srcX + s.srcW + OVERLAP_PX);
    if (srcX1 - srcX0 <= 0) continue;
    const ratio = s.dstW / Math.max(1e-6, s.srcW); // 该带水平缩放（等比外扩）
    const dstX0 = s.dstX - (s.srcX - srcX0) * ratio;
    const dstW = (srcX1 - srcX0) * ratio;
    ctx.drawImage(
      sprite,
      srcX0, 0, srcX1 - srcX0, srcH,
      baseX + dstX0 * scale, baseY, dstW * scale, heightPx,
    );
  }
  ctx.restore();
}

/** quad 轴对齐包围盒（drawImage 适配用；纯渲染几何，非位姿计算） */
function quadBounds(corners: readonly Vec2[]): { minX: number; minY: number; maxX: number; maxY: number } {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const p of corners) {
    if (p.x < minX) minX = p.x;
    if (p.y < minY) minY = p.y;
    if (p.x > maxX) maxX = p.x;
    if (p.y > maxY) maxY = p.y;
  }
  return { minX, minY, maxX, maxY };
}

/* ---------------- A：真实参考线（RenderPacket.guides） ---------------- */

/**
 * 参考线渲染（任务书 A）：样式按 kind 分流（align/static/grid），
 * 线段 p1→p2 原样画；旁标小字 kind（取线段中点偏上，static 线不加字防噪——
 * 面边/交线/格线是常驻高频线，每条都标会糊屏；align 是拖拽瞬时反馈，
 * 标字有信息量）。
 * 性能：guides 通常 ≤6 条（§4.4 两遍法第二遍产物），直接逐条画无压力。
 */
function drawGuides(ctx: CanvasRenderingContext2D, guides: readonly GuideLine[]): void {
  ctx.save();
  ctx.textAlign = 'center';
  ctx.textBaseline = 'bottom';
  ctx.font = '10px system-ui';
  for (const g of guides) {
    const st = GUIDE_STYLE[g.kind];
    ctx.strokeStyle = st.color;
    ctx.lineWidth = st.width;
    ctx.setLineDash([...st.dash]);
    ctx.beginPath();
    ctx.moveTo(g.p1.x, g.p1.y);
    ctx.lineTo(g.p2.x, g.p2.y);
    ctx.stroke();
    if (g.kind !== 'static') {
      // 旁标：线段中点上方小字（kind 名 + axis，如 "align·x"/"slot·x"；static/grid
      // 不加字——常驻线/格线是高频线，每条都标会糊屏）
      const mx = (g.p1.x + g.p2.x) / 2;
      const my = (g.p1.y + g.p2.y) / 2;
      ctx.fillStyle = st.color;
      ctx.fillText(`${g.kind}·${g.axis}`, mx, my - 3);
    }
  }
  ctx.setLineDash([]);
  ctx.restore();
}

/* ---------------- 其余高亮（clamp-edge / face-preview） ---------------- */

function drawHighlights(
  ctx: CanvasRenderingContext2D,
  faces: Record<FaceId, Face>,
  highlights: readonly HighlightKind[],
  extras: RenderExtras,
): void {
  for (const h of highlights) {
    if (h.type === 'clamp-edge') {
      // 橙色：沿边滑动指示——高亮物品所在面四边（保留原语义；碰撞已不再借用）
      const f = faces[h.faceId];
      if (f === undefined) continue;
      quadPath(ctx, f.quad);
      ctx.strokeStyle = COLOR_CLAMP;
      ctx.lineWidth = 3;
      ctx.stroke();
    } else if (h.type === 'face-preview') {
      const f = faces[h.faceId];
      if (f === undefined) continue;
      quadPath(ctx, f.quad);
      ctx.fillStyle = COLOR_PREVIEW_OK;
      ctx.fill();
    }
    // 吸附的几何全部由 guides 呈现（'snap' 高亮变体已随刀4 精简删除；collision
    // 变体已随刀2 精简删除；slot-preview 已随盛放拆除退役——引擎不再发射）
  }
  if (extras.pendingFaceId !== null && extras.pendingDenied) {
    const f = faces[extras.pendingFaceId];
    if (f !== undefined) {
      quadPath(ctx, f.quad);
      ctx.strokeStyle = 'rgba(200,200,200,0.6)';
      ctx.lineWidth = 2;
      ctx.setLineDash([4, 4]);
      ctx.stroke();
      ctx.setLineDash([]);
    }
  }
}

/* ---------------- E1/V1：背景网格预览（任务书 B 加分项） ---------------- */

/* ---------------- 任务书 A 重做【2026-11-08 无框交互】：四角按钮 ----------------
 * 选中=屏幕 AABB 四角外挂按钮（物品本体零描边——白框/8 resize 手柄/旋转柄/
 * 柔光整机退役）；单选目标物在屏幕 AABB
 * 四角外挂 4 个圆钮（四角对齐，用户定稿）：
 *  - 下排两条「箭头腿」↙↘：抓任一条**水平外拉=等比放大、内推=缩小**（缩放映射
 *    原点=AABB 中心 x，会话常量在壳 centerScale 冻结——腿位与映射同源不漂移）；
 *  - 上排 ↶↷（undo/redo 造型，用户点名）：步进旋转 ±15°，按住连转（壳侧计时器）。
 * 位置全部屏幕域（不随物品旋转），贴画布边自动 clamp；上排放不下（贴纸顶边）
 * 整体挪到腿行下方。命中判定在壳（beginOverlayActionIfHit）用同一
 * overlayButtonsOf —— 两端同源（旧 HANDLE_HIT 约定的接班人）。 */

/** 按钮视觉半径（设计 px，直径 36——旧 8px 手柄的触屏友好版） */
const OVERLAY_BTN_R = 18;
/** 命中半径（视觉放宽 6px 抓取容错；导出给壳做同源判定） */
export const OVERLAY_HIT_R = 24;
/** 按钮与物品 AABB 的间距 / 画布边缘最小余量（设计 px） */
const OVERLAY_GAP = 6;
const OVERLAY_MARGIN = 4;


/** 四角按钮（屏幕域）：kind 决定图标与壳侧行为（scale=腿拉伸缩放，rot=步进旋转） */
export interface OverlayButton {
  readonly kind: 'scale-l' | 'scale-r' | 'rot-ccw' | 'rot-cw';
  readonly c: Vec2;
}

export interface OverlayLayout {
  readonly buttons: readonly OverlayButton[];
  /** AABB 中心 x（缩放映射原点——壳 beginCenterScaleGesture 冻结进会话） */
  readonly bbCenterX: number;
}

/**
 * 四角按钮点位（纯渲染几何；壳命中同源消费）：
 *  - 以四角屏幕包围盒（AABB）中心 x 为准，左右两列 = 中心 ± max(半宽+间距,
 *    半径+间距)（小贴纸双腿不叠的最小开档）；行 = AABB 底/顶边外推 GAP+半径；
 *  - 全部按钮 clamp 进画布设计域（【2026-11-10 画布参数化】当前文档画布
 *    designCanvas()）；顶行被画布顶压住会叠到物品时（贴纸顶边）整体挪到腿行
 *    下方——与定稿小样同一规则。
 */
export function overlayButtonsOf(corners: readonly [Vec2, Vec2, Vec2, Vec2]): OverlayLayout {
  const cv = designCanvas();
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const q of corners) {
    if (q.x < minX) minX = q.x;
    if (q.y < minY) minY = q.y;
    if (q.x > maxX) maxX = q.x;
    if (q.y > maxY) maxY = q.y;
  }
  const bbCenterX = (minX + maxX) / 2;
  const half = Math.max((maxX - minX) / 2 + OVERLAY_GAP, OVERLAY_BTN_R + OVERLAY_GAP);
  const clampX = (x: number): number =>
    Math.min(Math.max(x, OVERLAY_MARGIN + OVERLAY_BTN_R), cv.width - OVERLAY_MARGIN - OVERLAY_BTN_R);
  const clampY = (y: number): number =>
    Math.min(Math.max(y, OVERLAY_MARGIN + OVERLAY_BTN_R), cv.height - OVERLAY_MARGIN - OVERLAY_BTN_R);
  const lx = clampX(bbCenterX - half);
  const rx = clampX(bbCenterX + half);
  const legY = clampY(maxY + OVERLAY_GAP + OVERLAY_BTN_R);
  let rotY = clampY(minY - OVERLAY_GAP - OVERLAY_BTN_R);
  if (rotY + OVERLAY_BTN_R > minY - 2) {
    // 画布顶放不下：挪到腿行下方（腿行圆心 +2R，行间 GAP）
    rotY = clampY(maxY + OVERLAY_GAP * 2 + OVERLAY_BTN_R * 3);
  }
  const buttons: readonly OverlayButton[] = [
    { kind: 'scale-l', c: { x: lx, y: legY } },
    { kind: 'scale-r', c: { x: rx, y: legY } },
    { kind: 'rot-ccw', c: { x: lx, y: rotY } },
    { kind: 'rot-cw', c: { x: rx, y: rotY } },
  ];
  return { buttons, bbCenterX };
}

/** 取当前按钮目标物的四角屏幕坐标（预览手势中用预览四角——按钮跟手不跳变）。
 *  billboard（自由贴纸）：【2026-11-06 缩放跟手】统一走 billboardRotatedCorners
 *  （显示矩形绕着地点 R(θ) 后的四角——旋转态 resize 手柄贴合旋转贴图本体；
 *  手势预览透传 pending wPx/着地点/角度），与引擎投影/hitTest 同源 */
function handleCorners(
  packet: RenderPacket,
  byId: ReadonlyMap<string, Scene['items'][number]>,
  faces: Record<FaceId, Face>,
  extras: RenderExtras,
): readonly [Vec2, Vec2, Vec2, Vec2] | null {
  const id = extras.handleTargetId;
  if (id === null) return null;
  const item = byId.get(id);
  if (item === undefined) return null;
  if (extras.gesturePreview !== null && extras.gesturePreview.itemId === id) {
    if (extras.gesturePreview.kind === 'billboard' && item.renderMode === 'billboard') {
      // billboard resize/rotate 手势预览——旋转后显示矩形四角（含 pending wPx/着地点）
      const gp = extras.gesturePreview;
      return billboardRotatedCorners(
        item,
        gp.wPx,
        gp.rotationDeg,
        gp.x !== undefined || gp.y !== undefined ? { x: gp.x ?? item.x, y: gp.y ?? item.y } : undefined,
      );
    }
    if (extras.gesturePreview.kind === 'decal') {
      const c = previewCorners(item as DecalItem, extras.gesturePreview, faces);
      if (c.length !== 4) return null;
      return c;
    }
  }
  if (item.renderMode === 'billboard') {
    // 静态（非手势）：旋转态四角贴合贴图本体（未旋转时 billboardRotatedCorners
    // 返回 base 矩形，与 packet cornersScreen 逐位同式）
    return billboardRotatedCorners(item);
  }
  const rp = packet.items.find((r) => r.itemId === id);
  return rp?.cornersScreen ?? null;
}

/**
 * 四角按钮摆位（【2026-11-08 无框交互 v3】：供 DOM 覆盖层 overlay-buttons.ts
 * 每帧取用——canvas 不再绘制按钮）。handleCorners 出四角（含手势预览四角，
 * 缩放中按钮跟手不跳变），overlayButtonsOf 出点位；null=无目标（层隐藏）。
 */
export function overlayLayoutOf(
  packet: RenderPacket,
  scene: Scene,
  faces: Record<FaceId, Face>,
  extras: RenderExtras,
): OverlayLayout | null {
  if (extras.handleTargetId === null) return null;
  const byId = new Map(scene.items.map((it) => [it.id, it] as const));
  const corners = handleCorners(packet, byId, faces, extras);
  if (corners === null) return null;
  return overlayButtonsOf(corners);
}

/**
 * 【2026-11-09 P1 浮动工具条】目标物四角屏幕坐标的只读导出（handleCorners
 * 原为本文件私有；此处仅加导出、零改既有逻辑）：含手势预览透传（与
 * overlayLayoutOf 同源几何，缩放/旋转手势中工具条跟手不跳变）。壳侧
 * overlay-actions 按"四角屏幕 AABB 顶边中点"摆横排工具条。
 */
export function handleCornersOf(
  packet: RenderPacket,
  scene: Scene,
  faces: Record<FaceId, Face>,
  extras: RenderExtras,
): readonly [Vec2, Vec2, Vec2, Vec2] | null {
  if (extras.handleTargetId === null) return null;
  const byId = new Map(scene.items.map((it) => [it.id, it] as const));
  return handleCorners(packet, byId, faces, extras);
}

/* ---------------- 共享几何小工具（渲染与壳命中两端同源） ---------------- */

/**
 * billboard 显示矩形**绕着地点旋转后**的四角（屏幕域，渲染几何）：
 * 基础矩形 = billboardRectOf（[tl,tr,br,bl] 序），rotationDeg>0 时把每角绕
 * 着地点 (x, y−liftPx) 做 canvas 同约定旋转（T(θ)·d = (dx·c − dy·s, dx·s + dy·c)，
 * 屏幕系顺时针为正，与 drawItemBillboard 变换路径/hitTestItem 逆变换一致）。
 * rotDegOverride：rotate 手势预览角（pendingRotation），缺省读物品真源角。
 * 消费方：handleCorners（四角按钮/缩放预览几何）+ 壳侧命中判定（同一函数保证两端一致）。
 */
export function billboardRotatedCorners(
  item: Scene['items'][number] & { renderMode: 'billboard' },
  wPxOverride?: number,
  rotDegOverride?: number,
  ptOverride?: { x: number; y: number },
): readonly [Vec2, Vec2, Vec2, Vec2] {
  const base = billboardRectOf(item, wPxOverride, ptOverride).corners;
  const rot = rotDegOverride ?? item.rotationDeg ?? 0;
  if (rot === 0) return base;
  const rect = billboardRectOf(item, wPxOverride, ptOverride).rect;
  const rad = (rot * Math.PI) / 180;
  const c = Math.cos(rad);
  const s = Math.sin(rad);
  const px = rect.anchorScreen.x;
  const py = rect.anchorScreen.y;
  return base.map((q): Vec2 => {
    const dx = q.x - px;
    const dy = q.y - py;
    return { x: px + dx * c - dy * s, y: py + dx * s + dy * c };
  }) as unknown as readonly [Vec2, Vec2, Vec2, Vec2];
}

function quadPath(ctx: CanvasRenderingContext2D, quad: readonly Vec2[]): void {
  ctx.beginPath();
  ctx.moveTo(quad[0]!.x, quad[0]!.y);
  for (let i = 1; i < quad.length; i++) ctx.lineTo(quad[i]!.x, quad[i]!.y);
  ctx.closePath();
}

function quadCenter(quad: readonly Vec2[]): Vec2 {
  return {
    x: (quad[0]!.x + quad[1]!.x + quad[2]!.x + quad[3]!.x) / 4,
    y: (quad[0]!.y + quad[1]!.y + quad[2]!.y + quad[3]!.y) / 4,
  };
}
