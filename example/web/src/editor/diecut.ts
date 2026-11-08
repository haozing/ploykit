/**
 * die-cut 包边共享模块（计划 08「编辑器/引擎参数化」§3 步骤 2：白边烘焙抽共享）。
 *
 * 职责：轮廓膨胀法包边算法（dieCutWrap）+ 它的两个常量。原来只住在 export.ts
 * 服务导出贴纸；货架白边缩略图改为运行时一次性烘焙后（计划 §3 步骤 3，
 * textures.ts getThumbUrl），同一段算法要被导出与货架两侧共用——"货架缩略图
 * 与导出贴纸由同一段代码产出同一种边"的同工艺承诺必须落在同一份代码上，
 * 而非两处手抄（抄两份迟早漂移）。
 *
 * 同算法两种工艺色：导出侧传暖奶油 #FAEFD2（DIE_CUT_BORDER——它是导出工艺
 * 参数非算法参数，留在 export.ts），货架侧传 '#fff' 白边。
 *
 * 依赖纪律：本模块不 import 任何编辑器模块（只依赖 DOM canvas API），因此
 * export.ts / textures.ts 任意一侧引用本模块都不会成环。
 */

/** 轮廓膨胀法参数：绕圆周方向数（≥24 即可覆盖；48 把相邻印迹的扇形缺口压到
 *  亚像素级）+ 印迹圈数（整半径圈 + 半径圈，后者补复杂凹形轮廓的覆盖）。 */
export const DIE_CUT_DIRECTIONS = 48;
export const DIE_CUT_RING_RADII = [1, 0.5] as const;

/**
 * die-cut 包边核心（轮廓膨胀法）：src 的 alpha 形状以 color 剪影绕圆周 48 方向
 * 偏移盖印两圈（整半径+半半径，相邻印迹扇形缺口亚像素级）——并集即 src 按
 * borderPx 的 Minkowski 膨胀轮廓；正中叠 src 本体。返回 (w+2b)×(h+2b) 画布。
 * 贴纸光栅化与成品图"大贴纸"共用（同一边色/同一工艺）。
 */
export function dieCutWrap(src: HTMLCanvasElement, borderPx: number, color: string): HTMLCanvasElement {
  const out = createCanvas(src.width + borderPx * 2, src.height + borderPx * 2);
  const ctx = get2d(out);
  const sil = createCanvas(src.width, src.height);
  const sctx = get2d(sil);
  sctx.drawImage(src, 0, 0);
  sctx.globalCompositeOperation = 'source-in'; // 保形填色：alpha 形状 → 剪影
  sctx.fillStyle = color;
  sctx.fillRect(0, 0, sil.width, sil.height);
  for (const ringK of DIE_CUT_RING_RADII) {
    const r = borderPx * ringK;
    for (let i = 0; i < DIE_CUT_DIRECTIONS; i++) {
      const a = (Math.PI * 2 * i) / DIE_CUT_DIRECTIONS;
      ctx.drawImage(sil, borderPx + Math.cos(a) * r, borderPx + Math.sin(a) * r, src.width, src.height);
    }
  }
  ctx.drawImage(src, borderPx, borderPx);
  return out;
}

/* ==================== 私有小助手 ==================== */

/* 与 export.ts 同名助手副本，避免反向依赖：export.ts 已 import 本模块，本模块
 * 若再 import export.ts 的助手即成循环依赖；三行小函数双份维护成本可忽略。
 * get2d 的报错文案随本模块语境改为"生成包边"。 */
function createCanvas(w: number, h: number): HTMLCanvasElement {
  const c = document.createElement('canvas');
  c.width = Math.max(1, Math.round(w));
  c.height = Math.max(1, Math.round(h));
  return c;
}

function get2d(canvas: HTMLCanvasElement): CanvasRenderingContext2D {
  const ctx = canvas.getContext('2d');
  if (ctx === null) throw new Error('Canvas 2D 上下文不可用，无法生成 die-cut 包边');
  return ctx;
}

/* ==================== 裁剪线变体（docs/11 §2.3/§3.4：家用剪刀档可见线） ==================== */

/**
 * 裁剪线样式：color/widthPx 是导出工艺参数，由调用方传入（家用档推荐浅灰
 * ≈40% 黑、2px@300DPI，禁纯黑/彩色——docs/11 §2.3），本模块不管档位语义。
 * dash 缺省或 null = 连续实线；给 { segmentPx, gapPx } = 虚线（沿轮廓交替短划）。
 */
export interface CutLineStyle {
  color: string;
  widthPx: number;
  dash?: { segmentPx: number; gapPx: number } | null;
}

/**
 * die-cut 包边 + 可见裁剪线：先按 dieCutWrap 同法生成 borderColor 白边（输出
 * 尺寸与其完全一致），再沿白边外缘叠印一圈完全不透明的裁剪线。线体是环带
 * 膨胀(borderPx + widthPx/2) − 膨胀(max(0, borderPx − widthPx/2))，外半环超出
 * 画布被裁掉——可见部分即"线画在白边最外圈、线外沿贴画布外缘"（docs/11 §2.3
 * 线画白边外缘=成品线：剪偏往内吃白边安全，往外扩大白边无害）。
 *
 * 复用同一 48 方向盖印机制：实线每方向都盖；虚线按方向序 i 取模跳印——每
 * 方向弧长 ≈ 2π×borderPx/DIE_CUT_DIRECTIONS，segmentPx/gapPx 按它换算为步数
 * （段/空都钳到 ≥1 步：段 0 步丢短划、空 0 步退化成实线，都违背虚线语义），
 * 被跳过的方向外环与内掏同跳，未跳过方向仍盖足整个环带宽度——跳印只沿轮廓
 * 向断线，圆形/弧形轮廓的单向连续观感不受破坏。
 *
 * 不透明性：线体像素由多枚不透明剪影印迹（源内容 alpha=1 的内部区域）叠成，
 * source-over 压在白边之上完全不透明，与白边同色系叠加也不会透底；线边缘
 * 继承内容自身的抗锯齿软边，与白边同一工艺语义。
 */
export function dieCutWrapWithCutLine(
  src: HTMLCanvasElement,
  borderPx: number,
  borderColor: string,
  cutLine: CutLineStyle,
): HTMLCanvasElement {
  const out = dieCutWrap(src, borderPx, borderColor);
  const widthPx = cutLine.widthPx;
  if (!(widthPx > 0)) return out; // 无效线宽 → 退化为纯白边（无可见线）
  const half = widthPx / 2;
  const rOuter = borderPx + half;
  const rInner = Math.max(0, borderPx - half);

  // 跳印判定：i % period < segSteps 的方向才盖印。borderPx=0 时每方向弧长为
  // 0，步数换算无意义，按实线处理。
  let stamped: (i: number) => boolean = () => true;
  if (cutLine.dash && borderPx > 0) {
    const arcPerStep = (Math.PI * 2 * borderPx) / DIE_CUT_DIRECTIONS;
    const segSteps = Math.max(1, Math.round(cutLine.dash.segmentPx / arcPerStep));
    const gapSteps = Math.max(1, Math.round(cutLine.dash.gapPx / arcPerStep));
    const period = segSteps + gapSteps;
    stamped = (i) => i % period < segSteps;
  }

  // 线剪影：与 dieCutWrap 同法 source-in 保形填色；外环按 rOuter 盖出线的外
  // 缘，内环按 rInner 盖出掏空模，destination-out 相减得环带，再整层
  // source-over 叠印到白边之上。
  const sil = createCanvas(src.width, src.height);
  const sctx = get2d(sil);
  sctx.drawImage(src, 0, 0);
  sctx.globalCompositeOperation = 'source-in';
  sctx.fillStyle = cutLine.color;
  sctx.fillRect(0, 0, sil.width, sil.height);

  const line = createCanvas(out.width, out.height);
  const lctx = get2d(line);
  const hole = createCanvas(out.width, out.height);
  const hctx = get2d(hole);
  for (const ringK of DIE_CUT_RING_RADII) {
    for (let i = 0; i < DIE_CUT_DIRECTIONS; i++) {
      if (!stamped(i)) continue;
      const a = (Math.PI * 2 * i) / DIE_CUT_DIRECTIONS;
      const dx = Math.cos(a);
      const dy = Math.sin(a);
      lctx.drawImage(sil, borderPx + dx * rOuter * ringK, borderPx + dy * rOuter * ringK, sil.width, sil.height);
      hctx.drawImage(sil, borderPx + dx * rInner * ringK, borderPx + dy * rInner * ringK, sil.width, sil.height);
    }
  }
  lctx.globalCompositeOperation = 'destination-out';
  lctx.drawImage(hole, 0, 0);
  get2d(out).drawImage(line, 0, 0);
  return out;
}
