/**
 * 博客正文图片的尺寸注册表（2026-11-17 渲染器扩展批）。
 *
 * 为什么需要它：markdown 的 `![alt](src)` 语法不携带像素尺寸，而 `<img>` 缺
 * width/height 会让浏览器在图片到达前按 0 高排版 → 加载时整页跳动（CLS）。
 * 渲染层是纯函数、不能在 SSR 沙箱里测量图片，所以尺寸必须是**声明式常量**。
 *
 * 两类来源：
 *   1. 模板资产（/templates/<id>/*.webp）——真实产品产出，尺寸由导出管线固定；
 *   2. 博客自有资产（/blog/<slug>/*.webp）——将来新增时的落位约定（public 下
 *      目录随正文一起入库，缓存走 frontend.go 的 7 天 blob TTL，换图请换文件名）。
 *
 * 纪律：src 是**伺服路径**而不是文件系统路径，与正文里写的字面量逐字对齐；
 * 未登记的 src 仍会渲染（只是不带尺寸），但 tests/blog-content.test.ts 有守漂移
 * 断言要求正文引用的每个 src 都在本表里——新增图片必须在此登记尺寸。
 */
import type { Block } from './blogContent';

export interface BlogImageMeta {  width: number;
  height: number;
  /** 无障碍说明（图注落位）；与正文 alt 同源，此处只做渲染层的兜底。 */
  caption?: string;
}

export const BLOG_IMAGES: Record<string, BlogImageMeta> = {
  // ---- 模板资产：how-to 教程文（真实导出管线产出，非 AI 生图） ----
  // 商品展示卡（2026-11-17 C2 定稿：微暖底 + 成品造景 + 背景壳 +
  // 全件白边贴纸 + 柔影），produce.build_export_preview 本地合成。
  '/templates/room_shell_A/export-preview.webp': { width: 900, height: 1288 },
  // 真实导出纸样：贴纸 + 浅灰虚线裁切线。
  '/templates/room_shell_A/print-sheet.webp': { width: 1200, height: 1280 },
  // AI 平铺纸样（纸上的房间 + 贴纸 + 虚线），「过程」叙事用图。
  '/templates/room_shell_A/showcase.webp': { width: 1280, height: 960 },

  // ---- 模板资产：popsicle nativity 教程文 ----
  '/templates/room_shell_nativity/print-sheet.webp': { width: 1200, height: 1280 },
  // 成品造景（AI 设计的贴纸场景本身，不是实体木棍成品——图注不得暗示后者）。
  '/templates/room_shell_nativity/scene.webp': { width: 1280, height: 960 },
};

/** src → 尺寸；未登记返回 undefined（渲染层降级为不带 width/height 的 img）。 */
export function blogImageMeta(src: string): BlogImageMeta | undefined {
  return BLOG_IMAGES[src];
}

/** 正文里第一张已登记尺寸的图片——详情页 og:image / JSON-LD ImageObject 的
 *  首选来源（真实文章配图比站点通用分享卡更贴题）。 */
export function firstBlogImage(blocks: Block[]): (BlogImageMeta & { src: string }) | null {
  for (const b of blocks) {
    if (b.kind !== 'image') continue;
    const meta = blogImageMeta(b.src);
    if (meta) return { src: b.src, ...meta };
  }
  return null;
}
