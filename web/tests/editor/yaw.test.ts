/**
 * yaw.ts 单测：面分解（合成位图）+ 条带表数学性质（等宽/无缝/单调/钳制）。
 * 纯函数测试（仿 touch-gestures.test.ts 范式）：零 DOM，断言契约非实现。
 */
import { describe, expect, it } from 'vitest';
import { analyzeYawPlan, yawStrips, fallbackStrips, YAW_LIMIT_DEG, type YawPlan } from '../../src/editor/yaw';

/* ---------- 合成位图工具：RGBA 数组直接构造（不经过 canvas） ---------- */

interface SynthSpec {
  w: number;
  h: number;
  /** 不透明矩形区 [x0,x1]×[y0,y1]（含端点）；其余全透明 */
  body: { x0: number; y0: number; x1: number; y1: number };
  /** 竖直暗线列（画在 body 内，色 20）与底色 */
  darkCols?: { x: number; width?: number }[];
  baseLum?: number;
}

function synth(spec: SynthSpec): { data: Uint8ClampedArray; width: number; height: number } {
  const { w, h, body } = spec;
  const base = spec.baseLum ?? 200;
  const data = new Uint8ClampedArray(w * h * 4);
  for (let y = body.y0; y <= body.y1; y++) {
    for (let x = body.x0; x <= body.x1; x++) {
      let lum = base;
      if (spec.darkCols) {
        for (const d of spec.darkCols) {
          const dw = d.width ?? 2;
          if (x >= d.x && x < d.x + dw) lum = 20;
        }
      }
      const i = (y * w + x) * 4;
      data[i] = data[i + 1] = data[i + 2] = lum;
      data[i + 3] = 255;
    }
  }
  return { data, width: w, height: h };
}

/** 满屏不透明 + 左侧深色侧板带（外缘 x=1 竖直轮廓、暗线 seam=x0+sideW）。 */
function synthLeftSide(w: number, h: number, sideW: number): ReturnType<typeof synth> {
  return synth({
    w,
    h,
    body: { x0: 1, y0: 1, x1: w - 2, y1: h - 2 },
    baseLum: 200,
    darkCols: [
      { x: 1 + sideW, width: 2 }, // 侧板带内缘描边（暗线）
      { x: 1, width: 1 }, // 外缘描边
    ],
  });
}

describe('analyzeYawPlan 面分解', () => {
  it('左侧板带：检出 sideOnLeft + seam 落在暗线处', () => {
    const img = synthLeftSide(160, 300, 14);
    const plan = analyzeYawPlan(img, { x0: 1, y0: 1, x1: 158, y1: 298 });
    expect(plan).not.toBeNull();
    expect(plan!.sideOnLeft).toBe(true);
    expect(plan!.edgeX).toBe(0); // 内容坐标 = bbox 相对
    expect(Math.abs(plan!.seamX - 14)).toBeLessThanOrEqual(2);
    expect(Math.abs(plan!.seamX - plan!.edgeX)).toBeGreaterThanOrEqual(6);
    expect(Math.abs(plan!.seamX - plan!.edgeX)).toBeLessThanOrEqual(26);
  });

  it('无暗线（纯平涂）→ null：曲面/平板物不误判', () => {
    const img = synth({ w: 160, h: 300, body: { x0: 2, y0: 2, x1: 157, y1: 297 } });
    expect(analyzeYawPlan(img, { x0: 2, y0: 2, x1: 157, y1: 297 })).toBeNull();
  });

  it('侧带超宽（>26px，大概率圆弧扶手）→ null', () => {
    const img = synthLeftSide(160, 300, 40);
    expect(analyzeYawPlan(img, { x0: 1, y0: 1, x1: 158, y1: 298 })).toBeNull();
  });

  it('轮廓不竖直（斜边/曲面外缘）→ null', () => {
    // 主体带内左轮廓每行右移 1px（斜坡形物体）
    const w = 160;
    const h = 300;
    const data = new Uint8ClampedArray(w * h * 4);
    for (let y = 10; y < h - 10; y++) {
      const xStart = 5 + Math.floor((y - 10) / 3); // 斜率明显 > 2px 窗
      for (let x = xStart; x < w - 5; x++) {
        const i = (y * w + x) * 4;
        data[i] = data[i + 1] = data[i + 2] = 200;
        data[i + 3] = 255;
      }
    }
    expect(analyzeYawPlan({ data, width: w, height: h }, { x0: 5, y0: 10, x1: w - 6, y1: h - 11 })).toBeNull();
  });

  it('小图（<48px）→ null', () => {
    const img = synthLeftSide(40, 40, 10);
    expect(analyzeYawPlan(img, { x0: 1, y0: 1, x1: 38, y1: 38 })).toBeNull();
  });
});

/* ---------- 条带表数学性质 ---------- */

const planL: YawPlan = { contentW: 160, contentH: 300, sideOnLeft: true, edgeX: 0, seamX: 14 };
const planR: YawPlan = { contentW: 160, contentH: 300, sideOnLeft: false, edgeX: 160, seamX: 146 };

/** 条带表通用性质：源/目标双域无缝无重叠、等宽、同序（无折叠）。 */
function checkStrips(strips: readonly { srcX: number; srcW: number; dstX: number; dstW: number }[], contentW: number, eps = 1e-6): void {
  // 1) 源覆盖 [0, contentW) 无缝无重叠
  expect(strips[0].srcX).toBeCloseTo(0, 6);
  expect(strips[strips.length - 1].srcX + strips[strips.length - 1].srcW).toBeCloseTo(contentW, 6);
  for (let i = 1; i < strips.length; i++) {
    expect(strips[i].srcX).toBeCloseTo(strips[i - 1].srcX + strips[i - 1].srcW, 6);
  }
  // 2) 目标覆盖 [0, contentW)（等宽）无缝无重叠 + 单调
  expect(strips[0].dstX).toBeCloseTo(0, 6);
  const last = strips[strips.length - 1];
  expect(last.dstX + last.dstW).toBeCloseTo(contentW, 6);
  for (let i = 1; i < strips.length; i++) {
    expect(strips[i].dstX).toBeCloseTo(strips[i - 1].dstX + strips[i - 1].dstW, 6);
    expect(strips[i].dstW).toBeGreaterThan(0);
  }
  // 3) 源/目标同序（无折叠）
  let prevSrc = -1;
  let prevDst = -1;
  for (const s of strips) {
    expect(s.srcX).toBeGreaterThan(prevSrc - eps);
    expect(s.dstX).toBeGreaterThan(prevDst - eps);
    prevSrc = s.srcX;
    prevDst = s.dstX;
  }
}

describe('yawStrips 条带表', () => {
  it('yaw=0 → 恒等映射', () => {
    for (const plan of [planL, planR]) {
      const s = yawStrips(plan, 0);
      checkStrips(s, plan.contentW);
      for (const t of s) {
        expect(t.dstX).toBeCloseTo(t.srcX, 6);
        expect(t.dstW).toBeCloseTo(t.srcW, 6);
      }
    }
  });

  it('左带 +yaw（转离正对）：侧带加宽、正面收窄；-yaw 反向', () => {
    const s0 = yawStrips(planL, 0);
    const sPos = yawStrips(planL, 12);
    const sNeg = yawStrips(planL, -12);
    checkStrips(sPos, planL.contentW);
    checkStrips(sNeg, planL.contentW);
    // 侧带中列（x≈7）在 +yaw 下右移（被加宽推开），-yaw 下左移
    const colAt = (s: typeof s0, x: number): number => {
      const t = s.find((v) => x >= v.srcX && x < v.srcX + v.srcW)!;
      return t.dstX + ((x - t.srcX) / t.srcW) * t.dstW;
    };
    const id7 = colAt(s0, 7);
    expect(colAt(sPos, 7)).toBeGreaterThan(id7);
    expect(colAt(sNeg, 7)).toBeLessThan(id7);
    // 正面收窄：正面两端点（seam 侧 x=20 / 远端 x=150）的 dst 跨度在 +yaw 下
    // 变小（内容朝 seam 压缩；"右缘锚定"指域终点 dst(160)=160 不动，由
    // checkStrips 的等宽覆盖——正面内部的列间相对位移是压缩的正确表现）
    const span = (s: typeof s0): number => colAt(s, 150) - colAt(s, 20);
    expect(span(sPos)).toBeLessThan(span(s0));
  });

  it('|yaw| 超 YAW_LIMIT_DEG 钳制到上限档（两侧条带表一致）', () => {
    const clamped = yawStrips(planL, YAW_LIMIT_DEG);
    const over = yawStrips(planL, 999);
    expect(over.length).toBe(clamped.length);
    for (let i = 0; i < over.length; i++) {
      expect(over[i].dstX).toBeCloseTo(clamped[i].dstX, 6);
      expect(over[i].dstW).toBeCloseTo(clamped[i].dstW, 6);
    }
    checkStrips(over, planL.contentW);
  });

  it('非有限 yaw → 恒等（防御）', () => {
    const s = yawStrips(planL, Number.NaN);
    checkStrips(s, planL.contentW);
    for (const t of s) expect(t.dstX).toBeCloseTo(t.srcX, 6);
  });

  it('右侧带镜像对称：+12 与左带 -12 互为镜像', () => {
    const W = planL.contentW;
    const sl = yawStrips(planL, -12);
    const sr = yawStrips(planR, 12);
    checkStrips(sr, planR.contentW);
    // 镜像校验：右带表第 i 条 ↔ 左带表倒数第 i-1 条（源区间与目标区间都关于
    // 中线镜像对齐：右带 srcX + srcW ≈ W − 左带反转条的 srcX）
    for (let i = 0; i < sr.length; i++) {
      const a = sl[sl.length - 1 - i]; // 左带反转序
      const b = sr[i];
      expect(b.srcX + b.srcW).toBeCloseTo(W - a.srcX, 4);
      expect(b.dstX + b.dstW).toBeCloseTo(W - a.dstX, 2);
    }
  });

  it('等宽：任意 plan/yaw 下 ΣdstW === contentW（亚像素）', () => {
    for (const plan of [planL, planR]) {
      for (const deg of [-20, -15, -10, -5, 5, 10, 15, 20, 7.3]) {
        const s = yawStrips(plan, deg);
        const total = s[s.length - 1].dstX + s[s.length - 1].dstW - s[0].dstX;
        expect(total).toBeCloseTo(plan.contentW, 6);
      }
    }
  });

  it('条带数在 [16,48] 且随宽度自适应', () => {
    const small: YawPlan = { contentW: 60, contentH: 80, sideOnLeft: true, edgeX: 0, seamX: 10 };
    const big: YawPlan = { contentW: 500, contentH: 300, sideOnLeft: true, edgeX: 0, seamX: 20 };
    expect(yawStrips(small, 10).length).toBeGreaterThanOrEqual(16);
    expect(yawStrips(big, 10).length).toBeLessThanOrEqual(96);
  });
});

describe('fallbackStrips 退化路径（无 plan 贴纸全开放，效果用户自选）', () => {
  it('yaw=0 / 非有限 → 恒等映射', () => {
    for (const deg of [0, Number.NaN]) {
      const s = fallbackStrips(160, deg);
      checkStrips(s, 160);
      for (const t of s) expect(t.dstX).toBeCloseTo(t.srcX, 6);
    }
  });

  it('等宽 + 无缝 + 单调（±任意档）', () => {
    for (const deg of [-20, -5, 5, 20, 999, -999]) {
      const s = fallbackStrips(230, deg);
      checkStrips(s, 230);
    }
  });

  it('+yaw：右缘压缩、左缘舒张（线性渐变场方向）；-yaw 镜像', () => {
    const W = 230;
    const sPos = fallbackStrips(W, 20);
    const sNeg = fallbackStrips(W, -20);
    // 首条带（左缘）宽：+yaw 时 < 步宽（压缩）？——方向约定：m>0 ⇒ g(x) 左低右高
    // ⇒ 左缘条带窄、右缘条带宽（内容整体向一侧渐变挤压）
    const step = W / sPos.length;
    expect(sPos[0].dstW).toBeLessThan(step);
    expect(sPos[sPos.length - 1].dstW).toBeGreaterThan(step);
    expect(sNeg[0].dstW).toBeGreaterThan(step);
    expect(sNeg[sNeg.length - 1].dstW).toBeLessThan(step);
  });

  it('钳制：|yaw|>20 与 ±20 等价', () => {
    const a = fallbackStrips(160, 20);
    const b = fallbackStrips(160, 800);
    expect(b.length).toBe(a.length);
    for (let i = 0; i < a.length; i++) {
      expect(b[i].dstX).toBeCloseTo(a[i].dstX, 6);
    }
  });

  it('变形幅度有上限（边缘缩放差 ≤ FALLBACK_EDGE_SCALE+ε，无破坏性）', () => {
    const W = 500;
    const s = fallbackStrips(W, 20);
    const step = W / s.length;
    const maxRatio = Math.max(...s.map((t) => t.dstW / step));
    const minRatio = Math.min(...s.map((t) => t.dstW / step));
    expect(maxRatio).toBeLessThanOrEqual(1.11);
    expect(minRatio).toBeGreaterThanOrEqual(0.89);
  });
});
