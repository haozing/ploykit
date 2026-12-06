import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
// 【2026-11-11 自定义风格暂时下线（用户裁决）】CustomThemePanel import 已随
// 区块一起移除——入口是 /templates 页唯一用户入口，区块与面板成休眠代码
// （无引用不进 bundle），后续版本跑顺再上时恢复本 import + 区块 JSX 即可
// （区块原文见 git 历史；接入决策注释同步移至下方 2026-11-11 条目）。
import {
  MOCK_TEMPLATES,
  sceneCardUrl,
  printSheetUrl,
  templateMetaDescription,
  allTemplateTags,
  templateTags,
  stickerCount,
  type TemplateInfo,
} from '../lib/templates';
import { SITE_NAME_EN } from '../lib/site';
import { jsonLd, WEBSITE_NODE } from '../lib/jsonld';
import { BUILD_DATE } from '../build-meta';
import { useEffect, useState } from 'react';
import {
  CutLine,
  RoundBadge,
  Sparkle,
  Squiggle,
  TapeStrip,
} from '../components/home/doodles';

/**
 * 背景模板选择页 /templates（docs/09 §4.1：网格货架，数据由 Go Loader 注入）。
 *
 * render: 'static'——SSR 禁区（rendering.md §4.3）：取数只能走 Go Loader 的
 * props 注入（RegisterLoader('/templates') 返回 { templates }）。组件把
 * templates 声明为可选 props：Loader 未接线（vite dev CSR 直开）时回落
 * MOCK_TEMPLATES 兜底，预渲染与集成后走真实数据——两种路径组件零改动；
 * list.length===0 空态分支保留（空槽卡 + 出链，见货架带内注释）。
 *
 * 2026-11-08 语言裁决（SEO 审计，见 git 历史）：原中文面英文化 + 补 ItemList
 * JSON-LD + 卡片 lazy 化。
 *
 * 2026-11-09 /templates 精雕轮整体重构（tmp/templates-polish-spec.md §T，Agent T）：
 * - T1 SEO：title 定稿 60 字符精确值（'Free Printable Sticker Scene Templates
 *   · Sticker Scene Maker'）；description 重写 ≤160（free+printable 前置 →
 *   2.5D isometric room → print at home → no sign-up → count-agnostic 上新话术，
 *   废除 "land weekly" 频率承诺）；H1 换 "Free Printable Sticker Scene Templates"；
 *   ItemList 升 @graph = WebSite(WEBSITE_NODE) + WebPage(@id '/templates'，
 *   isPartOf→'/#website'，dateModified→BUILD_DATE，mainEntity→ItemList) +
 *   ItemList——url/@id 保持相对路径；canonical 相对值由 renderx 组装层按
 *   PUBLIC_BASE_URL 绝对化（ploykit v0.27.0 收编 link[rel=canonical]，欠账已清）。
 * - T2 骨架：intro → CutLine① → mk-paper-dots 货架带 → 内容节 ×4 → FAQ →
 *   mk-soft CTA 收底带 + CutLine②。
 *   【本页 CutLine 通栏配额 = 2】intro→货架交界 + CTA 带顶，镜像首页首尾
 *   「书挡」语义；跨页定规出处 = components/home/sections.tsx 文件头
 *   「过渡语言三语分级」（CutLine 每页永久配额两处 / 章间=点阵缝 /
 *   簇内=呼吸间距）——本页章间一律靠白底与点阵带交界成缝，不加第三道线。
 *   空槽卡内的 CutLine 是裁切母题本体（同首页 Coming soon 卡），不计配额。
 *   【骨架偏差说明】spec 骨架给 main 写了 max-w-5xl px-6，同时要求货架带
 *   「全宽、内层 max-w-5xl px-6」——若 main 收宽，带底只剩 976px 内嵌条、
 *   内层再包一层还会双重缩进错列；故把宽度职责下沉到各子块（intro/CutLine
 *   自带 max-w-5xl px-6，带全宽 + 内层 max-w-5xl px-6，内容节 max-w-3xl
 *   px-6），main 只保留 pt-10 pb-16——渲染列宽与骨架意图一致，带真正通栏。
 * - T3 showpiece 卡（list[0]，count-agnostic：不写「唯一模板」字样，多模板
 *   上架后 list[0] 自动跟随）：横向 hero（lg 双列 1.1fr/1fr）；主图 mk-sticker
 *   近影档 + eager + fetchPriority=high（LCP）；浮贴×2（style_wall_decor 左上
 *   hidden sm:block 防 390 溢出 + style_center 右下）+ DieCellGrid 样条压左下
 *   （doodles.tsx §U 契约，白底卡体由本页包）；RoundBadge("Free") 压右上 +
 *   sr-only 兜底（照 sections.tsx L249-254）；描述段逐字复用
 *   templateDescription()；"Open this template →" 装饰钮 span（本轮唯一新微
 *   文案，count-agnostic）。
 * - T4 余量网格 slice(1)：卡语言与首页精选区逐字同构（mk-sticker mk-wiggle +
 *   姓名条两行式 + Free 压角 + 旋转 l1/0/r1 错拍）+ 网格帽；模板总数 <3 时补
 *   虚线空槽占位卡；空列表态 = 2 张空槽 + 带锚文本的出链段（→/editor、
 *   →/gallery），死胡同变出口。
 * - T5 内容节 ×4 + FAQ ×3：文案是本轮唯一新写授权区——按 spec §T5 大纲起草，
 *   事实严格守 §0 基线（免费/无注册/浏览器即开/约30贴纸/导出可打印页/
 *   背景板 300–600mm），禁模板数量与上新频率承诺，禁与首页 FAQ/STEPS 逐字
 *   重复（措辞全部独立起草）；**不上 FAQPage JSON-LD**——Google FAQ rich
 *   result 已大幅收缩，且避免与首页 FAQPage 实体在同域内重复抢位。
 * - T6 数据侧记录（只写注释不修，QA 报告跟进）：
 *   ① ~~"30 stickers" 硬编码~~ 已修（2026-12-06）：卡片改读
 *      stickerCount(id)（lib/templates.ts 的 TEMPLATE_STICKER_COUNTS，
 *      默认 30、candy 17）——多模板张数不同后不再失真；
 *   ② shell.png 1.45MB 作 LCP 图——页面侧已 eager + fetchPriority，派生
 *      preview/WebP 属数据侧后续项；
 *   ③ canonical 相对路径欠账已清——renderx 组装层按 PUBLIC_BASE_URL 绝对化
 *      （ploykit v0.27.0 收编 link[rel=canonical]，页面侧保持传相对路径）。
 * - 红线自检：零 JS（交互只有 <a href>，全部纯渲染 JSX）；新 img 全带
 *   width/height；装饰件 aria-hidden + alt=""；ploykit 遗留 token 类全清
 *   （text-foreground / text-muted-foreground / border-border /
 *   hover:border-primary / group-hover:text-primary 零残留）；marker/squiggle
 *   页内总数 = 3（H1 波浪 + lede 荧光 + FAQ 波浪），≤3 达标。
 *
 * 2026-11-10 自定义主题接入（唯一有意的零 JS 破例）：货架带之后新增
 * 「Make your own theme」区块——2026-11-11 用户裁决暂时下线（后续版本跑顺
 * 再上）：CustomThemePanel import 与区块 JSX 已移除（恢复方法见 import 处
 * 注释），面板/自定义 API 路由成休眠代码未删除。
 *
 * 2026-11-11 列表改版（用户需求：列表形式 + 标签筛选 + 分页）：
 * - 统一卡片列表：showpiece 大卡退役，全部模板等权卡片网格（卡语言不变，
 *   与首页精选区同构）；首位卡改 eager+fetchPriority=high 保 LCP。
 * - 标签筛选：chips 交互岛（CustomThemePanel 退役后接任「唯一零 JS 破例」
 *   名额；mk-theme-chip button 形先例 + useState）。标签源 = lib/templates
 *   的 TEMPLATE_TAGS 前端映射表（TEMPLATE_DESCRIPTIONS 同款呈现层资产，
 *   Go DTO 契约不动）。
 * - 分页：客户端切片（PAGE_SIZE=9），模板总数 ≤ 一页时分页器自动不渲染；
 *   模板多了以后升级路径 = renderx 路径段 /templates/page/:n + RegisterPaths
 *   （rendering.md §5.8：static 页 query 进不了组件，分页必须路径段）。
 *   5 模板量级下分页器是「备而未显」，卡位已留。
 * - 筛选语义：chips 单选切换（All = 全部）；筛选/翻页互斥联动——切标签回
 *   第 1 页；JSON-LD ItemList 仍渲染全量 list（结构化数据与页面内容不因
 *   客户端筛选漂移，爬虫看到完整货架）。
 *
 * 2026-11-14 SEO 工单3（docs/seo-page-plan-2026-11-14.md §3 工单3 + §2 双轨
 * 口径）：词面前置 + 可打印资产区——
 * - title 定稿 `Free Printable Sticker Templates · Sticker Scene Maker`
 *   （TEMPLATE_PICK_TITLE，54 字符）：搜索轨词形（printable sticker
 *   templates，词族 sticker template 1300/KD20 + sticker templates 880 +
 *   free sticker templates 140）占 head，scene 词面按双轨口径退守品牌位
 *   （"· Sticker Scene Maker"）不删除。取舍：head 短语以 "Free Printable"
 *   起手（自带 printable/free 子词），代价是 "Sticker Templates" 完整落在
 *   第 16–32 字符（比 30 字符线晚 2 字符）——换到 ≤60 预算 + free 子词 +
 *   品牌后缀完整，且废掉零需求词形 "Sticker Scene Templates"（工单背景：
 *   [主题] sticker scene 实测 0 关键词）。H1/description/JSON-LD WebPage
 *   name 同步换词；正文词面克制不加密度（现有 4 节 + FAQ 不动）。
 * - 可打印资产区（新 section，货架带之后）：SERP 是 avery/onlinelabels 类
 *   "可打印模板"供给盘，页面必须给真资产。资产 = print-sheet.webp（真实
 *   导出纸样，贴纸 + 虚线刀线）——伺服链路查证：tools/sync-templates.mjs
 *   白名单已含（SERVE_FILES 2026-11-13 展示批），5 个已上架模板全部落盘
 *   web/public/templates/<id>/print-sheet.webp，零脚本改动；取链走既有
 *   printSheetUrl()（lib/templates.ts，此前无消费者，本节为其首个用户）。
 *   每模板一条直链（download + target=_blank：支持 download 属性的浏览器
 *   直接存盘，不支持的新标签打开）——不发明不存在的下载功能。
 */

/** 正文链接（照 sections.tsx gallery 链接语言：teal-ink + hover 手绘虚线）。 */
const BODY_LINK_CLS =
  'font-bold no-underline hover:[text-decoration:underline_dashed] hover:[text-underline-offset:4px]';

/**
 * T1：/templates 页 @graph JSON-LD（WebSite + WebPage + ItemList）。
 * url/@id 保持相对路径（schema.org 相对引用按页 URL 解析，合法）；页面
 * canonical 仍传相对——renderx 组装层按 BaseURL 绝对化（ploykit v0.27.0）。
 * isPartOf 指向 '/#website'——WEBSITE_NODE 必须随本页 graph 内联：Google 按
 * 页解析 graph，节点只定义在首页时跨页 @id 引用是悬空引用（GEO 审计
 * 2026-11-13 实锤）。dateModified 走 BUILD_DATE（web/src/build-meta.ts，
 * tools/write-build-date.mjs 构建链生成——renderx SSR bundle 是框架侧
 * esbuild 直构，吃不到 vite define，普通 TS 常量双链同源；部署即重建 →
 * 构建日≈内容修改日，静态站 lastmod 同款语义）。
 */
function buildTemplatesGraph(list: TemplateInfo[]) {
  return {
    '@context': 'https://schema.org',
    '@graph': [
      WEBSITE_NODE,
      {
        '@type': 'WebPage',
        '@id': '/templates',
        url: '/templates',
        name: 'Free Printable Sticker Templates',
        isPartOf: { '@id': '/#website' },
        dateModified: BUILD_DATE,
        mainEntity: { '@id': '/templates#template-list' },
      },
      {
        '@type': 'ItemList',
        '@id': '/templates#template-list',
        itemListElement: list.map((t, i) => ({
          '@type': 'ListItem',
          position: i + 1,
          url: `/templates/${t.id}`,
          name: t.name,
        })),
      },
    ],
  };
}

/** T5 FAQ 三问（原生 details/summary；措辞独立于首页六问与叶子页三问）。 */
const PAGE_FAQ: { q: string; a: string }[] = [
  {
    q: 'Do I need to download anything?',
    a: 'No. Templates open straight in your browser — nothing to install, no account to create. The only file that reaches your computer is the printable page you export when your scene is done.',
  },
  {
    q: 'Can I edit a template before printing?',
    a: 'Yes — that is the point of one. A template hands you the room and its sticker pack; everything after that is yours to move. Rearrange the furniture, swap the rug, take pieces out or squeeze more in, then export the page when it looks right to you.',
  },
  {
    q: 'How many stickers does each template include?',
    a: 'Each template ships its own packs — around 30 ready-drawn pieces, all drawn at the angle of the room so they snap into place. The pack travels with the template, so the editor sidebar always matches what this page shows.',
  },
];

/** 虚线空槽占位卡（照 sections.tsx L262-273 复刻；裁切母题本体，非链接 div）。 */
function EmptySlotCard() {
  return (
    <div
      aria-hidden="true"
      className="flex aspect-[4/3] flex-col items-center justify-center gap-2 rounded-2xl border-2 border-dashed p-4"
      style={{ borderColor: 'var(--mk-line)', color: 'var(--mk-ink-soft)' }}
    >
      <CutLine className="w-full max-w-[160px]" />
      <p className="mk-heading text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
        More rooms are being cut
      </p>
    </div>
  );
}

/** 每页卡片数（2026-11-11 分页改版）：5 模板量级单页即可；多了以后升级
 * 路径 = renderx 路径段分页（见文件头 2026-11-11 条目），本切片退役。 */
const PAGE_SIZE = 9;

/**
 * 2026-11-14 SEO 工单3 定稿 title（54 字符）：搜索轨词形 "Free Printable
 * Sticker Templates" 占 head（"Sticker Templates" 完整落在第 16–32 字符），
 * scene 词面按双轨口径（docs/seo-page-plan-2026-11-14.md §2）退守品牌位
 * "· Sticker Scene Maker"。导出供 web/tests/seo-titles.test.ts 钉契约
 * （长度 ≤60 + 词形位置）。
 */
export const TEMPLATE_PICK_TITLE =
  'Free Printable Sticker Templates · Sticker Scene Maker';

export function TemplatePickPage({ templates }: { templates?: TemplateInfo[] }) {
  const list = templates ?? MOCK_TEMPLATES;
  // 【2026-11-11 筛选 + 分页状态】交互岛（本页唯一 JS，CustomThemePanel 退役
  // 后接任破例名额）：chips 单选（null = All）；切标签回第 1 页。SSR 首帧 =
  // 全量第 1 页（All 态）——水合同形，筛选纯客户端（rendering.md §4.3）。
  const [activeTag, setActiveTag] = useState<string | null>(null);
  const [page, setPage] = useState(0);
  const tags = allTemplateTags(list);
  const filtered = activeTag ? list.filter((t) => templateTags(t).includes(activeTag)) : list;
  const pageCount = Math.max(1, Math.ceil(filtered.length / PAGE_SIZE));
  const safePage = Math.min(page, pageCount - 1);
  const pageItems = filtered.slice(safePage * PAGE_SIZE, (safePage + 1) * PAGE_SIZE);
  // 空槽补位数：当页 <3 时补 1-2 张刀版空位卡（沿用原 T4 规则，作用于当页）。
  const slotCount =
    pageItems.length > 0 && filtered.length < 3 ? 3 - filtered.length : 0;

  // og 图随列表首模板动态取（2026-11-08 P2 修复沿用），空列表回落首页同款。
  const ogImage = list[0] ? `/templates/${list[0].id}/og.jpg` : '/templates/room_shell_B/og.jpg';

  useSEO({
    // 2026-11-14 SEO 工单3：定稿值迁入 TEMPLATE_PICK_TITLE（见其头注）——
    // 搜索轨词形前置，scene 词面退守品牌位（双轨口径，§2）。
    title: TEMPLATE_PICK_TITLE,
    // 工单3 重写 ≤160：head 短语 "Free printable sticker templates" 逐字
    // 前置（贴 free/printable/template 三子词），随后 edit-and-print 意图、
    // 2.5D isometric rooms、no sign-up、count-agnostic 上新话术照旧（150 字符）。
    description:
      'Free printable sticker templates you can edit and print at home — 2.5D isometric rooms with matching sticker packs. No sign-up; new themes on the way.',
    // canonical 页面侧保持相对路径——renderx 组装层按 PUBLIC_BASE_URL 绝对化
    // （ploykit v0.27.0 起 link[rel=canonical] 与 og/twitter 同规，T6 ③清账）。
    canonical: '/templates',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage,
    ogImageAlt: list[0]
      ? `${list[0].name} — 2.5D sticker scene template preview`
      : `${SITE_NAME_EN} sticker scene template preview`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });

  return (
    <div>
      <SiteHeader />
      {/* 骨架偏差说明见文件头：main 只留纵向节奏，宽度由各子块自带。 */}
      <main className="pt-10 pb-16">
        {/* ---- intro（H1 + lede，内层 max-w-3xl）+ CutLine①（通栏配额 1/2）---- */}
        <div className="mx-auto max-w-5xl px-6">
          <div className="max-w-3xl pb-12">
            {/* 2026-11-14 工单3：H1 与 title 同步换词——搜索轨词形
                "Free Printable Sticker Templates" 占位（scene 词面留在 lede
                与正文各节，双轨口径）；"Templates" 照旧包 relative span +
                Squiggle。类阶 2rem/5xl 两档不变。 */}
            <h1 className="mk-heading text-[2rem] leading-[1.2] sm:text-5xl">
              Free Printable Sticker{' '}
              <span className="relative inline-block">
                Templates
                <Squiggle className="absolute -bottom-2 left-0 h-2 w-full" />
              </span>
            </h1>
            {/* T1：lede 关键词编织——isometric 与 "drawn in perspective" 并列；
                "sticker scenes" 复数自然出现一次；"print … at home" 进正文；
                句尾 "Free, no sign-up." 包 mk-marker（页内荧光 1/1）。 */}
            <p className="mt-4 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
              Each template is a cozy 2.5D isometric room — two walls and a
              floor, already drawn in perspective. Pick one, drag in its
              sticker pack, and print your own sticker scenes at home.{' '}
              <span className="mk-marker">Free, no sign-up.</span>
            </p>
          </div>
          {/* CutLine①：intro→货架交界（本页通栏配额 2 处之一，见文件头）。 */}
          <CutLine className="w-full" />
        </div>

        {/* ---- 货架带：点阵纸面全宽，筛选 chips + 统一卡片网格 + 分页 ---- */}
        <section id="tpl-shelf-top" className="mk-paper-dots py-12" aria-label="Template shelf">
          <div className="mx-auto max-w-5xl px-6">
            {/* ---- 标签筛选 chips（2026-11-11 交互岛）：mk-theme-chip 同族
                button 药丸；单选切换，All 清空筛选。chips >1 个标签才渲染
                （无标签可选时不出一行孤零零的 All）。aria-pressed 表选中态
                （toggle button 惯例）；切标签即回第 1 页（见 onClick）。 ---- */}
            {tags.length > 0 && (
              <div
                className="mb-8 flex flex-wrap items-center gap-2"
                role="group"
                aria-label="Filter templates by tag"
              >
                <button
                  type="button"
                  className="mk-theme-chip"
                  aria-pressed={activeTag === null}
                  onClick={() => {
                    setActiveTag(null);
                    setPage(0);
                  }}
                >
                  All
                </button>
                {tags.map((tag) => (
                  <button
                    key={tag}
                    type="button"
                    className="mk-theme-chip"
                    aria-pressed={activeTag === tag}
                    onClick={() => {
                      setActiveTag(activeTag === tag ? null : tag);
                      setPage(0);
                    }}
                  >
                    {tag}
                  </button>
                ))}
              </div>
            )}

            {/* ---- 统一卡片网格：全部模板等权（2026-11-11 拆 showpiece 结构，
                卡语言与首页精选区逐字同构不变）。首位卡（全量列表的 list[0]，
                非筛选后首位）eager + fetchPriority=high 保 LCP；其余 lazy。
                旋转错拍按「当页内索引」取模，翻页后错拍感连续。 ---- */}
            {(pageItems.length > 0 || slotCount > 0) && (
              <ul
                className={`grid gap-6 justify-items-start sm:grid-cols-2 lg:grid-cols-3 ${
                  // 网格帽（照 sections.tsx 精选区）：当页 <4 时给 li 加帽，
                  // 少量卡不被 1fr 拉成巨幅——本页网格子级是 li，选择器用 [&>li]。
                  // 帽与 justify-items-start 同用（P2-3：1-2 卡时 li 帽后仍左
                  // 对齐列首，右空改为列内空档、货架空感不塌；满页时 li=1fr
                  // 居中帽不生效，justify-items 无观感差）。
                  pageItems.length < 4 ? '[&>li]:max-w-xs' : ''
                }`}
              >
                {pageItems.map((t, i) => {
                  const isLcp = list.length > 0 && t.id === list[0].id;
                  return (
                    <li key={t.id}>
                      {/* 旋转错拍 l1/0/r1 循环（贴纸册页随手贴感，照首页精选区）。 */}
                      <a
                        href={`/templates/${t.id}`}
                        className={`group relative block no-underline mk-wiggle-hover ${
                          ['mk-rot-l1', '', 'mk-rot-r1'][i % 3] ?? ''
                        }`}
                      >
                        <div className="mk-sticker mk-wiggle">
                          {/* alt 策略：保留描述性 alt（图片搜索价值）——accName 与
                              卡内姓名重复是已知可接受项（透镜 5 P3 不采纳）。
                              LCP 卡 eager（透镜 5 P0），其余 lazy（CLS 红线：
                              w/h 双带）。 */}
                          <img
                            src={sceneCardUrl(t.id)}
                            alt={`${t.name} — finished isometric sticker scene with furniture placed`}
                            width={560}
                            height={420}
                            loading={isLcp ? 'eager' : 'lazy'}
                            fetchPriority={isLcp ? 'high' : undefined}
                            className="aspect-[4/3] w-full rounded-[10px] object-cover"
                          />
                        </div>
                        {/* 姓名条两行式（spec §T4）：姓名两行内自然换行、超长
                            line-clamp-2 截断（P2-7a：原 truncate 单行截词丢
                            关键词——模板名是长尾词载体，两行保词位；min-h
                            两行帽（text-base × leading-snug ≈ 2.25rem）保证
                            单行名不塌一行、同行卡高一致）。第二行件数走
                            stickerCount(id)（2026-12-06：candy 17 件不再被
                            硬编码 30 谎报；默认 30，见 lib/templates）。 */}
                        <div
                          className="mx-auto -mt-2.5 w-[86%] rounded-xl border-2 bg-white px-3 py-1.5"
                          style={{ borderColor: 'var(--mk-line)', boxShadow: 'var(--mk-shadow-far)' }}
                        >
                          <span
                            className="mk-heading line-clamp-2 block min-h-11 text-base leading-snug"
                            style={{ color: 'var(--mk-ink)' }}
                          >
                            {t.name}
                          </span>
                          <span className="mt-0.5 block text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
                            {stickerCount(t.id)} stickers
                          </span>
                          {/* 标签行（2026-11-11）：mk-pill 展示型（GalleryPage
                              卡片同款），非交互——筛选入口只有上方 chips 行。 */}
                          {templateTags(t).length > 0 && (
                            <span className="mt-1 flex flex-wrap gap-1">
                              {templateTags(t).map((tag) => (
                                <span key={tag} className="mk-pill">
                                  {tag}
                                </span>
                              ))}
                            </span>
                          )}
                        </div>
                        <span className="sr-only">Free</span>
                        <span className="mk-rot-r2 absolute -top-2 -right-2 z-10">
                          <RoundBadge text="Free" angle={0} />
                        </span>
                      </a>
                      {/* 描述一行：templateMetaDescription() 逐字复用（既有 helper）。 */}
                      <p className="mt-2 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
                        {templateMetaDescription(t)}
                      </p>
                    </li>
                  );
                })}
                {/* 空槽占位卡（总数 <3 时补 1-2 张）：刀版空位隐喻——盒框虚线
                    (CSS border-dashed) + CutLine 剪刀（裁切母题本体，不计通栏
                    配额）+ 短句，照 sections.tsx L262-273；非链接、整卡
                    aria-hidden，数据点亮后自动消失。 */}
                {Array.from({ length: slotCount }, (_, i) => (
                  <li key={`slot-${i}`}>
                    <EmptySlotCard />
                  </li>
                ))}
              </ul>
            )}

            {/* ---- 筛选空态（activeTag 命中 0 张）：出链回 All（沿用「死胡同
                变出口」语义；正常标签组合不会命中——chips 从有卡标签生成，
                防未来标签表与货架漂移）。 ---- */}
            {filtered.length === 0 && (
              <p className="mt-6 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                Nothing on the shelf for this tag yet —{' '}
                <button
                  type="button"
                  className={`${BODY_LINK_CLS} cursor-pointer border-0 bg-transparent p-0 text-base`}
                  style={{ color: 'var(--mk-blue-ink)' }}
                  onClick={() => {
                    setActiveTag(null);
                    setPage(0);
                  }}
                >
                  show all templates
                </button>
                .
              </p>
            )}

            {/* ---- 分页器（2026-11-11）：客户端切片，≤1 页整块不渲染（5 模板
                量级「备而未显」，卡位已留）。prev/next + 数字页码，当前页
                aria-current="page"；mk-theme-chip 同族 button 形。翻页滚回
                货架带顶（chips 行锚点），防翻页后视点悬在页脚。 ---- */}
            {pageCount > 1 && (
              <nav className="mt-10 flex items-center justify-center gap-2" aria-label="Template pages">
                <button
                  type="button"
                  className="mk-theme-chip"
                  disabled={safePage === 0}
                  onClick={() => {
                    setPage(safePage - 1);
                    document.getElementById('tpl-shelf-top')?.scrollIntoView({ behavior: 'smooth' });
                  }}
                >
                  ← Prev
                </button>
                {Array.from({ length: pageCount }, (_, i) => (
                  <button
                    key={i}
                    type="button"
                    className="mk-theme-chip"
                    aria-current={i === safePage ? 'page' : undefined}
                    onClick={() => {
                      setPage(i);
                      document.getElementById('tpl-shelf-top')?.scrollIntoView({ behavior: 'smooth' });
                    }}
                  >
                    {i + 1}
                  </button>
                ))}
                <button
                  type="button"
                  className="mk-theme-chip"
                  disabled={safePage === pageCount - 1}
                  onClick={() => {
                    setPage(safePage + 1);
                    document.getElementById('tpl-shelf-top')?.scrollIntoView({ behavior: 'smooth' });
                  }}
                >
                  Next →
                </button>
              </nav>
            )}

            {/* ---- 空列表态（list.length===0）：删原裸灰字段，改 2 张空槽卡 +
                带锚文本出链的一段话——死胡同变出口（spec §T4）。出链文案是
                T4 授权的新文案位（锚文本带词，spec §T5 同款锚）。 ---- */}
            {list.length === 0 && (
              <div>
                <ul className="grid gap-6 justify-items-start sm:grid-cols-2 [&>li]:max-w-xs">
                  <li>
                    <EmptySlotCard />
                  </li>
                  <li>
                    <EmptySlotCard />
                  </li>
                </ul>
                <p className="mt-8 max-w-2xl text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                  The shelf is being stocked. Meanwhile the workshop is running:{' '}
                  <a href="/editor" className={BODY_LINK_CLS} style={{ color: 'var(--mk-blue-ink)' }}>
                    open the free sticker scene editor
                  </a>{' '}
                  and start snapping stickers into a room, or{' '}
                  <a href="/gallery" className={BODY_LINK_CLS} style={{ color: 'var(--mk-blue-ink)' }}>
                    browse finished sticker scenes
                  </a>{' '}
                  in the gallery to see where a template can take you.
                </p>
              </div>
            )}
          </div>
        </section>

        {/* ---- T1：@graph JSON-LD（WebPage + ItemList）。head 栅栏禁 script，
            照 HomePage 既有做法内联 body；仅列表非空时渲染。 ---- */}
        {list.length > 0 && (
          <script
            type="application/ld+json"
            dangerouslySetInnerHTML={{ __html: jsonLd(buildTemplatesGraph(list)) }}
          />
        )}

        {/* ---- 2026-11-14 SEO 工单3：可打印资产区（货架带之后的白底章）。
            SERP 竞品（avery/onlinelabels/magnific）全部供真打印资产，卡片
            列表不够——每个模板给一条 print-sheet.webp 直链（真实导出纸样：
            贴纸 + 虚线刀线，lib/templates.ts printSheetUrl() 的首个消费者）。
            零 JS（纯 <a download target=_blank>，支持 download 的浏览器直接
            存盘、否则新标签打开）；列表空时不渲染本节（货架带空态已给出
            口链路）。词面克制：H2 一处 printable + template，正文各一次，
            密度远低于首页 3% 上限教训。 ---- */}
        {list.length > 0 && (
          <section className="py-12" aria-labelledby="tpl-sheets">
            <div className="mx-auto max-w-3xl px-6">
              <h2 id="tpl-sheets" className="mk-heading text-2xl sm:text-3xl">
                Grab a printable sticker template sheet
              </h2>
              <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                Every room on this page doubles as a printable sticker
                template: the backdrop and its pre-cut stickers laid out on one
                sheet with dashed cut lines — the same sheet the editor
                produces when you export. Open one in a new tab and print it
                straight from your browser, or download it to your computer
                for later.
              </p>
              <ul className="mt-6 space-y-3">
                {list.map((t) => (
                  <li key={t.id} className="text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                    <strong>{t.name}</strong> —{' '}
                    <a
                      href={printSheetUrl(t.id)}
                      download
                      target="_blank"
                      rel="noopener"
                      className={BODY_LINK_CLS}
                      style={{ color: 'var(--mk-blue-ink)' }}
                    >
                      open the printable template sheet
                    </a>
                  </li>
                ))}
              </ul>
              <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                Rather arrange the scene first? Pick a room on the shelf
                above, place the stickers in the editor, and export your own
                print-ready pages.
              </p>
            </div>
          </section>
        )}

        {/* ---- 自定义主题区块【2026-11-11 暂时下线（用户裁决）】：原「Make
            your own theme」交互岛（CustomThemePanel）整块移除——入口是本页
            唯一用户入口，后续版本跑顺再上时从 git 历史恢复区块 JSX + import
            即可（接入决策见文件头 2026-11-10/11-11 条目；API 路由与面板代码
            保留未动，处于休眠）。下线后本页交互 = 筛选 chips + 分页（上方
            货架带），仍是单交互岛页。 ---- */}

        {/* ---- T5 内容节 ×4：白底章（max-w-3xl px-6，py-12）；章间靠白底与
            点阵带交界自然成缝，禁加 CutLine（通栏配额已占满，见文件头）。 ---- */}

        {/* 节 1：玩法三步（事实与首页 STEPS 同源，措辞独立起草、零逐字复制）。 */}
        <section className="py-12" aria-labelledby="tpl-how">
          <div className="mx-auto max-w-3xl px-6">
            <h2 id="tpl-how" className="mk-heading text-2xl sm:text-3xl">
              How these printable sticker scene templates work
            </h2>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              A template is a head start, not a finished picture. Open one and
              the room is already there — two walls, a floor, the perspective
              worked out. What remains is the fun part:
            </p>
            <ol className="mt-4 list-decimal space-y-2 pl-5">
              <li className="text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                <strong>Pick a room</strong> — browse the shelf, open the one
                you like, and it loads straight into the editor.
              </li>
              <li className="text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                <strong>Place the stickers</strong> — every template carries its
                own pack, and each piece snaps onto the walls or floor at the
                angle of the room.
              </li>
              <li className="text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                <strong>Print the page</strong> — export a print-ready sheet,
                print at home, and cut your scene out at the kitchen table.
              </li>
            </ol>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              That is the whole loop. When a room catches your eye,{' '}
              <a href="/editor" className={BODY_LINK_CLS} style={{ color: 'var(--mk-blue-ink)' }}>
                open the free sticker scene editor
              </a>{' '}
              and see how far a sticker pack will take you.
            </p>
          </div>
        </section>

        {/* 节 2：在家打印（§0 事实：A4/A3 裁切线 + 100mm 校验条 + 剪刀即可 +
            背景板 300–600mm；与首页卖点区同事实不同措辞）。 */}
        <section className="py-12" aria-labelledby="tpl-print">
          <div className="mx-auto max-w-3xl px-6">
            <h2 id="tpl-print" className="mk-heading text-2xl sm:text-3xl">
              Print your scene at home on A4 or A3
            </h2>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              Printing is where a template earns its keep. Exports come as
              print-ready pages sized for A4 or A3 paper, with crop lines
              marking where the scissors go. A 100mm check strip sits on the
              sheet — measure it once with any ruler and you know the whole
              scene came out true to size.
            </p>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              The backdrop prints too: the full room background goes on paper
              anywhere from 300 to 600 mm wide, so the stickers stand inside a
              printed room instead of loose on a white sheet. No cutting
              machine — a pair of scissors is the entire toolkit.
            </p>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              Curious what a finished one looks like?{' '}
              <a href="/gallery" className={BODY_LINK_CLS} style={{ color: 'var(--mk-blue-ink)' }}>
                Browse finished sticker scenes
              </a>{' '}
              in the gallery.
            </p>
          </div>
        </section>

        {/* 节 3：2.5D 概念（「模板壳预画固定透视 + 贴纸同角度预绘自动吸附」；
            角度差异化——舞台布景/立体模型隐喻，不复述首页 FAQ 定义文案）。 */}
        <section className="py-12" aria-labelledby="tpl-what">
          <div className="mx-auto max-w-3xl px-6">
            <h2 id="tpl-what" className="mk-heading text-2xl sm:text-3xl">
              What is a 2.5D isometric room template?
            </h2>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              Think of it as an empty stage set. The room — two walls and a
              floor — was drawn once from a fixed isometric angle: the slightly
              tilted view you get looking into the corner of a room. The angle
              never shifts while you work, and every guide line was plotted to
              match it.
            </p>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              The stickers were drawn at that same angle, and that is the whole
              trick behind the snap. Drag a bookshelf toward the left wall and
              it arrives already leaning the way the wall leans, so it reads as
              standing inside the room rather than pasted on top of it. You get
              the depth of a paper diorama without drawing a single line.
            </p>
          </div>
        </section>

        {/* 节 4：货架现状节（2026-11-10 五套上线后改写——原「上新预告」文案已过时。
            点名五套 + 方向纯文本预告无链接防 404；无频率/数量承诺——§0 红线）。 */}
        <section className="py-12" aria-labelledby="tpl-next">
          <div className="mx-auto max-w-3xl px-6">
            <h2 id="tpl-next" className="mk-heading text-2xl sm:text-3xl">
              Five rooms live today — more are being cut
            </h2>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              The shelf now holds five themed rooms: the original Warm Cabin, a
              nativity stable for the Christmas story, a gingerbread house
              candy kitchen, a dinosaur kids room, and a bright garden cottage
              — every one free to open, arrange and print.
            </p>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              Every room follows the same recipe — a 2.5D space, its own
              30-sticker pack, print-at-home pages — and the drawing board
              stays busy: seasonal rooms for the turn of the seasons, holiday
              scenes for the days worth marking, tiny shops crammed with
              shelves and counters.
            </p>
          </div>
        </section>

        {/* ---- T5 FAQ：mk-faq ×3（原生 details/summary，零 JS 折叠）。
            不上 FAQPage JSON-LD（理由见文件头 T5）。母题照首页 FAQ 节：
            H2 下波浪（页内 squiggle 2/2）+ 顶部胶带 + 整叠微旋。 ---- */}
        <section className="py-12" aria-labelledby="tpl-faq">
          <div className="mx-auto max-w-3xl px-6">
            <h2 id="tpl-faq" className="mk-heading text-2xl sm:text-3xl">
              Sticker scene template FAQ
            </h2>
            <span aria-hidden="true" className="mt-2 block w-32">
              <Squiggle className="h-2 w-full" />
            </span>
            <div className="relative mt-6">
              <span className="absolute -top-2.5 left-1/2 z-10 ml-[-36px]">
                <TapeStrip angle={5} />
              </span>
              <div className="mk-rot-l0 space-y-3">
                {PAGE_FAQ.map((f) => (
                  <details key={f.q} className="mk-faq">
                    <summary>{f.q}</summary>
                    <div>{f.a}</div>
                  </details>
                ))}
              </div>
            </div>
          </div>
        </section>

        {/* ---- CTA 收底带：CutLine②（通栏配额 2/2，max-w-5xl 书挡与 intro
            那道同宽闭合）+ 居中主钮。文案 "Open the Editor — Free" 复用既有
            零新增；RoundBadge/Sparkle 照首页 CtaSection 门禁 md 才显
            （窄档防压字）。 ---- */}
        <section className="mk-soft py-12">
          <div className="mx-auto max-w-5xl px-6">
            <CutLine className="w-full" />
          </div>
          <div className="mx-auto mt-10 max-w-3xl px-6 text-center">
            <div className="relative">
              <span className="pointer-events-none mk-rot-r2 absolute -top-3 right-[6%] hidden md:block">
                <RoundBadge text="Free" angle={0} />
              </span>
              <span className="pointer-events-none absolute -top-1 left-[8%] hidden md:block">
                <Sparkle className="w-8" />
              </span>
              <a href="/editor" className="mk-btn mk-btn-primary mk-btn-lg">
                Open the Editor — Free
              </a>
            </div>
          </div>
        </section>
      </main>
      <SiteFooter />
    </div>
  );
}
