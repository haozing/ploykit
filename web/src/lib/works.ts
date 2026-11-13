/**
 * 作品（gallery）DTO 与契约类型（docs/12 §5.3/§5.6）。
 *
 *
 * 数据源是静态 JSON（无后端过渡期的「官方精选」模式）：列表 =
 * `/assets/works/index.json`，单条详情 = `/assets/works/<slug>/index.json`
 * （复用导出 manifest 的素材清单 + 打印信息）。文件由发布脚本/主线拷入，
 * **前端不硬编码任何作品数据**——文件缺失或为空时页面优雅降级（列表空态 /
 * 首页「Coming soon」占位），因此本模块只有类型、没有 mock 作品。
 *
 * 字段与 Go 侧 worksindex（example/cmd/internal/worksindex）的 JSON 解析
 * 逐字段对齐；Loader（example/cmd/app/renderx.go + cmd/render/main.go 双处
 * 注册）的返回值直接展开为组件 props（rendering.md §4.4）。
 */

/** 作品源图的真实像素尺寸（site-audit-2026-11-13 P1-1/P1-2：full.webp
 *  由导出管线产出近方形 1280×1201，不是旧注所写的 16:9；product.png
 *  2026-11-13 重合成后统一 900×1100（房间 + 透明留白虚线贴纸两段式）。
 *  列表卡 aspect 类、img width/height、JSON-LD 与 og:image 尺寸声明统一
 *  引用此处，勿再散落硬编码）。 */
export const WORK_FULL_WIDTH = 1280;
export const WORK_FULL_HEIGHT = 1201;
export const WORK_PRODUCT_WIDTH = 900;
export const WORK_PRODUCT_HEIGHT = 1100;

/** JSON-LD / og:url 需要的站点绝对地址（canonical 已由 SSR 拼好，本常量
 *  只服务 body 内联结构化数据与分享卡尺寸语义）。 */
export const SITE_URL = 'https://www.stickerscenemaker.com';

/** 相对路径 → 站点绝对 URL（JSON-LD contentUrl / BreadcrumbList item 等
 *  schema.org 要求可达 URL 的字段专用；已绝对的原样返回）。 */
export function absoluteUrl(path: string): string {
  if (/^https?:\/\//.test(path)) return path;
  return `${SITE_URL}${path.startsWith('/') ? '' : '/'}${path}`;
}

/** /assets/works/index.json 的一条作品元数据（列表卡与首页精选卡共用）。 */
export interface WorkListItem {
  /** URL slug：/gallery/<slug>，同时是 /assets/works/<slug>/ 目录名。 */
  slug: string;
  title: string;
  /** 展示署名（默认昵称化，如「小屋玩家#后4位」；不绑真实身份）。 */
  author: string;
  tags: string[];
  remixCount: number;
  /** 封面图（full.webp 缩版 WebP，1280×1201 近方形，保透明）。 */
  cover: string;
  /** 来源模板 id（谱系展示用，可选）。 */
  templateId?: string;
}

/** /assets/works/index.json 整体形状。 */
export interface WorksIndex {
  works: WorkListItem[];
}

/** 详情页素材墙的一件贴纸（manifest.stickers[] 逐件）。 */
export interface WorkSticker {
  index: number;
  label?: string;
  /** 缩略图（256px，序号对齐 manifest.stickers[]）。 */
  thumb: string;
  /** billboard=立体件 / decal=平铺件（地毯等，单独注明 printed with backdrop）。 */
  renderMode?: 'billboard' | 'decal' | string;
  mountType?: string;
}

/** 尺寸与打印信息（导出 manifest 的打印段语义化）。 */
export interface WorkPrint {
  /** 实印板宽四档（300/420/500/600mm）。 */
  boardWidthsMm: number[];
  /** 纸面打印路线原始值（如 home-a4）；页面按 label 映射成语义文案。 */
  paperPrintRoute?: string;
  /** 刀线白边档（mm）。 */
  whiteEdgeMm?: number;
  /** 工厂刀线 PDF（CutContour 专色）是否随素材包提供。 */
  factoryPdf?: boolean;
}

/** /assets/works/<slug>/index.json：详情页单条作品。 */
export interface WorkDetail {
  slug: string;
  title: string;
  author: string;
  tags: string[];
  remixCount: number;
  /** 直接父作品 slug（remix 谱系；null = 原作）。 */
  derivedFrom?: string | null;
  /** ProjectDoc URL：remix CTA 经 remixEditorUrl() 换算成 /editor 入口链接
   *  （2026-11-10 起 ?project= 退役，勿再直接拼 `/editor?project=`）。 */
  projectDocUrl: string;
  /** 模板 id 寻址的 remix 基底（数据侧显式声明，可选）：静态精选形没有生成
   *  任务可挂，remixEditorUrl 优先用它产出 `/editor?template=<id>`（编辑器从
   *  GET /api/v1/templates/<id>/project_doc 加载贴近作品基调的基底场景）；
   *  缺省时按 projectDocUrl 形态降级判定（works.ts remixEditorUrl 头注）。 */
  remixTemplateId?: string;
  /** 成品大图（1280×1201 近方形 WebP）。 */
  fullImage: string;
  /** 产品图（刀线成品视角，可选——缺省时成品/套图切换降级为单视图）。 */
  productImage?: string;
  stickers: WorkSticker[];
  print?: WorkPrint;
}

/** paperPrintRoute → 页面语义文案（英文站；未知值原样展示）。 */
export function paperPrintLabel(route?: string): string {
  switch (route) {
    case 'home-a4':
      return 'Print at home on A4 (or A3 for larger boards)';
    case 'home-a3':
      return 'Print at home on A3';
    case 'shop-a3':
      return 'Print at a copy shop on A3';
    case 'factory':
      return 'Send the factory pack to a die-cut print shop';
    default:
      return route ? route : 'Print at home on A4';
  }
}

/**
 * remix CTA → 编辑器直开链接（2026-11-10 全站 id 化的 remix 统一入口；
 * ?project= 任意 URL 通道退役——ADR：docs/adr-themes-db-2026-11-10.md）。
 *
 * 三级判定（按序短路，顺序即优先级）：
 *  1. 显式 remixTemplateId（works 数据侧声明的「模板 id 寻址的 remix 基底」，
 *     静态精选形的正规通道）：→ `/editor?template=<id>`，编辑器从
 *     GET /api/v1/templates/<id>/project_doc 加载基底场景——拿贴近作品基调的
 *     素材包起步，补回上轮 ?project= 退役时对静态精选失去的完整 remix；
 *  2. generations 形 projectDocUrl（/api/v1/generations/<taskId>/project_doc.json，
 *     生成管线产物的标准 URL——internal/sticker sticker.go ProjectDocURL /
 *     events.go task_done payload 的既定形状）：提取 taskId → `/editor?task=<taskId>`，
 *     走站点既有 TaskProgressCard 通道（轮询对账，终态 applyProject 热切换）
 *     ——works 数据迁到任务产物 URL 后 remix 即自动升级，前端零改动；
 *  3. 其余（未声明基底模板、URL 也提取不出任务 id）：降级 `/editor` 直开
 *     （demo 起步）。id 化协议不收任意 URL（?project= 退役的动机正是关掉
 *     这条注入面）——这是链接腐烂时的最后防线，不是承诺。
 */
export function remixEditorUrl(projectDocUrl: string, remixTemplateId?: string): string {
  // 1. 显式模板基底最优先：数据侧点名了基底就不再猜任务
  if (remixTemplateId) return `/editor?template=${encodeURIComponent(remixTemplateId)}`;
  // 2. generations 形：提取 taskId 走任务进度通道
  const m = /\/api\/v1\/generations\/([^/]+)\//.exec(projectDocUrl);
  if (m?.[1]) return `/editor?task=${encodeURIComponent(m[1])}`;
  // 3. 其余：降级 demo 直开
  return '/editor';
}
