/**
 * 模板 DTO 与 mock 兜底（docs/09-tool-site-dev-plan.md §6）。
 *
 * 为什么独立成模块而不是写在页面里：TemplatePickPage 与 TemplateLandingPage
 * 消费同一份类型与兜底数据——「共享规则不进页面」（rendering.md §2.2：从页面
 * 模块 import 一个值会把整页拖进对方的 chunk）。
 *
 * 字段与 Go 侧 sticker.templateListDTO（example/internal/sticker/templates.go）
 * 逐字段一致；Loader（集成阶段注册，example/cmd/app/renderx.go）的返回值
 * 直接展开为本组件 props（rendering.md §4.4：loader 返回值 = props 本身）。
 *
 * 2026-11-08 语言裁决（SEO 审计）：模板域全面英文化——name 即词位载体
 * （选词文档 §6.3：每个模板 = 一条英文长尾词 landing page，name 用目标词
 * 命名，如 "Warm Cabin Sticker Scene"），正文文案表同英文。
 */

/** 一个面的槽位定义（slots 为兼容字段保留；张数事实源 = template.json 的 sheets（5×6=30），docs/09 D4）。 */
export interface TemplateFaceSpec {
  slots: number;
}

/** GET /api/v1/templates 的单条模板（§6 schema）。 */
export interface TemplateInfo {
  id: string;
  name: string;
  previewUrl: string;
  faces: Record<string, TemplateFaceSpec>;
}

/** GET /api/v1/templates 的整体响应。 */
export interface TemplateListResponse {
  templates: TemplateInfo[];
}

/**
 * 卡片缩略图（scene-card.webp，560×420）：列表页/首页模板卡专用。
 * 显示尺寸约 273px 宽，2x retina 下 546px 够用——原来卡片直接吃
 * 1280×960 的 scene.webp（107–218KB/张），Lighthouse「Improve image
 * delivery」实测该页可省 1.3MB。hero 与大图仍用 sceneUrl。
 */
export function sceneCardUrl(id: string): string {
  return `/templates/${id}/scene-card.webp`;
}

/**
 * 完整造景主图（scene.webp，1280×960）：房间装满家具/人物的 AI 成品造景，
 * 模板页 hero 与首页 hero 的「成品长什么样」叙事。与 showcase（平铺纸样）分工：
 *   scene    = 你造出来的成品（结果）
 *   showcase = 打印出来的一张张纸（过程）
 *   print-sheet = 真实导出预览（贴纸 + 虚线刀线）
 */
export function sceneUrl(id: string): string {
  return `/templates/${id}/scene.webp`;
}

/**
 * 营销主图（showcase.webp，1280×960）：AI 平铺纸样——纸上的房间 + 贴纸 + 虚线。
 * 与 previewUrl（裸壳，编辑器/旧消费者语义）分开——前端按 t.id 直接拼路径，
 * 不动 Go DTO / DB previewUrl。
 */
export function showcaseUrl(id: string): string {
  return `/templates/${id}/showcase.webp`;
}

/**
 * 商品展示卡（export-preview.webp，恒定 900×1288）：营销视角的贴纸商品卡——
 * 微暖底、左上成品造景、右上背景壳、下方全部 pack 件（die-cut 白边 + 柔影）、
 * 右下 "N stickers"。由 tmp/themes-batch/produce.py 的 build_export_preview()
 * 本地合成（13 套统一重导走 tmp/dock-unify/regen_previews.py）。
 * 注意：虚线裁切线只在真实导出/打印纸（print-sheet.webp 与编辑器导出），
 * 本卡是商品展示视角，无裁切线（2026-11-17 C2 定稿）。
 */
export function exportPreviewUrl(id: string): string {
  return `/templates/${id}/export-preview.webp`;
}

/** 真实导出预览纸样（print-sheet.webp，1200×1280；模板页 What you print 段）。 */
export function printSheetUrl(id: string): string {
  return `/templates/${id}/print-sheet.webp`;
}

/**
 * 模板资产 URL 归一（2026-11-13 修「What's inside 破图」）：themes 表里内置模板
 * 的 project_doc 仍是 2026-11-11 WebP 化之前的 .png 引用
 * （`/templates/<id>/pack/piece-NN.png`），而伺服面只有 .webp（构建期全量转码，
 * PNG 已退场）→ 详情页贴纸网格 30 张全 404。编辑器侧 normalize 早就有同款迁移
 * （editor/project.ts migrateTemplateSrc），营销页读同一份 project_doc，必须
 * 用同一条规则；幂等，键控 /templates/ 前缀（/uploads、/sprites 不受影响）。
 */
export function normalizeTemplateSrc(src: string): string {
  if (src.startsWith('/templates/') && src.endsWith('.png')) {
    return `${src.slice(0, -4)}.webp`;
  }
  return src;
}

/**
 * mock 兜底：Loader 未接线（vite dev CSR 直开 / 集成前）时页面仍有完整可看
 * 的首屏。数据与 example/assets/templates/room_shell_B/template.json 一致——
 * 该资产已真实伺服于 public/templates/room_shell_B/，mock 不是假图。
 * name 与 assets 源同步（英文词位名，见文件头注释）。
 */
export const MOCK_TEMPLATES: TemplateInfo[] = [
  {
    id: 'room_shell_B',
    name: 'Warm Cabin Sticker Scene',
    previewUrl: '/templates/room_shell_B/shell.webp',
    faces: { left: { slots: 18 }, right: { slots: 18 }, floor: { slots: 18 } },
  },
];

/**
 * 模板标签（2026-11-11 列表改版：/templates 加标签筛选 chips）。
 * 呈现层资产——TEMPLATE_DESCRIPTIONS 同款先例（id 键控前端表，Go DTO 契约
 * 不动；model.go「契约有缺口如实上报，不许私下扩展」）。标签值即 UI 文案
 * （英文，站内语言一致）；未入表模板 = 无标签 → 只出现在 "All" 里。
 * 模板多了以后如需 SEO 可收录的标签落地页，升级路径 = renderx 路径段路由
 * /templates/tag/:tag + RegisterPaths（rendering.md §5.8 query 禁区）。
 */
export const TEMPLATE_TAGS: Record<string, string[]> = {
  room_shell_A: ['Garden', 'Seasonal'],
  room_shell_B: ['Living Room', 'Cozy'],
  room_shell_nativity: ['Christmas', 'Seasonal'],
  room_shell_gingerbread: ['Christmas', 'Food'],
  room_shell_dino: ['Kids', 'Animals'],
  room_shell_christmas: ['Christmas', 'Cozy'],
  // 2026-11-17 七套新主题（docs/research-new-themes-batch-2026-11-16.md）
  room_shell_space: ['Kids', 'Space'],
  room_shell_construction: ['Kids', 'Construction'],
  room_shell_ocean: ['Kids', 'Animals', 'Ocean'],
  room_shell_expedition: ['Kids', 'Animals', 'Dinosaurs'],
  room_shell_farm: ['Kids', 'Animals', 'Farm'],
  room_shell_woodland: ['Animals', 'Forest', 'Cozy'],
  room_shell_easter: ['Seasonal', 'Animals', 'Easter'],
  // 2026-11-27 v2 素材生产线首个主题（AI 自由摆件 + 图生 3D 统一机位）
  room_shell_candy: ['Food', 'Cozy', 'Kids'],
};

/** 取模板标签（未入表 → 空数组）。 */
export function templateTags(t: TemplateInfo): string[] {
  return TEMPLATE_TAGS[t.id] ?? [];
}

/** 汇总全部标签（去重、按字母序——chips 行渲染顺序稳定）。 */
export function allTemplateTags(list: TemplateInfo[]): string[] {
  const set = new Set<string>();
  for (const t of list) for (const tag of templateTags(t)) set.add(tag);
  return [...set].sort();
}

/**
 * 模板落地页正文文案（前端呈现层资产；API DTO 不带文案，Loader 侧按 id 组装
 * description 后注入的方案留给集成阶段——本表是 id 命中时的前端兜底）。
 * 长文正文（非 meta description）：情绪导语 + 玩法 + 导出三段式，服务长尾词
 * landing page 的内容深度要求（SEO 审计 C 项：薄页 → ≥3 段支撑内容）。
 *
 * nativity 条目 2026-11-16 手工族追加（docs/research-nativity-popsicle-cluster-
 * 2026-11-16.md 动作 1）：品牌句与既有三段式零改动，文末追加 popsicle-stick
 * craft 段（"Beyond the sticker scene, ..."）——覆盖 printable template +
 * popsicle craft 两类意图（词面：popsicle-stick nativity craft / nativity craft
 * for kids / nativity sheet）。括号内提及的教程文 slug
 * /blog/popsicle-stick-nativity-scene 随本批一起上线。
 */
export const TEMPLATE_DESCRIPTIONS: Record<string, string> = {
  room_shell_A:
    'A sunlit watercolor cottage garden in soft green and warm cream — a two-wall, one-floor isometric room ready to bloom. Drag the 30 included stickers into place: potted flowers and trailing ivy climb the walls, light oak and wicker furniture leans into the corner, picnic rugs and a stepping-stone path lie flat on the floor. Print the finished scene at home or share it as an image.',
  room_shell_B:
    'A warm wooden cabin in cream-and-brown tones — a two-wall, one-floor isometric room that is ready to furnish. Drag the 30 included stickers into place: beds and bookshelves lean on the walls, rugs lie flat on the floor, and every piece snaps into perspective. Print the finished scene at home or share it as an image.',
  room_shell_nativity:
    'A gentle wooden nativity stable in honey-brown and straw gold — a two-wall, one-floor isometric room ready for the Christmas story. Drag the 30 included stickers into place: the manger and Star of Bethlehem, the Holy Family, sheep, donkey and ox, oil lamps and golden hay. Print the finished scene at home or share it as an image. Beyond the sticker scene, the same printable doubles as a popsicle-stick nativity craft: print the free nativity sheet, cut out the stable and figures along the dashed lines, and glue each piece to a craft stick to build a standing manger scene for the mantel — a nativity craft for kids that skips the drawing step entirely (full walkthrough in our popsicle stick nativity scene guide).',
  room_shell_gingerbread:
    'A cozy gingerbread cottage in baked brown and icing white — a candy kitchen waiting to be decorated. Drag the 30 included stickers into place: gingerbread men, candy canes, gumdrops, peppermint swirls, sugar snow and a candy stove. Print the finished scene at home or share it as an image.',
  room_shell_dino:
    'A friendly dinosaur kids room in soft sage green — a two-wall, one-floor isometric room with a painted dino mural over the corner. Drag the 30 included stickers into place: a plush brontosaurus, a hatching egg lamp, a volcano night light, footprint rugs and wooden dino toys. Print the finished scene at home or share it as an image.',
  room_shell_christmas:
    'A cozy Christmas living room in deep pine green and warm honey wood — a two-wall, one-floor isometric room ready for the night before Christmas. Drag the 30 included stickers into place: a lit tree with a golden star, a brick fireplace with hung stockings, an advent calendar and a snowy window, wrapped gifts, a sleeping corgi and a toy train. Print the finished scene at home or share it as an image.',
  // 2026-11-17 七套新主题（词面照 research-new-themes-batch §3；三段式与既有条目同构）
  room_shell_space:
    'A metallic space cabin in deep navy and silver grey — a two-wall, one-floor isometric room with a nebula window and amber console lights along the floor seams. Drag the 30 included stickers into place: control consoles and a starmap rug, a rocket model and astronaut helmet, star charts and supply crates, and a moon-rock specimen shelf. Print the finished scene at home or share it as an image.',
  room_shell_construction:
    'A toy construction depot in safety yellow and concrete grey — a two-wall, one-floor isometric room with corrugated panels and striped beams. Drag the 30 included stickers into place: toy excavators, bulldozers and cement trucks, traffic cones and brick stacks, safety helmets and a blueprint board, plus tire stacks and a blueprint mat. Print the finished scene at home or share it as an image.',
  room_shell_ocean:
    'An underwater coral room in sea-teal and coral pink — a two-wall, one-floor isometric scene with reef walls and a sandy seabed. Drag the 30 included stickers into place: a curious octopus and a sea turtle, coral clusters and kelp fronds, shells, starfish and a coral-pattern rug. Print the finished scene at home or share it as an image.',
  room_shell_expedition:
    'A jungle expedition camp in deep fern green and earth brown — a two-wall, one-floor isometric room with a volcano skyline above the canopy. Drag the 30 included stickers into place: a safari tent and equipment racks, rope and compass boards, fossil dig trays and trail gear, and friendly dinosaur figures. Print the finished scene at home or share it as an image.',
  room_shell_farm:
    'A red barn interior in hay gold and barn red — a two-wall, one-floor isometric room with wood plank walls and a gingham trim band. Drag the 30 included stickers into place: dairy cows and sheep, a toy tractor and milk churns, hay bales and feeding troughs, and a gingham picnic rug. Print the finished scene at home or share it as an image.',
  room_shell_woodland:
    'A cozy tree-hollow in bark brown and moss green — a two-wall, one-floor isometric room with autumn leaves along the top beams. Drag the 30 included stickers into place: a fox, squirrels and an owl, red-capped mushrooms and acorn baskets, a tree-hollow bookshelf and a mossy floor mat. Print the finished scene at home or share it as an image.',
  room_shell_easter:
    'A spring farmhouse in soft cream and meadow green — a two-wall, one-floor isometric room with ivy along the top rails and a wildflower lawn. Drag the 30 included stickers into place: white and brown bunnies, a chick and a basket of painted eggs, carrot stands and a gingham picnic mat. Print the finished scene at home or share it as an image.',
  // 2026-11-27 v2 生产线首主题（assets/templates/room_shell_candy，17 件）。
  // 件数照 pack 实际写（不是模板通用的 30）——文案与包内容必须一致。
  room_shell_candy:
    'A pastel candy sweet shop in pink stripe and mint green — a two-wall, one-floor isometric room with candy-stripe wallpaper and a honey-wood floor. Drag the 17 included stickers into place: a glass candy counter and a three-tier sweet stand, jars of lollipops and bonbons, a vintage candy scale on its wooden cabinet and a green candy table, plus lollipop pictures and a pink rug. Print the finished scene at home or share it as an image.',
};

/** 取模板正文文案：命中文案表用长文，否则给通用兜底（含模板名）。 */
export function templateDescription(t: TemplateInfo): string {
  return (
    TEMPLATE_DESCRIPTIONS[t.id] ??
    `${t.name}: a free printable 2.5D sticker scene template. Drag the included stickers into the room, arrange your little world, then print it at home or share it as an image.`
  );
}

/**
 * 每模板贴纸件数（2026-12-06）：卡片 pill 与通用文案的计数来源。默认 30
 * （template.json 5×6 网格）；v2 生产线主题按 pack 实际件数登记（candy 17）。
 * 「What's inside」标题不读这里——那一节用 SSR assets.length 真值。
 */
export const TEMPLATE_STICKER_COUNTS: Record<string, number> = {
  room_shell_candy: 17,
};

export function stickerCount(templateId: string): number {
  return TEMPLATE_STICKER_COUNTS[templateId] ?? 30;
}

/**
 * 逐模板补充段（2026-12-06 姜饼批）：默认不渲染，只给需要承接特定搜索
 * 意图的模板加一节（heading 进 H2，body 纯文本；JSON-LD 不消费本表）。
 * 不写进 TEMPLATE_DESCRIPTIONS 的原因：lede 是单段导语，长段会淹没首屏，
 * 且 nativity 的 lede 内链劈段逻辑只认逐字 phrase——补充段独立渲染互不影响。
 */
export interface TemplateExtraSection {
  heading: string;
  body: string;
  /** 可选收口内链（站内相对路径）。 */
  linkHref?: string;
  linkLabel?: string;
}

export const TEMPLATE_EXTRA_SECTIONS: Record<string, TemplateExtraSection> = {
  room_shell_gingerbread: {
    heading: 'Decorating a gingerbread house with stickers',
    body: 'Decorating a gingerbread house usually means icing, sprinkles and a very sticky table. This template turns the same activity into stickers: the cottage is already drawn, and every gingerbread man, candy cane, gumdrop and peppermint swirl is a pre-cut piece you can place, restack and rearrange as often as you like. Print the sheet and let kids decorate the house by hand, or build the scene in the browser first to plan where each candy goes — no baking, no drying time, and nothing to clean up afterwards.',
    linkHref: '/gallery/gingerbread-kitchen-scene',
    linkLabel: 'See a finished gingerbread kitchen scene',
  },
};

/**
 * lede 段的内链标记（2026-11-17 手工族批次，用户批准追加授权）：description
 * 表是纯文本，词面零改动——只在渲染层把指定括号短语升格为站内锚链接。
 * id 键控，未命中 = null（其余 5 套模板的纯文本渲染路径逐字节不变）。
 */
export interface LedeLink {
  /** 必须逐字出现在 description 里的纯文本短语（渲染层按它劈三段）。 */
  phrase: string;
  /** 锚链接目标（站内相对路径）。 */
  href: string;
}

/**
 * nativity 条目的 lede 内链：括号内的教程文提及 → 真锚（三向内链收口——
 * 教程文 → 详情页 + /templates 已由种子正文承担，这里是详情页 → 教程文的
 * 最后一条边）。phrase 与 room_shell_nativity 条目文案逐字对齐（改文案必
 * 同步改这里，web/tests/blog-content.test.ts 有守漂移断言）。
 */
export const LEDE_LINKS: Record<string, LedeLink> = {
  room_shell_nativity: {
    phrase: 'our popsicle stick nativity scene guide',
    href: '/blog/popsicle-stick-nativity-scene',
  },
};

/**
 * 纯文本 lede → 富渲染片段：命中 LEDE_LINKS 且 phrase 在场时按短语劈三段
 * （前文 / 链接短语 / 后文）并带回 href；未命中或词面漂移（phrase 找不到）
 * 返回 null，调用方回落纯文本字符串渲染（渐进增强，永不因数据漂移炸页面）。
 * JSON-LD 侧继续吃 templateDescription() 纯文本——本函数只管可视渲染。
 */
export function ledeSegments(
  templateId: string,
  description: string,
): { before: string; phrase: string; after: string; href: string } | null {
  const link = LEDE_LINKS[templateId];
  if (!link) return null;
  const idx = description.indexOf(link.phrase);
  if (idx < 0) return null;
  return {
    before: description.slice(0, idx),
    phrase: link.phrase,
    after: description.slice(idx + link.phrase.length),
    href: link.href,
  };
}

/**
 * meta description（≤155 字符）：通用公式 + 模板名前缀——per模板正文走
 * templateDescription，meta 短版不逐模板定制（长尾内容深度靠正文）。
 * 2026-11-14 词形修正（docs/seo-page-plan-2026-11-14.md §2 搜索轨）：连续
 * "printable sticker template" 必须在场（此前 "printable 2.5D sticker scene
 * template" 词形断裂）；信息位真实——浏览器编辑 / 在家打印 / 免登录可玩 /
 * 导出需免费账号（与 /online、教程文同口径：导出有登录软门 boot.ts onExportGate）。
 */
export function templateMetaDescription(t: TemplateInfo): string {
  return `${t.name}: a printable sticker template — edit in your browser and print at home. No sign-up to play; exports take a free account.`;
}
