/**
 * 作品（gallery）DTO 与契约类型（docs/12 §5.3/§5.6）。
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

/** /assets/works/index.json 的一条作品元数据（列表卡与首页精选卡共用）。 */
export interface WorkListItem {
  /** URL slug：/gallery/<slug>，同时是 /assets/works/<slug>/ 目录名。 */
  slug: string;
  title: string;
  /** 展示署名（默认昵称化，如「小屋玩家#后4位」；不绑真实身份）。 */
  author: string;
  tags: string[];
  remixCount: number;
  /** 封面图（1280×720 的 full.png 缩 720w WebP，保透明）。 */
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
  /** ProjectDoc URL：remix CTA 直接 `/editor?project=<projectDocUrl>`。 */
  projectDocUrl: string;
  /** 成品大图（1280×720）。 */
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
