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
import { getTexture } from './textures';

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
 *  设计画布 = 当前文档画布 designCanvas()，normalizeProject 注入随文档切换） */
export function computeView(cw: number, ch: number): ViewTransform {
  const cv = designCanvas();
  const scale = Math.min(cw / cv.width, ch / cv.height);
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

/** 视口 pan 钳制（【2026-11-11 触摸批】放大背景被"容器切断"修复）。
 *
 * 机制（docs/editor-touch-load-audit-2026-11-11.md §三）：canvas 位图矩形即硬
 * 裁切边界（架构铁律——元素 CSS 尺寸恒 fit，zoom 只改 setTransform），重标定后
 * zoom=1 房间恰好铺满画布 ⇒ 任何 zoom>1 或 pan≠0 的越界部分被位图边缘裁掉，
 * 用户感知为"图片被四周容器切断"；且 pan 此前完全不钳制、视口态跨手势残留，
 * 故"有时切有时不切"。
 *
 * 修复语义：钳 pan 使**内容矩形（设计画布 × 合成 scale）始终覆盖视口**——
 * 内容 ≥ 视口时内容左/上缘钳在 [viewport−content, 0]（盖满即永不被裁）；
 * 内容 < 视口（zoom<1 缩小档）时居中。纯函数，wheel/pinch/panDrag 三条输入
 * 路径经 main.applyViewport 单点生效（zoom-to-cursor 在画布边缘自然退化为
 * "内容顶住边"——标准行为）。 */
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
  let px: number;
  let py: number;
  if (w >= cw) {
    const left = base.offsetX + panX; // 内容左缘的元素内 CSS 坐标
    px = Math.min(0, Math.max(cw - w, left)) - base.offsetX;
  } else {
    px = (cw - w) / 2 - base.offsetX; // 内容窄于视口：居中（两侧留白对称）
  }
  if (h >= ch) {
    const top = base.offsetY + panY;
    py = Math.min(0, Math.max(ch - h, top)) - base.offsetY;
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
 *  注入。null 期间 drawShell 空守卫不画壳（透明底），绝不回落写死背景）。 */
let roomShellCfg: Readonly<{ src: string; x: number; y: number; w: number; h: number; crop?: readonly [number, number, number, number] }> | null = null;
export function ensureRoomShell(): void {
  if (roomShellCfg === null || roomShellLoaded || roomShellFailed) return;
  const img = new Image();
  img.onload = () => {
    roomShellImg = img;
    roomShellLoaded = true;
    /* 【2026-11-06 视觉走查 WARN 修复】渲染是事件驱动的：壳图晚于首帧就绪时，
     * 若此后无任何输入事件，画布停在"家具悬空在空白底"——广播一次 resize 让
     * 壳的 resize()→renderFrame() 把带壳帧补画出来（重算 letterbox 无副作用）。 */
    window.dispatchEvent(new Event('resize'));
  };
  img.onerror = () => {
    roomShellFailed = true;
    console.warn(`[editor] 背景壳图加载失败（透明底渲染/导出背景为空）: ${roomShellCfg?.src ?? '(无配置)'}`);
  };
  img.src = roomShellCfg.src;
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
 */
export function roomShellReady(): Promise<void> {
  if (roomShellImg !== null || roomShellFailed) return Promise.resolve();
  ensureRoomShell(); // 幂等：未启动则启动加载
  return new Promise<void>((resolve) => {
    const t0 = Date.now();
    const tick = (): void => {
      if (roomShellImg !== null || roomShellFailed || Date.now() - t0 >= ROOM_SHELL_READY_TIMEOUT_MS) {
        resolve();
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
    const [sx, sy, sw, sh] = cfg.crop;
    // 【2026-11-05 用户定稿】高度贴合：等比缩放使房间内容**上下边贴满画布**
    // （全屋完整可见），水平居中、两侧留纸色空白；等比、不变形。
    const k = cfg.h / sh;
    const dw = sw * k, dh = sh * k;
    const dx = cfg.x + (cfg.w - dw) / 2;
    const dy = cfg.y;
    ctx.drawImage(roomShellImg, sx, sy, sw, sh, dx, dy, dw, dh);
  } else {
    ctx.drawImage(roomShellImg, cfg.x, cfg.y, cfg.w, cfg.h);
  }
}

/* ---------------- 壳图设备像素缓存（2026-11-06 拖拽灵敏度专项） ----------------
 * 每帧对大壳图 PNG 做 crop+缩放 drawImage 是全量重绘的最大单帧成本；预渲染到
 * 离屏画布（= 主画布 backing 尺寸）后每帧只做一次设备像素 blit。缓存键 =
 * 壳配置 + backing 尺寸 + 壳图引用（setRoomShell 换图后引用变化自然失效）。
 * 【2026-11-09 pinch-pan 修正】原实现按"烘焙时刻 view"预烘 + identity 1:1
 * blit，缓存键不含 view——pan/超采样档内 zoom 时壳图停在旧位置（物品动、
 * 房间静止）。修正：缓存记录烘焙 view，blit 时按 当前view∘烘焙view⁻¹ 的
 * 增量仿射（纯 scale+translate）绘制——pan（k=1）为像素完美平移零成本，
 * 档内 zoom 为从烘焙分辨率的上/下采样；k 偏离 1 超容差才重烘刷新基准。 */
let shellBlitCache: {
  key: string;
  img: HTMLImageElement;
  canvas: HTMLCanvasElement;
  /** 烘焙基准视图（blit 增量变换的真源） */
  bakedView: ViewTransform;
} | null = null;

/** 增量 blit 的重烘容差：|k−1| 超过它即以当前 view 重烘（上下采样 ≤±40%，
 *  视觉无损区间；跨超采样档/backing 变化走 key 失效本来就会重烘）。 */
const SHELL_BLIT_REFRESH_TOL = 0.4;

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
    const stale =
      shellBlitCache === null ||
      shellBlitCache.key !== key ||
      shellBlitCache.img !== roomShellImg ||
      Math.abs(view.scale / shellBlitCache.bakedView.scale - 1) > SHELL_BLIT_REFRESH_TOL;
    if (stale) {
      const c = document.createElement('canvas');
      c.width = cw;
      c.height = ch;
      const cx = c.getContext('2d');
      if (cx !== null) {
        cx.setTransform(scale * dpr, 0, 0, scale * dpr, offsetX * dpr, offsetY * dpr);
        drawShellImage(cx);
      }
      shellBlitCache = { key, img: roomShellImg, canvas: c, bakedView: view };
    }
    // 增量 blit：烘焙画布像素 p_b → 当前画布像素 = p_b·k + dpr·(off − k·bakedOff)
    // （pan 时 k=1 → 纯平移；推导见缓存头注）；【2026-11-11 背景拖拽】偏移作为
    // 设计域平移叠加在屏幕平移上（view.scale·offset·dpr），不进缓存键。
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
        dpr * (view.offsetX + view.scale * shellDragOffset.x - k * baked.offsetX),
        dpr * (view.offsetY + view.scale * shellDragOffset.y - k * baked.offsetY),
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

  if (rotationDeg !== 0 || flipX) {
    // ---- 变换路径（旋转/翻转；缺省物品不走此路径，直绘路径逐位不变）----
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
      ctx.drawImage(sprite, dx, dy, widthPx, heightPx);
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
