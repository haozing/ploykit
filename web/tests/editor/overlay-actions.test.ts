/**
 * overlay-actions 纯函数单测（【2026-11-09 P1 三件套】浮动工具条几何契约）。
 *
 * 断言绑定壳↔DOM 层的摆位契约，不绑实现内部变量名：
 *  - 锚点 = 目标物四角屏幕 AABB 顶边中点（旋转矩形取四角外包盒，非着地点）；
 *  - 旋钮行让位：↶↷ 行在物品上方时锚点上移到旋钮行下缘（横条与四角钮不叠）；
 *    旋钮行被画布顶压回腿行下方（avoidTopY 低于 AABB 顶）时取 min 自然回落；
 *  - stage 摆位 clamp：横条以"底边中心"意图位悬在锚点上方，越界整体收进
 *    host 视域（margin 边距）——缩放/平移后锚点出界工具条仍可见可点。
 */
import { describe, expect, it } from 'vitest';
import { actionsAnchorOf, clampedBarOrigin } from '../../src/editor/overlay-actions';

const closeTo = (a: number, b: number, eps = 1e-6): void => {
  expect(Math.abs(a - b)).toBeLessThan(eps);
};

/** 快捷：按 [tl,tr,br,bl] 构造四角 */
const corners = (
  tl: [number, number],
  tr: [number, number],
  br: [number, number],
  bl: [number, number],
) => [
  { x: tl[0], y: tl[1] },
  { x: tr[0], y: tr[1] },
  { x: br[0], y: br[1] },
  { x: bl[0], y: bl[1] },
] as const;

describe('actionsAnchorOf 锚点几何', () => {
  it('未旋转矩形：AABB 顶边中点', () => {
    // 80×80 贴纸 AABB x∈[600,680] y∈[320,400]
    const a = actionsAnchorOf(corners([600, 320], [680, 320], [680, 400], [600, 400]), null);
    closeTo(a.x, 640);
    closeTo(a.y, 320);
  });

  it('旋转矩形：四角 AABB 顶边中点（AABB 中心 ≠ 着地点，同 overlayButtonsOf 教训）', () => {
    // 绕着地点旋转后的四角：外包盒 x∈[560,700] y∈[300,420]
    const a = actionsAnchorOf(corners([560, 340], [660, 300], [700, 380], [600, 420]), null);
    closeTo(a.x, 630); // (560+700)/2
    closeTo(a.y, 300); // min y
  });

  it('旋钮行让位：avoidTopY 高于 AABB 顶时锚点上移到旋钮行下缘', () => {
    const a = actionsAnchorOf(corners([600, 320], [680, 320], [680, 400], [600, 400]), 290);
    closeTo(a.y, 290); // min(320, 290)
  });

  it('旋钮行被画布顶压回腿行下方：取 min 回落物品顶边', () => {
    const a = actionsAnchorOf(corners([600, 320], [680, 320], [680, 400], [600, 400]), 350);
    closeTo(a.y, 320); // min(320, 350)
  });

  it('avoidTopY 为 null（无四角钮层）直接用 AABB 顶', () => {
    const a = actionsAnchorOf(corners([0, 0], [40, 0], [40, 40], [0, 40]), null);
    closeTo(a.x, 20);
    closeTo(a.y, 0);
  });
});

describe('clampedBarOrigin stage 摆位', () => {
  const W = 184; // 5×32 钮 + 4×12 间距 + 内边距（示例值，纯参数无DOM）
  const H = 42;

  it('无碰撞：left = cx−半宽，top = 底边意图位−高', () => {
    const o = clampedBarOrigin(500, 300, W, H, 1000, 800);
    closeTo(o.x, 500 - W / 2);
    closeTo(o.y, 300 - H);
  });

  it('左越界：贴左边距', () => {
    const o = clampedBarOrigin(50, 300, W, H, 1000, 800);
    closeTo(o.x, 4); // margin=4
  });

  it('右越界：贴右边距', () => {
    const o = clampedBarOrigin(990, 300, W, H, 1000, 800);
    closeTo(o.x, 1000 - W - 4);
  });

  it('顶部越界：贴顶边距（锚点贴近 host 顶时横条不越界）', () => {
    const o = clampedBarOrigin(500, 10, W, H, 1000, 800);
    closeTo(o.y, 4);
  });

  it('底部越界：收进 host 底边距', () => {
    const o = clampedBarOrigin(500, 1000, W, H, 1000, 800);
    closeTo(o.y, 800 - H - 4);
  });

  it('锚点完全出视域（缩放平移飞出）：整体收进左上角可视域', () => {
    const o = clampedBarOrigin(-1000, -100, W, H, 1000, 800);
    closeTo(o.x, 4);
    closeTo(o.y, 4);
  });

  it('host 比横条还窄：left 收敛到 margin（maxLeft 下限兜底，不为负）', () => {
    const o = clampedBarOrigin(50, 300, W, H, 100, 800);
    closeTo(o.x, 4);
    expect(o.x).toBeGreaterThanOrEqual(0);
  });
});
