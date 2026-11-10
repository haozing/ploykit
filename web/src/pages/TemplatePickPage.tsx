import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { CustomThemePanel } from '../components/CustomThemePanel';
import {
  MOCK_TEMPLATES,
  templateDescription,
  templateMetaDescription,
  type TemplateInfo,
} from '../lib/templates';
import { SITE_NAME_EN } from '../lib/site';
import { jsonLd } from '../lib/jsonld';
import {
  CutLine,
  DieCellGrid,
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
 *   ItemList 升 @graph = WebPage(@id '/templates'，isPartOf→首页 WebSite
 *   '/#website'，mainEntity→ItemList) + ItemList——url 保持相对路径（绝对 URL
 *   是 ploykit useSEO 框架侧欠账，见下方 canonical 处注释，不在本页绕过）。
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
 *   ① "30 stickers" 硬编码于卡片渲染（showpiece pills + 余量卡姓名条）——
 *      多模板且张数不同后会失真；事实源是 template.json 的 sheets（5×6=30），
 *      等 DTO 透传张数后改为读取；
 *   ② shell.png 1.45MB 作 LCP 图——页面侧已 eager + fetchPriority，派生
 *      preview/WebP 属数据侧后续项；
 *   ③ canonical 相对路径是站点级 ploykit useSEO 欠账（origin 注入归框架）。
 * - 红线自检：零 JS（交互只有 <a href>，全部纯渲染 JSX）；新 img 全带
 *   width/height；装饰件 aria-hidden + alt=""；ploykit 遗留 token 类全清
 *   （text-foreground / text-muted-foreground / border-border /
 *   hover:border-primary / group-hover:text-primary 零残留）；marker/squiggle
 *   页内总数 = 3（H1 波浪 + lede 荧光 + FAQ 波浪），≤3 达标。
 *
 * 2026-11-10 自定义主题接入（唯一有意的零 JS 破例）：货架带之后新增
 * 「Make your own theme」区块（aria-labelledby=custom-themes），交互岛
 * CustomThemePanel（client fetch：POST/GET/DELETE /api/v1/themes + 生成
 * 管线联动 /editor?task= 深链）。宿主页 render:'static' + 默认 hydrate
 * 'load'——面板 SSR 首帧渲染与水合同形的 loading 壳，取数全在 effect
 * （rendering.md §4.3：登录态数据不进 prerender，未登录以服务端 401 为
 * 唯一判定）。区块白底章（py-12 + max-w-3xl px-6）与内容节同构，不新增
 * CutLine（通栏配额 2 已满）；SEO 上登录态内容对爬虫无意义，H2 文案按
 * 辅助区块尺度写、不进 H1 词位。
 */

/** 正文链接（照 sections.tsx gallery 链接语言：teal-ink + hover 手绘虚线）。 */
const BODY_LINK_CLS =
  'font-bold no-underline hover:[text-decoration:underline_dashed] hover:[text-underline-offset:4px]';

/**
 * T1：/templates 页 @graph JSON-LD（WebPage + ItemList）。
 * url/@id 全部相对路径——与站点 canonical 相对模式一致（绝对 URL 属 ploykit
 * useSEO 框架侧欠账，见 useSEO canonical 处注释，不在本页绕过）。
 * isPartOf 指向首页 WebSite 的 @id '/#website'（HomePage HomeJsonLd 同源）。
 */
function buildTemplatesGraph(list: TemplateInfo[]) {
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'WebPage',
        '@id': '/templates',
        url: '/templates',
        name: 'Free Printable Sticker Scene Templates',
        isPartOf: { '@id': '/#website' },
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

export function TemplatePickPage({ templates }: { templates?: TemplateInfo[] }) {
  const list = templates ?? MOCK_TEMPLATES;
  // showpiece 卡取列表首位；余量进网格（count-agnostic：1 张时网格退化为空槽）。
  const show = list[0];
  const rest = list.slice(1);
  // 空槽补位数：模板总数（含 showpiece）<3 时补 1-2 张刀版空位卡（spec §T4）。
  const slotCount = list.length > 0 && list.length < 3 ? 3 - list.length : 0;

  // og 图随列表首模板动态取（2026-11-08 P2 修复沿用），空列表回落首页同款。
  const ogImage = list[0] ? `/templates/${list[0].id}/og.jpg` : '/templates/room_shell_B/og.jpg';

  useSEO({
    // T1（2026-11-09 精雕轮）：60 字符精确值——printable 进 title 承接
    // "printable sticker scene templates" 长尾词；分隔符从 — 换 ·（主题词
    // 与站名词组各自完整，破折号句式让位给首页）。
    title: 'Free Printable Sticker Scene Templates · Sticker Scene Maker',
    // T1：重写 ≤160——free + printable sticker scene templates 前置，2.5D
    // isometric room / print at home / no sign-up 依次入段；上新话术改
    // count-agnostic（"more themes are on the way"，废除 "land weekly"
    // 频率承诺——§0 红线）。
    description:
      'Free printable sticker scene templates: pick a 2.5D isometric room, add the included stickers, print at home. No sign-up — more themes are on the way.',
    // T6 数据侧记录③：相对路径 canonical 是站点级 ploykit useSEO 欠账
    // （绝对 URL 需框架注入 origin），不在本页绕过。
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
            {/* T1：H1 换词——Printable 进 H1 承接长尾词；"Templates" 包
                relative span + Squiggle（照首页 H1 手法）。类阶用 2rem/5xl
                两档：本页标题短（4 词），不搬首页 lg:45px 三档偏方。 */}
            <h1 className="mk-heading text-[2rem] leading-[1.2] sm:text-5xl">
              Free Printable Sticker Scene{' '}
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

        {/* ---- 货架带：点阵纸面全宽，showpiece + 余量网格 + 空槽 ---- */}
        <section className="mk-paper-dots py-12" aria-label="Template shelf">
          <div className="mx-auto max-w-5xl px-6">
            {/* ---- T3 showpiece 卡：整卡一个 <a>（交互只有 href，零 JS）；
                行动钮是卡内末尾装饰 span（非 button），点击语义由外层 <a> 承担。 ---- */}
            {show && (
              <a
                href={`/templates/${show.id}`}
                className="relative grid no-underline items-center gap-8 lg:grid-cols-[1.1fr_1fr]"
              >
                {/* 左列拼贴：relative 容器，浮贴百分比定位错落。 */}
                <div className="relative">
                  <div className="mk-rot-r1">
                    {/* 主图进模切白框 + 近影档（--mk-shadow-near，照首页主框）；
                        eager + fetchPriority=high——本图即页面 LCP（透镜 5 P0），
                        余量卡保持 lazy（CLS 红线：w/h 双带）。
                        T6 数据侧记录②：shell.png 1.45MB 偏重，页面侧只做
                        提级，派生 preview/WebP 属数据侧后续项。 */}
                    <div className="mk-sticker" style={{ boxShadow: 'var(--mk-shadow-near)' }}>
                      <img
                        src={show.previewUrl}
                        alt={`${show.name} — 2.5D isometric room template preview`}
                        width={1152}
                        height={864}
                        loading="eager"
                        fetchPriority="high"
                        className="aspect-[4/3] w-full rounded-[10px] object-cover"
                      />
                    </div>
                  </div>
                  {/* 漂浮真贴纸（§2 ✅ 透明 RGBA 清单，mk-float-sticker 硬影随
                      alpha 轮廓）：装饰件 alt="" + 外层 aria-hidden + lazy。
                      画框左上（hidden sm:block——390 档负偏移易溢出，照首页
                      拼贴门禁经验）；毛线篮右下浮出。 */}
                  <div aria-hidden="true">
                    <img
                      src="/templates/room_shell_B/refs/style_wall_decor.png"
                      alt=""
                      width={308}
                      height={367}
                      loading="lazy"
                      className="mk-float-sticker mk-rot-l2 absolute top-[-8%] left-[-3%] hidden w-[18%] sm:block"
                    />
                    <img
                      src="/templates/room_shell_B/refs/style_center.png"
                      alt=""
                      width={351}
                      height={334}
                      loading="lazy"
                      className="mk-float-sticker mk-rot-r2 absolute right-[-2%] bottom-[-8%] w-[24%]"
                    />
                    {/* DieCellGrid 样条（doodles.tsx §U 契约直接消费，勿自建）：
                        白底卡体由使用方包（border-2 墨线 + bg-white + far 影 +
                        color 供 currentColor 笔），压拼贴左下 ~110px 档。 */}
                    <div
                      className="mk-rot-l2 absolute bottom-[-6%] left-[-3%] rounded-xl border-2 bg-white p-2"
                      style={{
                        borderColor: 'var(--mk-line)',
                        boxShadow: 'var(--mk-shadow-far)',
                        color: 'var(--mk-ink)',
                      }}
                    >
                      <DieCellGrid
                        thumbs={[
                          {
                            src: '/templates/room_shell_B/refs/style_center.png',
                            w: 351,
                            h: 334,
                          },
                          {
                            src: '/templates/room_shell_B/refs/style_rug_floor.png',
                            w: 435,
                            h: 346,
                          },
                        ]}
                        className="w-[110px]"
                      />
                    </div>
                  </div>
                  {/* Free 圆徽章压右上角（mk-rot-r2；RoundBadge 自带 aria-hidden，
                      Free 信息由右列可见 pill + 下方 sr-only 双兜底，照
                      sections.tsx L249-254）。 */}
                  <span className="mk-rot-r2 absolute -top-2 -right-2 z-10">
                    <RoundBadge text="Free" angle={0} />
                  </span>
                </div>
                {/* 右列：姓名 → pills → 描述段 → 行动钮（移动端即 图→名→pills
                    →钮 的堆叠序）。 */}
                <div>
                  <h2 className="mk-heading text-2xl">{show.name}</h2>
                  <div className="mt-3 flex flex-wrap items-center gap-2">
                    {/* 两枚 pill 拆自原句逐字（原 "Free … 30 stickers · Open →"）。
                        T6 数据侧记录①："30 stickers" 硬编码——多模板张数不同后
                        失真，待 DTO 透传 sheets 后改读。 */}
                    <span className="mk-pill mk-pill-free">Free</span>
                    <span className="mk-pill">30 stickers</span>
                  </div>
                  {/* 描述段：templateDescription() 逐字复用（templates.ts 既有
                      helper，关键词-rich，不新写）。 */}
                  <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
                    {templateDescription(show)}
                  </p>
                  <div className="mt-6">
                    {/* "Open this template →"：本轮唯一新微文案（count-agnostic），
                        装饰钮 span——视觉即主行动，实际链接就是整张卡。 */}
                    <span className="mk-btn mk-btn-primary mk-btn-lg">Open this template →</span>
                  </div>
                </div>
                {/* sr-only 兜底：徽章是装饰，Free 语义进读屏树。 */}
                <span className="sr-only">Free</span>
              </a>
            )}

            {/* ---- T4 余量网格：list.slice(1)；卡语言与首页精选区逐字同构 ---- */}
            {(rest.length > 0 || slotCount > 0) && (
              <ul
                className={`mt-10 grid gap-6 sm:grid-cols-2 lg:grid-cols-3 ${
                  // 网格帽（照 sections.tsx 精选区）：总数 <4 时给 li 加帽，
                  // 少量卡不被 1fr 拉成巨幅——本页网格子级是 li，选择器用 [&>li]。
                  list.length < 4 ? '[&>li]:max-w-xs' : ''
                }`}
              >
                {rest.map((t, i) => (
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
                            余量卡一律 lazy（LCP 是 showpiece 那张）。 */}
                        <img
                          src={t.previewUrl}
                          alt={`${t.name} — 2.5D isometric room template preview`}
                          width={1152}
                          height={864}
                          loading="lazy"
                          className="aspect-[4/3] w-full rounded-[10px] object-cover"
                        />
                      </div>
                      {/* 姓名条两行式（spec §T4）：第一行姓名 truncate，第二行
                          "30 stickers"（T6 记录①：同上硬编码，待 DTO 透传）。 */}
                      <div
                        className="mx-auto -mt-2.5 w-[86%] rounded-xl border-2 bg-white px-3 py-1.5"
                        style={{ borderColor: 'var(--mk-line)', boxShadow: 'var(--mk-shadow-far)' }}
                      >
                        <span
                          className="mk-heading block truncate text-base"
                          style={{ color: 'var(--mk-ink)' }}
                        >
                          {t.name}
                        </span>
                        <span className="mt-0.5 block text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
                          30 stickers
                        </span>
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
                ))}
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

            {/* ---- 空列表态（list.length===0）：删原裸灰字段，改 2 张空槽卡 +
                带锚文本出链的一段话——死胡同变出口（spec §T4）。出链文案是
                T4 授权的新文案位（锚文本带词，spec §T5 同款锚）。 ---- */}
            {list.length === 0 && (
              <div>
                <ul className="grid gap-6 sm:grid-cols-2 [&>li]:max-w-xs">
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

        {/* ---- 自定义主题区块（2026-11-10 接入）：交互岛。
            宿主页 render:'static'——区块取数走客户端 fetch（登录态数据不做
            prerender），SSR 首帧渲染 loading 壳、水合后拉取（rendering.md
            §4.3：未登录判定以服务端 401 为唯一真相）。区块是白底章（py-12
            + max-w-3xl px-6，与下方内容节同构）；章间仍靠白底与点阵带交界
            成缝，不新增 CutLine（本页通栏配额 = 2 已占满，见文件头）。交互
            细节与 API 契约见 components/CustomThemePanel.tsx 与
            lib/customThemes.ts 文件头。SEO 取舍：登录态个性化内容对爬虫无
            意义，标题文案按辅助区块尺度写（不进 H1 词位、不抢主词）。 ---- */}
        <section className="py-12" aria-labelledby="custom-themes">
          <div className="mx-auto max-w-3xl px-6">
            <h2 id="custom-themes" className="mk-heading text-2xl sm:text-3xl">
              Make your own theme
            </h2>
            <p className="mt-4 text-base leading-7" style={{ color: 'var(--mk-ink)' }}>
              The shelf above is hand-drawn — but your room does not have to be.
              Describe any theme in one sentence and the planner drafts a full
              2.5D room with its own 30-sticker pack: five printable sheets, the
              same snap-into-place angles as every template here.
            </p>
            <CustomThemePanel />
          </div>
        </section>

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
