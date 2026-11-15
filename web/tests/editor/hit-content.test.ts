/**
 * 内容感知命中（2026-11-15 贴纸点击缺陷修复）契约测试。
 *
 * 缺陷（用户报告，生产在线）：命中判定打在贴纸显示矩形（=裁后内容 bbox）上，
 * bbox 内部的透明区（树冠间隙/bbox 角/2px PAD）也可点中——①点到物品周围空白
 * 也选中它；②相邻物品时先放（更近）物品的透明 bbox 区"挡住"后放物品内容的
 * 点击。根因：trimSprite 裁掉的是 bbox 外的留白，bbox 内的像素级透明仍按整矩
 * 形判定（constraints/geometry/faces.ts hitTestItem，vendored 引擎冻结不碰）。
 *
 * 修法契约（本文件锁定）：
 *  - hitTestItemContentAware：先用引擎 hitTestItem 取矩形语义候选（绘制序、
 *    旋转/翻转/提升全随引擎），再按该物品 sprite 的 alpha 掩膜（trimSprite
 *    加载期顺带产出，getSpriteHitMask）在命中点采样——透明点拒收并剔除该候
 *    选继续找下一层（引擎重复调用驱动，零引擎数学复制）；
 *  - 无掩膜（贴图未加载/trim 失败/色块轨）→ 矩形语义原样（与所画内容一致）；
 *  - billboard 旋转/翻转：内容坐标逆变换与引擎 hitTestItem 逐位同式；
 *  - decal 旋转：引擎矩形判定是旋转外接矩形（保守超集），掩膜采样按 R(−θ)
 *    逆映射回 UV 后再判定（顺带收紧超集空隙）；
 *  - yaw：设计上与命中正交（yaw.ts 等宽约束 ⇒ 外框/命中零影响），yawDeg 任意
 *    值下命中行为不变（掩膜采样在内容域，与条带位移无关）。
 *
 * mock 风格照 textures.test.ts：mock-dom + __injectTextureForTests 注入带
 * alpha 图案的合成 canvas（MockCtx 逐像素 fillRect）。
 */
import './helpers/mock-dom';
import { describe, expect, it } from 'vitest';
import {
  applyH,
  computeDrawOrder,
  deriveFaces,
  hitTestItem,
  runPipeline,
  type BillboardItem,
  type RenderPacket,
  type Scene,
} from '../../src/editor/constraints';
import { drawFrame, type RenderExtras } from '../../src/editor/renderer';
import {
  __clearHitMaskForTests,
  __injectTextureForTests,
  ensureSprite,
  getSpriteHitMask,
  initSprites,
} from '../../src/editor/textures';
import {
  billboardContentUV,
  hitTestItemContentAware,
  maskHasContent,
} from '../../src/editor/hit-content';
import {
  makeBillboardItem,
  makeGeometry,
  makeItem,
  makeScene,
} from '../constraints/fixtures/scene7';

/** 合成带 alpha 图案的 canvas：opaque(x,y)=true 的像素填不透明纯色，其余全透明 */
function patternCanvas(w: number, h: number, opaque: (x: number, y: number) => boolean): HTMLCanvasElement {
  const cv = document.createElement('canvas') as unknown as HTMLCanvasElement;
  cv.width = w;
  cv.height = h;
  const ctx = cv.getContext('2d')!;
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      if (!opaque(x, y)) continue;
      ctx.fillStyle = 'rgb(200, 30, 40)';
      ctx.fillRect(x, y, 1, 1);
    }
  }
  return cv;
}

/** 左半不透明（x < w/2）——bbox 右半全透明的典型贴纸（树冠 V 口同类） */
const leftHalf = (w: number, h: number) => patternCanvas(w, h, (x) => x < w / 2);
/** 右半不透明 */
const rightHalf = (w: number, h: number) => patternCanvas(w, h, (x) => x >= w / 2);
const fullyTransparent = (w: number, h: number) => patternCanvas(w, h, () => false);

const faces = deriveFaces(makeGeometry(), 'perspective');

/* ==================== textures 掩膜缓存契约 ==================== */

describe('getSpriteHitMask（trimSprite 顺带产出的 alpha 掩膜）', () => {
  it('注入左半不透明 canvas：掩膜左半有内容、右半无；全透明 canvas 全零', () => {
    __injectTextureForTests('m_left', leftHalf(100, 100));
    const mask = getSpriteHitMask('m_left');
    expect(mask).not.toBeNull();
    expect(mask!.gw).toBeGreaterThan(0);
    expect(mask!.gh).toBeGreaterThan(0);
    expect(maskHasContent(mask!, 0.25, 0.5)).toBe(true);
    expect(maskHasContent(mask!, 0.75, 0.5)).toBe(false);

    __injectTextureForTests('m_clear', fullyTransparent(60, 60));
    const clear = getSpriteHitMask('m_clear');
    expect(clear).not.toBeNull();
    expect(maskHasContent(clear!, 0.5, 0.5)).toBe(false);
    expect(maskHasContent(clear!, 0.1, 0.9)).toBe(false);
  });

  it('initSprites 换项目清空掩膜（与位图/宽高比同生命周期）', () => {
    __injectTextureForTests('m_left', leftHalf(100, 100));
    expect(getSpriteHitMask('m_left')).not.toBeNull();
    initSprites([]);
    expect(getSpriteHitMask('m_left')).toBeNull();
  });

  it('真实加载链（MockImage 纯色满幅）也产出全不透明掩膜', async () => {
    await initSprites([{ id: 's_solid', src: '/sprites/solid.png' }]);
    await ensureSprite('s_solid');
    const mask = getSpriteHitMask('s_solid');
    expect(mask).not.toBeNull();
    expect(maskHasContent(mask!, 0.5, 0.5)).toBe(true);
    expect(maskHasContent(mask!, 0.02, 0.98)).toBe(true);
  });

  it('__clearHitMaskForTests 清指定 id（零变化自证测试的操控口）', () => {
    __injectTextureForTests('m_left', leftHalf(100, 100));
    __clearHitMaskForTests('m_left');
    expect(getSpriteHitMask('m_left')).toBeNull();
  });
});

/* ==================== 内容感知命中契约 ==================== */

describe('hitTestItemContentAware（billboard 内容/透明区分）', () => {
  it('缺陷复现：引擎矩形命中在透明半区也返回物品（修复对象的现状锚点）', () => {
    __injectTextureForTests('a_left', leftHalf(100, 100));
    // 显示矩形 [150..250]×[100..200]（着地点 (200,200)、wPx=100、anchor 缺省
    // (0.5,1)）；点 (225,150) 落右半 = bbox 透明区
    const item = makeBillboardItem({ id: 'it_a', assetId: 'a_left', x: 200, y: 200, wPx: 100 });
    const scene = makeScene({ items: [item] });
    const order = computeDrawOrder(scene, faces);
    const p = { x: 225, y: 150 };
    expect(hitTestItem(p, scene, order, faces)).toBe('it_a'); // 矩形语义：现状命中
    expect(hitTestItemContentAware(p, scene, order, faces)).toBeNull(); // 修复后：透明区不命中
  });

  it('内容区点击 → 命中；bbox 外 → null（矩形语义两端不变）', () => {
    __injectTextureForTests('a_left', leftHalf(100, 100));
    const item = makeBillboardItem({ id: 'it_a', assetId: 'a_left', x: 200, y: 200, wPx: 100 });
    const scene = makeScene({ items: [item] });
    const order = computeDrawOrder(scene, faces);
    expect(hitTestItemContentAware({ x: 175, y: 150 }, scene, order, faces)).toBe('it_a');
    expect(hitTestItemContentAware({ x: 100, y: 150 }, scene, order, faces)).toBeNull();
  });

  it('核心场景：更近物品的透明 bbox 压住后放物品内容 → 点内容命中后放物品', () => {
    // A（更近，y=210）：左半内容贴纸，透明右半 x∈[200,250]
    // B（稍远，y=200）：左半内容贴纸，显示矩形 [200..300]×[100..200]，内容带 x∈[200,250]
    // 点 (225,150)：在 A 矩形（透明区）∩ B 内容带 —— 用户看到 B 的内容
    __injectTextureForTests('a_left', leftHalf(100, 100));
    __injectTextureForTests('b_left', leftHalf(100, 100));
    const a = makeBillboardItem({ id: 'it_a', assetId: 'a_left', x: 200, y: 210, wPx: 100 });
    const b = makeBillboardItem({ id: 'it_b', assetId: 'b_left', x: 250, y: 200, wPx: 100 });
    const scene = makeScene({ items: [a, b] });
    const order = computeDrawOrder(scene, faces);
    const p = { x: 225, y: 150 };
    expect(hitTestItem(p, scene, order, faces)).toBe('it_a'); // 现状：被 A 透明边吃掉
    expect(hitTestItemContentAware(p, scene, order, faces)).toBe('it_b'); // 修复：命中 B 内容
  });

  it('全透明件（极端）：矩形内任意点不命中任何物品', () => {
    __injectTextureForTests('c_clear', fullyTransparent(60, 60));
    const item = makeBillboardItem({ id: 'it_c', assetId: 'c_clear', x: 300, y: 300, wPx: 100 });
    const scene = makeScene({ items: [item] });
    const order = computeDrawOrder(scene, faces);
    const p = { x: 300, y: 250 };
    expect(hitTestItem(p, scene, order, faces)).toBe('it_c'); // 矩形语义现状
    expect(hitTestItemContentAware(p, scene, order, faces)).toBeNull();
  });

  it('旋转 90°：内容带随旋转迁移，逆变换映射正确（透明区仍不命中）', () => {
    __injectTextureForTests('d_left', leftHalf(100, 100));
    // 着地点 (200,200)、wPx=100、rotationDeg=90：bitmap (u,v) → 世界
    // (300−v, 150+u)（drawItemBillboard 变换路径同式推得）——内容带 u<50 显示在
    // 世界 y∈[150,200)，透明带 y∈[200,250)，x∈(200,300]
    const item = makeBillboardItem({
      id: 'it_d',
      assetId: 'd_left',
      x: 200,
      y: 200,
      wPx: 100,
      rotationDeg: 90,
    });
    const scene = makeScene({ items: [item] });
    const order = computeDrawOrder(scene, faces);
    expect(hitTestItemContentAware({ x: 250, y: 170 }, scene, order, faces)).toBe('it_d'); // 内容带
    expect(hitTestItemContentAware({ x: 250, y: 220 }, scene, order, faces)).toBeNull(); // 透明带
  });

  it('yaw 件：yawDeg≠0 与命中正交（等宽约束设计——内容/透明判定不因 yaw 改变）', () => {
    __injectTextureForTests('e_left', leftHalf(100, 100));
    const item = makeBillboardItem({
      id: 'it_e',
      assetId: 'e_left',
      x: 200,
      y: 200,
      wPx: 100,
      yawDeg: 15,
    });
    const scene = makeScene({ items: [item] });
    const order = computeDrawOrder(scene, faces);
    expect(hitTestItemContentAware({ x: 175, y: 150 }, scene, order, faces)).toBe('it_e');
    expect(hitTestItemContentAware({ x: 225, y: 150 }, scene, order, faces)).toBeNull();
  });

  it('无掩膜（贴图未加载/色块轨）：矩形语义原样保留', () => {
    // 不注入 'ghost' 纹理 → 无掩膜 → 矩形命中照旧（画的是色块矩形，所见即所点）
    const item = makeBillboardItem({ id: 'it_g', assetId: 'ghost', x: 200, y: 200, wPx: 100 });
    const scene = makeScene({ items: [item] });
    const order = computeDrawOrder(scene, faces);
    expect(hitTestItemContentAware({ x: 225, y: 150 }, scene, order, faces)).toBe('it_g');
    expect(hitTestItemContentAware({ x: 100, y: 150 }, scene, order, faces)).toBeNull();
  });
});

describe('hitTestItemContentAware（decal 内容/透明区分）', () => {
  it('墙面 decal：UV 内容带命中、透明带不命中', () => {
    __injectTextureForTests('f_left', leftHalf(100, 100));
    const item = makeItem({ id: 'it_w', assetId: 'f_left', faceId: 'A', u: 0.2, v: 0.3, w: 0.3, h: 0.3 });
    const scene = makeScene({ items: [item] });
    const order = computeDrawOrder(scene, faces);
    // UV (0.3,0.45)：cx=(0.3−0.2)/0.3≈0.33 → 内容；(0.45,0.45)：cx≈0.83 → 透明
    const toPx = (u: number, v: number): { x: number; y: number } => {
      const r = applyH(faces.A.h, u, v);
      return { x: r.x, y: r.y };
    };
    expect(hitTestItemContentAware(toPx(0.3, 0.45), scene, order, faces)).toBe('it_w');
    expect(hitTestItemContentAware(toPx(0.45, 0.45), scene, order, faces)).toBeNull();
  });
});

describe('billboardContentUV（内容归一坐标逆映射）', () => {
  it('缺省位姿：矩形内点映射 [0,1]²，与 anchor/lift/翻转语义一致', () => {
    const base: BillboardItem = {
      id: 'it_uv',
      assetId: 'x',
      renderMode: 'billboard',
      x: 200,
      y: 200,
      wPx: 100,
    };
    expect(billboardContentUV(base, { x: 150, y: 100 })).toEqual({ cx: 0, cy: 0 }); // 左上角
    expect(billboardContentUV(base, { x: 200, y: 200 })).toEqual({ cx: 0.5, cy: 1 }); // 着地点=底边中点
    const flipped: BillboardItem = { ...base, flipX: true };
    // 翻转后显示矩形不动（anchorX=0.5 对称）但**内容镜像**：显示右缘点对应内容左缘
    expect(billboardContentUV(flipped, { x: 250, y: 200 })).toEqual({ cx: 0, cy: 1 });
    const lifted: BillboardItem = { ...base, liftPx: 30 };
    expect(billboardContentUV(lifted, { x: 200, y: 170 })).toEqual({ cx: 0.5, cy: 1 });
    // 【非对称锚 + 翻转】正向渲染 p.x = x + axEff·w − u（内容镜像），逆解 u =
    // x − p.x + axEff·w——锚点任意值下精确（锁定 shortcut 只对 anchorX=0.5 成立的旧写法）
    const asymFlipped: BillboardItem = { ...base, anchorX: 0.2, flipX: true };
    // axEff=0.8 → 显示矩形 [192,292]；显示左缘点 192 → 内容 u = 200−192+0.8·100 = 88 → cx=0.88
    expect(billboardContentUV(asymFlipped, { x: 192, y: 200 })).toEqual({ cx: 0.88, cy: 1 });
    const asym: BillboardItem = { ...base, anchorX: 0.2 };
    // 未翻转：显示矩形 [180,280]；左缘点 180 → u = 180−180 = 0 → cx=0
    expect(billboardContentUV(asym, { x: 180, y: 200 })).toEqual({ cx: 0, cy: 1 });
  });
});

/* ==================== 视觉零变化自证 ==================== */

describe('视觉零变化：掩膜不参与渲染（drawFrame 逐字节一致）', () => {
  const extras: RenderExtras = {
    pendingFaceId: null,
    pendingDenied: false,
    handleTargetId: null,
    gesturePreview: null,
  };

  function renderSceneToCanvas(): { ctx: ReturnType<NonNullable<HTMLCanvasElement['getContext']>>; bytes: Uint8ClampedArray } {
    const cv = document.createElement('canvas') as unknown as HTMLCanvasElement;
    cv.width = 400;
    cv.height = 300;
    const ctx = cv.getContext('2d')!;
    const item = makeBillboardItem({ id: 'it_a', assetId: 'a_left', x: 200, y: 280, wPx: 100 });
    const scene: Scene = makeScene({ items: [item] });
    const fs = deriveFaces(scene.geometry, 'perspective');
    const result = runPipeline(
      { scene, faces: fs, drag: null, options: { snapEnabled: false } },
      { seq: 0, scene },
    );
    const packet: RenderPacket = result.render;
    drawFrame(ctx, packet, fs, scene, extras, { scale: 0.3, offsetX: 10, offsetY: 5 }, 1);
    return { ctx, bytes: Uint8ClampedArray.from((ctx as unknown as { buf: Uint8ClampedArray }).buf) };
  }

  it('同输入两次渲染逐字节一致（确定性基线）', () => {
    __injectTextureForTests('a_left', leftHalf(100, 100));
    const a = renderSceneToCanvas();
    const b = renderSceneToCanvas();
    expect(a.bytes.some((v) => v > 0)).toBe(true); // 帧非空（贴图真画上了）
    expect(a.bytes).toEqual(b.bytes);
  });

  it('掩膜在/不在缓存：渲染输出逐字节一致（掩膜是纯命中侧数据）', () => {
    __injectTextureForTests('a_left', leftHalf(100, 100));
    const withMask = renderSceneToCanvas();
    __clearHitMaskForTests('a_left');
    const withoutMask = renderSceneToCanvas();
    expect(withMask.bytes).toEqual(withoutMask.bytes);
  });
});
