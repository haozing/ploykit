/**
 * billboard 贴纸 yaw（伪 3D 视角）微调：面分解 + 1D 平滑位移场 + 条带仿射重投影。
 *
 * 背景（2026-11-12 调研 + PoC .runtime/pose-probe/）：等距描边厚涂贴纸是"伪 3D"
 * ——角度画在像素里。可纯算法微调的根据：箱体/挤出体家具的"正面=平面贴图 +
 * 侧板带=平面贴图"，平面贴图的视角变换是精确仿射数学（正交轴测下无透视项）。
 * PoC（分块刚体重投影）视觉盲检通过，唯一扣分项 = 两块交界处的拼缝淡线。
 *
 * 本模块 = PoC 的消拼缝升级（MLS 刚性变形在"垂直恒定"约束下的退化形态）：
 *  - analyzeYawPlan：加载期一次性面分解——alpha 轮廓竖直度 + 内部描边暗线的
 *    垂直平均梯度峰，检出侧板带（宽 6..26px）；置信不足返回 null（曲面物防
 *    穿帮的第一道闸——沙发圆弧扶手不会竖直轮廓 + 窄暗线同时满足）。
 *  - 位移场：源列 x → 水平缩放 g(x)——侧带区 sin(θ0+δ)/sinθ0、正面区 cos 补差
 *    （等宽约束：总宽恒等于内容宽 ⇒ 引擎投影/命中/按钮定位全部零改动），
 *    seam 两侧 ±SEAM_SMOOTH px 余弦过渡（拼缝在此消除——非均匀变形藏在交界
 *    描边线里，视觉不敏感）。垂直方向恒等（yaw 只影响水平）。
 *  - yawStrips：位移场离散成 ~8px 条带表，renderer 逐条带 drawImage（每帧
 *    ~20-45 次，Canvas2D 无压力）；dst 坐标严格递增无缝隙无重叠（单测性质）。
 *
 * 纪律：纯函数模块（仿 touch-sizing.ts）——不 import DOM/引擎/渲染任何东西，
 * 输入 ImageData 级原始数据，输出可序列化几何参数。渲染消费在 renderer.ts
 * drawItemBillboard，分析调度在 textures.ts ensureSprite（与 trimSprite 同处，
 * 零额外 getImageData）。theta0 取屏幕空间固定值 25°（PoC 同款参数化——不反解
 * 物理视角，等距风格的侧带宽/正面宽比已隐含视角，位移场只需方向感）。
 */

/** 原视角侧转角假定（rad）。位移场公式的屏幕空间参数（PoC 校准值）。 */
const THETA0 = (25 * Math.PI) / 180;

/** 侧板带可信宽度窗（内容 px）：窄于 = 噪声边，宽于 = 大概率曲面/非侧板。 */
const SIDE_MIN_PX = 6;
const SIDE_MAX_PX = 26;

/** seam 两侧过渡半宽（内容 px）：缩放系数在此窗内余弦插值。 */
const SEAM_SMOOTH_PX = 14;

/** |yawDeg| 上限（度）——超出按 ±20 生效（2026-11-12 用户裁决放宽；配合条带
 *  加密+高质量插值把 1.9x 侧带拉伸的伪影压回可接受区——真浏览器盲检通过。
 *  再往上第四面无像素，纯算法不可达）。 */
export const YAW_LIMIT_DEG = 20;

/** 条带目标宽度（内容 px）；实际条带数 = clamp(round(contentW / 4), 16, 96)。
 *  【±20° 放宽配套 2026-11-12】8px→4px：条带边界伪影幅度减半（真浏览器
 *  盲检：8px 在 ±20° 出现波浪轮廓/白缝鬼影，4px+highQ 基本消失）。 */
const STRIP_TARGET_PX = 4;

/** 面分解结果（内容像素坐标 = trimSprite 裁后 canvas 坐标；可序列化纯数据）。 */
export interface YawPlan {
  readonly contentW: number;
  readonly contentH: number;
  /** 侧板带在左（true）或在右（false）。 */
  readonly sideOnLeft: boolean;
  /** 侧板带外缘（内容 x；= 左侧时 0 附近/右侧时 contentW 附近——竖直轮廓众数）。 */
  readonly edgeX: number;
  /** 侧板带内缘 = 正面开始（内部描边暗线列）。 */
  readonly seamX: number;
}

/* ==================== 面分解（加载期一次） ==================== */

/** 像素亮度（Rec.601；面分解只做相对比较，精度无关紧要）。 */
function lumAt(data: Uint8ClampedArray, w: number, x: number, y: number): number {
  const i = (y * w + x) * 4;
  return 0.299 * data[i] + 0.587 * data[i + 1] + 0.114 * data[i + 2];
}

/**
 * 竖直轮廓众数：主体带（y ∈ [0.18H, 0.88H]，避拱顶/底档弧形区）内每行该侧
 * 首个不透明列号的众数 + 竖直度分（与众数偏差 ≤2px 的行占比）。
 * 返回 null = 该侧无稳定竖直轮廓（曲面/异形）。
 */
function verticalEdge(
  rowFirst: Int32Array<ArrayBuffer>,
  y0: number,
  y1: number,
): { x: number; straightness: number } | null {
  const counts = new Map<number, number>();
  let rows = 0;
  for (let y = y0; y < y1; y++) {
    const v = rowFirst[y];
    if (v < 0) continue;
    rows++;
    counts.set(v, (counts.get(v) ?? 0) + 1);
  }
  if (rows < 8) return null; // 主体带几乎无前景（超细长物）——不可信
  let x = -1;
  let best = 0;
  for (const [k, c] of counts) {
    if (c > best) {
      best = c;
      x = k;
    }
  }
  let near = 0;
  for (let y = y0; y < y1; y++) {
    const v = rowFirst[y];
    if (v >= 0 && Math.abs(v - x) <= 2) near++;
  }
  return { x, straightness: near / rows };
}

/**
 * 面分解主入口（纯函数）：输入整幅 ImageData + 内容 bbox（trimSprite 的扫描
 * 结果坐标系），检出侧板带或返回 null（无 plan = 该贴纸 yaw 不生效）。
 *
 * 检测式（两条件同时满足才置信，防曲面误判）：
 *  1) 该侧外缘竖直：竖直度 ≥ 0.8（主体带内 80% 行的轮廓列贴着众数）；
 *  2) 内部描边暗线：外缘向内 [SIDE_MIN_PX, SIDE_MAX_PX] 窗内存在"垂直平均
 *     水平梯度"峰值列（描边 = 暗线，梯度远强于木纹/花纹噪声），且峰值 ≥ 邻域
 *     均值 × 2（显著性——花毯条纹不会只剩单峰）。
 */
export function analyzeYawPlan(
  img: { readonly data: Uint8ClampedArray; readonly width: number; readonly height: number },
  bbox: { x0: number; y0: number; x1: number; y1: number }, // 含端点
): YawPlan | null {
  const { data, width: iw } = img;
  const contentW = bbox.x1 - bbox.x0 + 1;
  const contentH = bbox.y1 - bbox.y0 + 1;
  if (contentW < 48 || contentH < 48) return null; // 太小：侧带占比失真，不值得

  const yLo = bbox.y0 + Math.floor(contentH * 0.18);
  const yHi = bbox.y0 + Math.floor(contentH * 0.88);
  // 主体带内每行首个/末个不透明列（-1 = 该行无前景）。一次扫描。
  // 杂散防御：要求连续 3px 不透明段才算前景——AI 生图轮廓外围常散布孤立
  // 毛边像素（实测 gen 系列每行 1-2 个），不设连续性会把 rowFirst 劫持到
  // 杂点上、竖直度直方图被摊薄（.runtime/pose-probe/debug-plan.mjs 实证）。
  const SOLID_RUN = 3;
  const rowLeft = new Int32Array(contentH).fill(-1);
  const rowRight = new Int32Array(contentH).fill(-1);
  const runStart = new Int32Array(contentH); // 当前行不透明连段起点（左扫复用）
  for (let y = yLo; y < yHi; y++) {
    const base = y * iw;
    let run = 0;
    for (let x = bbox.x0; x <= bbox.x1 + 1; x++) {
      const solid = x <= bbox.x1 && data[(base + x) * 4 + 3] > 128;
      if (solid) {
        if (run === 0) runStart[y - bbox.y0] = x;
        run++;
        if (run >= SOLID_RUN && rowLeft[y - bbox.y0] < 0) {
          rowLeft[y - bbox.y0] = runStart[y - bbox.y0];
        }
      } else {
        run = 0;
      }
    }
    // 右扫：从右端找连续段（首次达标即右缘，防更左的段覆盖）
    run = 0;
    for (let x = bbox.x1; x >= bbox.x0 - 1; x--) {
      const solid = x >= bbox.x0 && data[(base + x) * 4 + 3] > 128;
      if (solid) {
        run++;
        if (run >= SOLID_RUN && rowRight[y - bbox.y0] < 0) {
          rowRight[y - bbox.y0] = x;
          break;
        }
      } else {
        run = 0;
      }
    }
  }

  let best: YawPlan | null = null;
  let bestScore = 0;
  for (const sideOnLeft of [true, false]) {
    const edge = verticalEdge(sideOnLeft ? rowLeft : rowRight, yLo - bbox.y0, yHi - bbox.y0);
    if (!edge || edge.straightness < 0.8) continue;
    const edgeAbs = edge.x; // 整图坐标（bbox 已并入 row 扫描）
    // 候选窗：外缘向内 SIDE_MIN..SIDE_MAX px 的列；每列算"垂直平均 |Δlum|"
    const cLo = sideOnLeft ? edgeAbs + SIDE_MIN_PX : edgeAbs - SIDE_MAX_PX;
    const cHi = sideOnLeft ? edgeAbs + SIDE_MAX_PX : edgeAbs - SIDE_MIN_PX;
    const cols: { c: number; score: number }[] = [];
    for (let c = cLo; c <= cHi; c++) {
      let sum = 0;
      let n = 0;
      for (let y = yLo; y < yHi; y++) {
        if (rowLeft[y - bbox.y0] < 0) continue;
        sum += Math.abs(lumAt(data, iw, c, y) - lumAt(data, iw, c + (sideOnLeft ? 1 : -1), y));
        n++;
      }
      if (n > 0) cols.push({ c, score: sum / n });
    }
    if (cols.length < 4) continue;
    cols.sort((a, b) => b.score - a.score);
    const peak = cols[0];
    const rest = cols.slice(1).reduce((s, v) => s + v.score, 0) / (cols.length - 1);
    if (peak.score < 8 || peak.score < rest * 2) continue; // 无显著暗线
    const seamAbs = peak.c;
    const sideW = Math.abs(seamAbs - edgeAbs);
    if (sideW < SIDE_MIN_PX || sideW > SIDE_MAX_PX) continue;
    // 评分 = 暗线显著性 × 竖直度；两侧都过检时取更显著者（物体一般只露一侧）
    const score = (peak.score / (rest + 1e-6)) * edge.straightness;
    if (score > bestScore) {
      bestScore = score;
      best = {
        contentW,
        contentH,
        sideOnLeft,
        edgeX: edgeAbs - bbox.x0,
        seamX: seamAbs - bbox.x0,
      };
    }
  }
  return best;
}

/* ==================== 位移场 + 条带表（每帧消费） ==================== */

/** 单条带：源内容区间 [srcX, srcX+srcW) → 目标内容区间 [dstX, dstX+dstW)。 */
export interface YawStrip {
  readonly srcX: number;
  readonly srcW: number;
  readonly dstX: number;
  readonly dstW: number;
}

/**
 * 位移场缩放因子 g(x)（源内容列 x 处的局部水平缩放）：
 *  - 侧带区：ks = sin(θ0 ± δ)/sinθ0（yaw 正 = 转离正对 → 所在侧侧带加宽；
 *    右侧带用 θ0−δ——镜像对称）。钳 [0.5, 1.6]（防极端拉伸）。
 *  - 正面区：kf' = (W − 侧带宽·ks)/(W − 侧带宽)——等宽补差（总宽恒 W）。
 *  - seam ± SEAM_SMOOTH_PX 内余弦过渡（smoothstep；消 PoC 拼缝的核心）。
 * g > 0 恒成立 ⇒ dst(x)=∫g 单调 ⇒ 条带无缝隙无重叠无折叠。
 */
function scaleField(plan: YawPlan, x: number, ks: number, kf: number): number {
  // d = 距 seam 的有符号距离（侧带侧为负、正面侧为正），左右侧带统一
  const d = plan.sideOnLeft ? x - plan.seamX : plan.seamX - x;
  if (d <= -SEAM_SMOOTH_PX) return ks;
  if (d >= SEAM_SMOOTH_PX) return kf;
  const t = (d + SEAM_SMOOTH_PX) / (2 * SEAM_SMOOTH_PX);
  const s = t * t * (3 - 2 * t); // smoothstep
  return ks + (kf - ks) * s;
}

/**
 * yawDeg（度，超出 ±YAW_LIMIT_DEG 钳制；0/非有限 = 恒等）→ 条带表。
 * dst 坐标以侧带外缘锚定（左侧带：dst(edgeX)=edgeX；右侧带同理镜像），
 * ΣdstW === contentW（等宽）——见模块头"等宽约束"。
 */
export function yawStrips(plan: YawPlan, yawDeg: number): readonly YawStrip[] {
  if (!Number.isFinite(yawDeg) || yawDeg === 0) return identityStrips(plan.contentW);
  const deg = Math.max(-YAW_LIMIT_DEG, Math.min(YAW_LIMIT_DEG, yawDeg));
  const delta = (deg * Math.PI) / 180;
  const grow = plan.sideOnLeft ? 1 : -1; // yaw>0 → 所在侧侧带加宽
  let ks = Math.sin(THETA0 + grow * delta) / Math.sin(THETA0);
  ks = Math.max(0.5, Math.min(1.95, ks)); // 钳 [0.5,1.95]：覆盖 ±20°（sin45/sin25≈1.90）
  const frontW = plan.contentW - Math.abs(plan.seamX - plan.edgeX);
  const sideW = plan.contentW - frontW;
  // 等宽补差正面缩放；frontW>0 由 contentW≥48 且 sideW≤SIDE_MAX_PX 保证。
  // 防御：极端参数下 kf≤0.2 时回落恒等（宁可无效果不可出畸形）
  const kf = (plan.contentW - sideW * ks) / frontW;
  if (!(kf > 0.2)) return identityStrips(plan.contentW);

  const n = Math.max(16, Math.min(96, Math.round(plan.contentW / STRIP_TARGET_PX)));
  const step = plan.contentW / n;
  // 锚定：dst 域左对齐 [0, contentW)（等宽 ⇒ 外框零漂移）。左侧带 = 贴墙棱
  // 不动（视觉上"绕贴墙棱转"）；右侧带 = 正面左缘不动、侧带外推，同为自然
  // 语义。中点矩形积分累积。
  let D = 0;
  const strips: YawStrip[] = [];
  for (let j = 0; j < n; j++) {
    const x0 = j * step;
    const mid = x0 + step / 2;
    const g = scaleField(plan, mid, ks, kf);
    const w = step;
    const dw = g * w;
    strips.push({ srcX: x0, srcW: w, dstX: D, dstW: dw });
    D += dw;
  }
  // 等宽修正：积分中点法有亚像素残差——整体平移归零（dst 首条带起点 ≈ 锚），
  // 总宽残差 ≤ n×亚像素级，按比例微调每条 dstW 收口到 contentW（保持无缝）。
  const total = strips[n - 1].dstX + strips[n - 1].dstW - strips[0].dstX;
  const fix = plan.contentW / total;
  let acc = strips[0].dstX;
  for (const s of strips) {
    const dw = s.dstW * fix;
    // 重写为可变对象（构建期，无共享）
    (s as { dstX: number; dstW: number }).dstX = acc;
    (s as { dstX: number; dstW: number }).dstW = dw;
    acc += dw;
  }
  return strips;
}

/** 恒等条带表（yaw=0 兜底）：dst ≡ src，等宽平凡成立。 */
function identityStrips(contentW: number): readonly YawStrip[] {
  const n = Math.max(16, Math.min(96, Math.round(contentW / STRIP_TARGET_PX)));
  const step = contentW / n;
  const out: YawStrip[] = [];
  for (let j = 0; j < n; j++) {
    out.push({ srcX: j * step, srcW: step, dstX: j * step, dstW: step });
  }
  return out;
}

/* ==================== 无 plan 贴纸的退化路径（全局渐变变形） ==================== */

/**
 * 【2026-11-12 用户裁决】yaw 能力全贴纸开放——"行不行让用户自己选"：无面分解
 * plan 的贴纸（曲面/平板/异形）不再"点了没反应"，退化为**全局轻量渐变变形**：
 * 缩放场 g(x) = 1 + m·(2x/W − 1)（左侧与右侧反向渐变，中心 1）。
 *  - 数学：线性场关于中心反对称 ⇒ ∫g = W **天然等宽**（与 plan 路径同一不变量，
 *    引擎/命中零改动红利不变）；|m|<1 ⇒ 单调无折叠；
 *  - 效果：整件物体轻微"侧倾"，|yaw|=15° 时边缘缩放差 ±FALLBACK_EDGE_SCALE
 *    （9%）——对平板物（画/毯）方向物理正确，对曲面物（沙发/玩偶）是温和的
 *    视觉近似，效果好坏由用户在编辑器里自行取舍；
 *  - 与 plan 路径同一消费面（条带表），renderer 无分支差异。
 */
export const FALLBACK_EDGE_SCALE = 0.09;

/** 无 plan 贴纸的 yaw 条带表（contentW = sprite 宽；yawDeg 钳制同 plan 路径）。 */
export function fallbackStrips(contentW: number, yawDeg: number): readonly YawStrip[] {
  if (!Number.isFinite(yawDeg) || yawDeg === 0 || contentW <= 0) {
    return identityStrips(Math.max(1, contentW));
  }
  const deg = Math.max(-YAW_LIMIT_DEG, Math.min(YAW_LIMIT_DEG, yawDeg));
  const m = FALLBACK_EDGE_SCALE * Math.sin((deg * Math.PI) / 180) / Math.sin((YAW_LIMIT_DEG * Math.PI) / 180);
  const n = Math.max(16, Math.min(96, Math.round(contentW / STRIP_TARGET_PX)));
  const step = contentW / n;
  let D = 0;
  const strips: YawStrip[] = [];
  for (let j = 0; j < n; j++) {
    const mid = j * step + step / 2;
    const g = 1 + m * (2 * mid / contentW - 1);
    const dw = g * step;
    strips.push({ srcX: j * step, srcW: step, dstX: D, dstW: dw });
    D += dw;
  }
  // 等宽收口（与 plan 路径同式：线性场解析等宽，仅补积分残差）
  const total = strips[n - 1].dstX + strips[n - 1].dstW;
  const fix = contentW / total;
  let acc = 0;
  for (const s of strips) {
    const dw = s.dstW * fix;
    (s as { dstX: number; dstW: number }).dstX = acc;
    (s as { dstX: number; dstW: number }).dstW = dw;
    acc += dw;
  }
  return strips;
}
