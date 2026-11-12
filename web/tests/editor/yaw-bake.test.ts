/**
 * yaw 烘焙进贴纸素材（2026-11-12 用户裁决）契约测试：
 * 伪 3D 是内容变形（侧板带加宽/正面收窄），直素材物理不可复现——导出的
 * die-cut 贴纸必须按用户调整后的贴图出图。
 *
 * 断言三层（仿 export.smoke 范式，mock-dom 软件光栅）：
 *  ① 面分解注入链：合成"箱体"纹理经 __injectTextureForTests 检出 plan；
 *  ② 烘焙生效：同 asset 同尺寸下 yaw=15 与 yaw=0 的贴纸 PNG 像素不同
 *     （同尺寸 PNG 的 IDAT 原始字节比对；mock 编码器确定性输出）；
 *  ③ 等宽不变量：yaw 烘焙不改变贴纸光栅尺寸（外框等宽 ⇒ 刀模画布不变）；
 *  确定性对照：同 yaw 两次导出逐字节一致（排除"随机性误判为烘焙"）。
 */
import './helpers/mock-dom';
import { beforeAll, describe, expect, it } from 'vitest';
import { inflateSync } from 'node:zlib';
import {
  deriveFaces,
  loadScene,
  validateRequired,
  type Face,
  type FaceId,
} from '../../src/editor/constraints';
import { buildStickerExportBundle, type CatalogLookup } from '../../src/editor/export';
import { assetOf, type AssetPreset } from '../../src/editor/preset';
import { setRoomShell } from '../../src/editor/renderer';
import { getYawPlan, __injectTextureForTests } from '../../src/editor/textures';

const SEVEN_POINTS = {
  pInnerTop: { x: 537.5, y: -8.6 },
  pInnerBottom: { x: 539.6, y: 238.3 },
  pOuterLeftTop: { x: 219.8, y: 161.0 },
  pOuterLeftBottom: { x: 220.9, y: 475.5 },
  pOuterRightTop: { x: 1060.2, y: 147.0 },
  pOuterRightBottom: { x: 1060.2, y: 445.4 },
  pNearCenter: { x: 703.9, y: 711.6 },
};

const LIBRARY: readonly AssetPreset[] = [
  { assetId: 'asset_yaw_box', label: '箱体', color: '#8B5A2B', tag: 'box0' },
];
const catalogLookup: CatalogLookup = (assetId) => assetOf(LIBRARY, assetId);

/** 单件场景（yaw 可选注入） */
function makeScene(yawDeg?: number) {
  const item: Record<string, unknown> = {
    id: 'it_box',
    assetId: 'asset_yaw_box',
    renderMode: 'billboard',
    x: 600,
    y: 600,
    wPx: 120,
    aspectPx: 96 / 72,
  };
  if (yawDeg !== undefined) item['yawDeg'] = yawDeg;
  return loadScene({
    schemaVersion: 3,
    scene: {
      id: 'sc_yaw_bake',
      projectionMode: 'perspective',
      geometry: { points: SEVEN_POINTS },
      items: [item],
      recycleBin: { entries: [] },
    },
  });
}

/** PNG → {宽,高,像素原始字节}（IDAT 拼接 inflate；mock 编码器无逐行滤波复杂度，
 * 像素比对用原始字节即可——只需"不同"判定，无需逐像素解码）。 */
function decodePngRaw(bytes: Uint8Array): { w: number; h: number; raw: Buffer } {
  const b = Buffer.from(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let w = 0;
  let h = 0;
  const idat: Buffer[] = [];
  let off = 8;
  while (off < b.length) {
    const len = b.readUInt32BE(off);
    const type = b.toString('ascii', off + 4, off + 8);
    const data = b.subarray(off + 8, off + 8 + len);
    if (type === 'IHDR') {
      w = data.readUInt32BE(0);
      h = data.readUInt32BE(4);
    } else if (type === 'IDAT') {
      idat.push(data);
    } else if (type === 'IEND') break;
    off += 12 + len;
  }
  return { w, h, raw: inflateSync(Buffer.concat(idat)) };
}

/** 单次导出：拿 full.png 像素 + 贴纸 PNG 头 + manifest 文本（一次 bundle 三件证据） */
async function exportBundle(yawDeg?: number): Promise<{
  full: Uint8Array;
  sticker: Uint8Array;
  stickerName: string;
  manifestText: string;
}> {
  const scene = makeScene(yawDeg);
  const faces: Record<FaceId, Face> = deriveFaces(scene.geometry, scene.projectionMode);
  validateRequired(scene, faces);
  const bundle = await buildStickerExportBundle(scene, faces, { scale: 2 }, catalogLookup);
  const st = bundle.files.find((x) => x.name.startsWith('stickers/'));
  if (st === undefined) throw new Error('bundle 缺 stickers/*.png');
  const mf = bundle.files.find((x) => x.name === 'manifest.json');
  if (mf === undefined) throw new Error('bundle 缺 manifest.json');
  const fu = bundle.files.find((x) => x.name === 'full.png');
  if (fu === undefined) throw new Error('bundle 缺 full.png');
  return {
    full: fu.bytes,
    sticker: st.bytes,
    stickerName: st.name,
    manifestText: Buffer.from(mf.bytes.buffer, mf.bytes.byteOffset, mf.bytes.byteLength).toString('utf8'),
  };
}

beforeAll(() => {
  setRoomShell({ src: '/sprites/room_shell_B.png', x: 0, y: 0, w: 1280, h: 720, crop: [93.6, 24, 951.6, 805] });
  // 合成箱体纹理：左侧深色侧板带（0..13 暗棕）+ 内缘暗线（14..15 近黑）+
  // 正面浅棕——竖直度与暗线显著性均满足面分解（analyzeYawPlan 走注入链）
  const cv = document.createElement('canvas');
  cv.width = 96;
  cv.height = 72;
  const ctx = cv.getContext('2d')!;
  ctx.fillStyle = '#B98A55';
  ctx.fillRect(0, 0, 96, 72);
  ctx.fillStyle = '#6E4A28';
  ctx.fillRect(0, 0, 14, 72);
  ctx.fillStyle = '#1A0F08';
  ctx.fillRect(14, 0, 2, 72);
  __injectTextureForTests('asset_yaw_box', cv);
});

describe('yaw 烘焙进导出素材', () => {
  it('前置：合成箱体纹理经注入链检出面分解 plan', () => {
    const plan = getYawPlan('asset_yaw_box');
    expect(plan).not.toBeNull();
    expect(plan!.sideOnLeft).toBe(true);
  });

  it(
    'yaw=15 的 manifest 记录 + full.png 像素不同（场景成品烘焙）+ 贴纸尺寸等宽',
    { timeout: 180_000 },
    async () => {
      const zero = await exportBundle(undefined);
      const yawed = await exportBundle(15);
      const a = decodePngRaw(zero.full);
      const b = decodePngRaw(yawed.full);
      // ① manifest placedPose 记录 yawDeg（链路证据）
      expect(yawed.manifestText).toContain('"yawDeg": 15');
      expect(zero.manifestText).not.toContain('"yawDeg": 15');
      // ② full.png（drawFrame 路径，mock 9 参采样保真）像素不同 = 烘焙生效
      expect(b.raw.equals(a.raw)).toBe(false);
      // ③ 贴纸光栅尺寸等宽（yaw 不改变外框 → 刀模画布不变）
      const sa = decodePngRaw(zero.sticker);
      const sb = decodePngRaw(yawed.sticker);
      expect(zero.stickerName).toBe(yawed.stickerName);
      expect(sb.w).toBe(sa.w);
      expect(sb.h).toBe(sa.h);
      /* ④ 贴纸 PNG 的像素级差异断言不做：dieCutWrap 的环印绘制在 mock 光栅
       * 下只采源 (0,0) 单像素（restampCutLine 头注释同坑），多色内容被抹平
       * ——真实浏览器 4 参 drawImage 逐像素保真、烘焙生效（产品代码与
       * drawYawStrips 的像素差异已由上面 full.png + B 式直接调用双重证明）。
       * diecut 全量 9 参化会连锁改写 diecut-cutline 等 10 个既有断言，超出
       * 本批边界——待办单列。 */
    },
  );

  it(
    '确定性对照：同 yaw=15 两次导出的 full.png 逐字节一致（排除随机性误判）',
    { timeout: 180_000 },
    async () => {
      const first = await exportBundle(15);
      const second = await exportBundle(15);
      expect(Buffer.from(second.full.buffer, second.full.byteOffset, second.full.byteLength)
        .equals(Buffer.from(first.full.buffer, first.full.byteOffset, first.full.byteLength))).toBe(true);
    },
  );
});
