/**
 * injectExportTextures —— 导出测试套共享的纹理注入 helper（2026-11-11）。
 *
 * 背景：export.ts 上线 assertSceneTexturesLoaded（灰图出口硬堵，works 灰块
 * 事故根因修复）后，"不喂清单 → 色块轨导出"的旧测试契约失效——场景引用的
 * sprite 落定后必须有真实纹理。生产链路由 ensureSprite 按清单 fetch（测试
 * 环境无网络资源）；本 helper 走 textures.ts 的测试注入口把小合成 canvas
 * 直灌 spriteCache，导出管线全程消费真实纹理轨（drawFrame 与生产同路）。
 *
 * 用法：beforeAll 里 `injectExportTextures(['asset_a', 'asset_b'])`。
 */
import { __injectTextureForTests } from '../../src/editor/textures';

export function injectExportTextures(assetIds: readonly string[]): void {
  if (typeof document === 'undefined') {
    throw new Error('injectExportTextures 需要 DOM 环境（canvas）；检查 vitest 配置');
  }
  // 逐件宽高比：trimSprite 实测 aspect 会覆盖场景手写 aspectPx（textures.ts
  // getSpriteAspect 契约）——注入方形 canvas 会把几何改掉，下游排版/游程
  // 断言全歪。这里按测试场景的手写 aspectPx 造同比例 canvas（aspectPx: 宽/高）。
  const aspectOf: Record<string, number> = {
    asset_furn_sideboard: 433 / 546,
    asset_furn_shelf: 0.8,
    asset_furn_plant: 0.75,
    asset_furn_chair: 1.1,
    asset_furn_giant: 1.5,
  };
  for (const id of assetIds) {
    const cv = document.createElement('canvas');
    const aspect = aspectOf[id] ?? 1;
    cv.width = 40;
    cv.height = Math.max(2, Math.round(40 / aspect));
    const ctx = cv.getContext('2d');
    if (ctx === null) throw new Error('2d context 不可用');
    // 满幅纯色（每件自己的 preset 色）：必须单色满幅——mock-dom 的 4 参
    // drawImage 只采源 (0,0) 单像素平铺、9 参逐像素真缩放，两条路径对
    // 「单色满幅」产物一致；一旦掺第二种颜色（如早期的斜线装饰），9 参
    // 路径会把异色带进切图，污染其他贴纸的同名色游程断言（2026-11-11
    // export-paper 两例几何断言失败的根因）。色值表 = 各测试 LIBRARY 的
    // preset 色（避开奶油边 #FAEFD2 与纯白/纯黑/格线灰）。
    const colorOf: Record<string, string> = {
      asset_furn_sideboard: '#8B5A2B',
      asset_furn_shelf: '#4A7EBB',
      asset_furn_plant: '#3F7F4F',
      asset_furn_chair: '#B0544A',
      asset_furn_giant: '#705089',
    };
    ctx.fillStyle = colorOf[id] ?? '#8B5A2B';
    ctx.fillRect(0, 0, cv.width, cv.height);
    __injectTextureForTests(id, cv);
  }
}
