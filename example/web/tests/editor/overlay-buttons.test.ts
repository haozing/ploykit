/**
 * overlayButtonsOf 单测（【2026-11-08 无框交互】四角按钮几何契约）。
 *
 * 断言绑定交互契约（渲染 drawOverlayButtons 与壳 beginOverlayActionIfHit 两端
 * 共用的唯一点位约定），不绑实现内部变量名：
 *  - 四角对齐：上排 ↶↷ 与下排两条箭头腿同列（用户定稿的按钮排布）；
 *  - 最小开档：小贴纸双腿不叠（half 下限 ≥ 半径+间距）；
 *  - 旋转贴纸：按钮挂在旋转四角的屏幕 AABB 上——**AABB 中心 x ≠ 着地点 x**
 *    （底边锚定矩形绕着地点旋转后不对称，测试用例 3 手算固化此教训）；
 *  - 画布边 clamp：按钮永不越出设计域；
 *  - 顶边放不下：上排整体挪到腿行下方（行距 = 一枚按钮直径 + 间距）。
 */
import { describe, expect, it } from 'vitest';
import { overlayButtonsOf } from '../../src/editor/renderer';
import './helpers/mock-dom';

const closeTo = (a: number, b: number, eps = 1e-6): void => {
  expect(Math.abs(a - b)).toBeLessThan(eps);
};

/** 快捷：按 [tl,tr,br,bl] 构造四角 */
const corners = (tl: [number, number], tr: [number, number], br: [number, number], bl: [number, number]) => [
  { x: tl[0], y: tl[1] },
  { x: tr[0], y: tr[1] },
  { x: br[0], y: br[1] },
  { x: bl[0], y: bl[1] },
] as const;

describe('overlayButtonsOf 四角按钮几何', () => {
  it('未旋转贴纸：四角对齐（上下排同列），行 = AABB 上下边外推 24px', () => {
    // 80×80 贴纸居中于 (640,360)，AABB x∈[600,680] y∈[320,400]
    const { buttons, bbCenterX } = overlayButtonsOf(
      corners([600, 320], [680, 320], [680, 400], [600, 400]),
    );
    closeTo(bbCenterX, 640);
    // half = max(80/2+6, 24) = 46 → 列 = 640±46
    const [scaleL, scaleR, rotCcw, rotCw] = buttons;
    closeTo(scaleL.c.x, 594);
    closeTo(scaleR.c.x, 686);
    closeTo(scaleL.c.y, 424); // maxY 400 + 6 + 18
    closeTo(scaleR.c.y, 424);
    // 四角对齐：上排与下排同列
    closeTo(rotCcw.c.x, scaleL.c.x);
    closeTo(rotCw.c.x, scaleR.c.x);
    closeTo(rotCcw.c.y, 296); // minY 320 − 6 − 18
    closeTo(rotCw.c.y, 296);
    expect(rotCcw.kind).toBe('rot-ccw');
    expect(rotCw.kind).toBe('rot-cw');
    expect(scaleL.kind).toBe('scale-l');
    expect(scaleR.kind).toBe('scale-r');
  });

  it('小贴纸：half 取半径+间距下限，双腿不叠', () => {
    // 20×20 贴纸（W/2+6=16 < 24 → half=24）
    const { buttons, bbCenterX } = overlayButtonsOf(
      corners([390, 290], [410, 290], [410, 310], [390, 310]),
    );
    closeTo(bbCenterX, 400);
    const [scaleL, scaleR] = buttons;
    closeTo(scaleL.c.x, 376); // 400 − 24
    closeTo(scaleR.c.x, 424); // 400 + 24
    // 两腿圆心距 ≥ 一枚按钮直径（不叠）
    expect(Math.abs(scaleR.c.x - scaleL.c.x)).toBeGreaterThanOrEqual(2 * 18);
  });

  it('旋转 30° 贴纸：按钮挂旋转四角 AABB，中心 x ≠ 着地点 x（手算固化）', () => {
    // 75×84 贴纸，着地点 (640,400)，绕着地点顺时针转 30°（canvas 同约定）：
    // base tl(602.5,316) tr(677.5,316) br(677.5,400) bl(602.5,400)
    // 旋转后（T(30°)·d，c=√3/2，s=0.5，手算）：
    const rc = corners(
      [649.5240473580836, 308.50387597436845],
      [714.4759526419164, 346.00387597436845],
      [672.4759526419164, 418.75],
      [607.5240473580836, 381.25],
    );
    const { buttons, bbCenterX } = overlayButtonsOf(rc);
    // AABB x∈[607.524,714.476] y∈[308.504,418.75] → 中心 x=661（≠640！）
    closeTo(bbCenterX, 661);
    // half = max(106.952/2+6, 24) = 59.47595
    const [scaleL, scaleR, rotCcw, rotCw] = buttons;
    closeTo(scaleL.c.x, 601.5240473580836);
    closeTo(scaleR.c.x, 720.4759526419164);
    closeTo(scaleL.c.y, 442.75); // 418.75 + 24
    closeTo(scaleR.c.y, 442.75);
    closeTo(rotCcw.c.x, scaleL.c.x);
    closeTo(rotCw.c.x, scaleR.c.x);
    closeTo(rotCcw.c.y, 284.50387597436845); // 308.50388 − 24
    closeTo(rotCw.c.y, rotCcw.c.y);
  });

  it('贴纸顶到画布顶：上排整体挪到腿行下方（行距 = 直径+间距）', () => {
    // AABB y∈[10,90]：顶行圆心 = 10−24 = −14 → clamp 22 → 22+18=40 > 10−2 → 触发挪行
    const { buttons } = overlayButtonsOf(
      corners([600, 10], [680, 10], [680, 90], [600, 90]),
    );
    const [, , rotCcw, rotCw] = buttons;
    const [, scaleR] = buttons;
    // 挪行后 rotY = maxY + 12 + 54 = 156；腿行 = 90 + 24 = 114；差 = 42 = 2R+GAP
    closeTo(rotCcw.c.y, 156);
    closeTo(rotCw.c.y, 156);
    closeTo(rotCcw.c.y - scaleR.c.y, 42);
    // 仍在画布内
    expect(rotCcw.c.y).toBeLessThan(720);
  });

  it('贴纸贴右缘：按钮 clamp 进画布设计域', () => {
    // AABB x∈[1190,1270]：rx = 1230+46 = 1276 → clamp 1280−4−18 = 1258
    const { buttons } = overlayButtonsOf(
      corners([1190, 320], [1270, 320], [1270, 400], [1190, 400]),
    );
    const [scaleL, scaleR, , rotCw] = buttons;
    closeTo(scaleR.c.x, 1258);
    closeTo(rotCw.c.x, 1258);
    closeTo(scaleL.c.x, 1184); // 未越左界不 clamp
    // 所有按钮都在画布内
    for (const b of buttons) {
      expect(b.c.x).toBeGreaterThanOrEqual(4 + 18 - 1e-9);
      expect(b.c.x).toBeLessThanOrEqual(1280 - 4 - 18 + 1e-9);
      expect(b.c.y).toBeGreaterThanOrEqual(4 + 18 - 1e-9);
      expect(b.c.y).toBeLessThanOrEqual(720 - 4 - 18 + 1e-9);
    }
  });
});
