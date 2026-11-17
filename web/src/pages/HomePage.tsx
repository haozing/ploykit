import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';
import { MOCK_TEMPLATES, exportPreviewUrl, sceneUrl, type TemplateInfo } from '../lib/templates';
import type { WorkListItem } from '../lib/works';
import { CutLine, Sparkle, Squiggle } from '../components/home/doodles';
import {
  CtaSection,
  FaqSection,
  FeaturedSection,
  SellingPointsSection,
  StepsSection,
} from '../components/home/sections';
import type { FaqItem, SellingPoint, Step } from '../components/home/sections';
import { jsonLd, WEBSITE_NODE } from '../lib/jsonld';

/**
 * 工具站首页（docs/12 §2 全节落地，漏斗序六节，文案英文）。
 *
 * render: 'static'——SSR 禁区（rendering.md §4.3）：不用 useAuth/useQuery/
 * lazy/Intl；交互只有 <a href> 跳转。数据走 Go Loader props（'/' 的
 * Loader 返回 { templates, works }，renderx.go/cmd/render 双处注册）：
 *   - templates 缺省（vite dev 直开/Loader 未接线）→ MOCK_TEMPLATES 兜底
 *     （TemplatePickPage 同款可选 props 模式）；
 *   - works **没有 mock**（任务红线：勿硬编码作品）——Loader 未注入或
 *     /assets/works/index.json 缺失/为空时，精选作品块整块降级为
 *     「Coming soon」占位，主线把数据拷进 public/assets/works/ 即自动点亮。
 *
 * SEO（docs/12 §3）：title 逐字定稿 `Sticker Scene Maker — Free AI Sticker
 * Maker Online`；H1 唯一；JSON-LD（WebSite + WebApplication offers price 0 +
 * FAQPage）内联 body——renderx head 栅栏禁 script，照 HomePage 既有做法。
 * 2026-11-08 SEO 审计修订（docs/seo-sticker-maker-vs-3d-sticker-maker…md）：
 * description ≤160 字符且含核心词；H1 回填 "Sticker Maker" 连续词组；
 * "Export the sticker pack" 字眼 + 场景成品图分享露出（三件套补角）；
 * P2 解压句（relaxing/no timers）+ P3 卖家钩子；FAQ 去除"别买书"替代
 * 框架，改 §8.7 refill 入口。
 * CWV：全部卡片图带 width/height（CLS）；营销页零业务 JS（INP）；hero 图
 * eager（LCP）。
 *
 * 2026-11-09「黑白可爱贴纸手账风」改造（tmp/home-restyle-spec.md §6，Agent B）：
 * - Hero 改「打印桌拼贴」：shell.png 进 .mk-sticker 模切白框 + 微旋（eager 与
 *   LCP 地位不变）；四周漂浮 §2 ✅ 清单的 style_* 透明贴纸（.mk-float-sticker
 *   硬影随 alpha 轮廓；refs 里带背景裁切的 bear/plant/rug/frame 等禁用）；
 *   RoundBadge("Print & cut!") + Sparkle 点缀；底部通栏 CutLine 收边。
 * - 非 Hero 六节抽到 components/home/sections.tsx；本文件保留 SEO/JSON-LD/
 *   文案数据（与 JSON-LD 同源）/组合。
 * - 红线自检：SEO/JSON-LD/H1/既有英文文案一字不动；新增微文案只有装饰徽章
 *   （"Print & cut!"，aria-hidden）；emoji 图标全部退役（卖点区换自绘墨线
 *   SVG，Coming soon/作品卡去 🖼✂ 字符）。
 *
 * 2026-11-09 精雕轮（tmp/home-polish-spec.md §D + 全局裁决 3/5，Agent D）：
 * - 动线：honest note 整块后置到信任 pills 之后（文案逐字不动），主 CTA
 *   上移进首屏；hero pt-14→pt-10（裁决 3 间距收紧）；主钮 mk-btn-lg、
 *   壳图 fetchPriority=high（LCP 提级，spec §D.6）。
 * - 版式：H1 折行修正 text-[2rem]/sm:text-5xl/lg:text-[45px]（文本逐字
 *   不动，桌面破折号拉回行尾、移动 5 行并 4 行）；"No sign-up" pill 升
 *   mk-pill-free（裁决 7 配色由 A 的 --mk-accent-ink 保证 AA）。
 * - 拼贴组合拳（spec §D.5，定位/尺寸全部是起猜值，QA 截图迭代定稿）：
 *   画中贴纸（画框贴左墙/圆毯贴地板，进 shell 图的 relative 包裹层）＝
 *   「场景完成态」叙事；主框挂 --mk-shadow-near 近影档；毛线篮放大
 *   sm:w-[30%]；rug 浮贴前移到主框 div 之前（DOM 先 = 被主框压住左半，
 *   半藏景深）；"Print & cut!" 直挂 mk-badge-round--lg（RoundBadge 契约
 *   只收 text/angle，不改 doodles，见徽章处注释）；左上 Sparkle w-8→w-10；
 *   寄样卡（裁决 5 采纳，md 起）：2026-11-13 改为真实导出预览纸样裁切 +
 *   卡角微缩剪刀，叠拼贴右下避让毛线篮，整卡 aria-hidden；画框/圆毯浮贴去掉
 *   lg 门禁恢复移动端显示（负偏移收在小百分位内不出视口）。
 * - 红线自检：SEO/JSON-LD/全部既有文案一字不动；新 img 全带 w/h + lazy
 *   （壳图 eager + fetchPriority 是 LCP 例外）；装饰件 alt="" + aria-hidden；
 *   零 JS（寄样卡为纯渲染 JSX，无 hook）。
 */

/** 卖点区（docs/12 §2.2 差异化核心："From Screen to Real Stickers"）。
 *  2026-11-09：emoji 字段 → icon 种类（自绘墨线 SVG 见 sections.tsx InkIcon），
 *  title/desc 原文未动。 */
const SELLING_POINTS: SellingPoint[] = [
  {
    icon: 'scissors',
    title: 'Print at Home',
    desc: 'Every scene exports as print-ready pages with crop lines for A4 and A3 paper, plus a 100mm check strip so you can verify true size before cutting. No sticker machine needed — scissors are enough.',
  },
  {
    icon: 'room',
    title: 'Full Backdrop',
    desc: 'Scenes are not loose stickers floating on white. Each one ships with its full room backdrop, printable from 300 to 600 mm wide, so your stickers stand inside a little world instead of on a bare page.',
  },
  {
    icon: 'factory',
    title: 'Factory Die-Cut',
    desc: 'Want crisp machine-cut edges? The export bundle includes a factory-ready PDF with CutContour spot-color outlines plus a sticker asset ZIP that professional die-cut shops accept as-is. Creators: the same export is where your own sticker book starts.',
  },
];

/** How-it-works 三步（docs/12 §2.3：Pick → Place → Print）。 */
const STEPS: Step[] = [
  {
    n: '1',
    title: 'Pick a room',
    desc: 'Choose a 2.5D isometric room template. The perspective grid — two walls and a floor — is already calibrated, so everything you add fits the scene.',
  },
  {
    n: '2',
    title: 'Place your stickers',
    desc: 'AI-designed sticker packs fill your sidebar. Drag them in: furniture leans on walls, rugs lie flat on the floor, and snapping keeps every piece in perspective.',
  },
  {
    n: '3',
    title: 'Print & play',
    desc: 'Export the sticker pack, print at home on A4 or A3, and stand your little world on a desk or shelf — or share the finished scene as an image, ready to post or pin.',
  },
];

/** FAQ 六问（docs/12 §2.5 原文要点，英文；JSON-LD FAQPage 与此同源）。 */
const FAQ: FaqItem[] = [
  {
    q: 'Is it really free?',
    a: 'Yes. Every room template and every style is free, with no sign-up and no account. Your scenes are saved in your own browser and exporting is free. Paid extras (credit packs, theme packs, commercial licensing) are planned but are not for sale yet — when that changes, this page and the pricing page will say so plainly.',
  },
  {
    q: 'Can I print at home?',
    a: 'Yes — that is the whole point. Exports include print-ready pages with crop lines sized for A4 and A3 paper plus a 100mm check strip, so you can cut stickers with ordinary scissors and stand them inside the printed room backdrop.',
  },
  {
    q: 'Do I need a sticker scene book?',
    a: 'No — you build scenes right here in your browser, for free. And if you already own a paper sticker scene book, you can refill it from your own printer when the stickers run out: one pack of sticker paper prints dozens of sheets.',
  },
  {
    q: 'What is 2.5D isometric?',
    a: 'A 2.5D scene is a room drawn from a fixed isometric angle — two walls and a floor that looks three-dimensional but stays a flat image. All stickers are pre-drawn at the same angle, so when they snap onto the walls or floor they read as part of the room.',
  },
  {
    q: 'Can I use my own photos?',
    a: 'Not yet. The editor works with AI-designed template stickers today; uploading your own photos as stickers is on the roadmap for a future update and will be announced on this site.',
  },
  {
    q: 'Can I sell stickers?',
    a: 'Not yet as a licensed option. You own the scenes you create, but commercial-use licensing tiers are planned rather than available today — see the Terms page for what you can do with your creations right now.',
  },
];

/** 首页 JSON-LD（docs/12 §3）：WebSite + WebApplication（offers price 0）+ FAQPage。 */
function HomeJsonLd() {
  const data = {
    '@context': 'https://schema.org',
    '@graph': [
      WEBSITE_NODE,
      {
        '@type': 'WebApplication',
        name: SITE_NAME_EN,
        applicationCategory: 'DesignApplication',
        operatingSystem: 'Web',
        url: '/',
        description:
          'Free online sticker scene maker: AI-designed 2.5D sticker packs, drag & drop room editor, print-at-home pages and factory die-cut exports.',
        offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
      },
      {
        '@type': 'FAQPage',
        mainEntity: FAQ.map((f) => ({
          '@type': 'Question',
          name: f.q,
          acceptedAnswer: { '@type': 'Answer', text: f.a },
        })),
      },
    ],
  };
  return (
    <script
      type="application/ld+json"
      dangerouslySetInnerHTML={{ __html: jsonLd(data) }}
    />
  );
}

/**
 * 寄样卡（2026-11-09 精雕轮 spec §D.5）——2026-11-13 已改为真实导出预览裁切
 * （print-sheet.webp 下部贴纸区），不再需要手绘刀版格单元。
 */

export function HomePage({
  templates,
  works,
}: {
  templates?: TemplateInfo[];
  works?: WorkListItem[];
}) {
  useSEO({
    title: 'Sticker Scene Maker — Free AI Sticker Maker Online',
    // 2026-11-08 SEO 审计修订：≤160 字符 + 核心词 "sticker maker" 进首段
    // （原 174 字符且零核心词，搜索词在 SERP 摘要无加粗信号）。
    description:
      'Free AI sticker maker: build cozy 2.5D sticker scenes, then print at home with crop lines or export a factory die-cut pack. No sign-up.',
    canonical: '/',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogType: 'website',
    ogImage: '/templates/room_shell_B/og.jpg',
    ogImageAlt: `${SITE_NAME_EN} — a 2.5D isometric room scene filled with printable stickers`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });

  // 模板卡数据：Loader 未接线时回落 mock（room_shell_B 真实资产，非假图）；
  // 精选区取前 6。作品卡：无 mock，空 = Coming soon 占位（见文件头注释）。
  const tplList = (templates ?? MOCK_TEMPLATES).slice(0, 6);
  const workList = (works ?? []).slice(0, 4);

  return (
    <div>
      <SiteHeader />
      <main>
        {/* ---- §2.1 Hero：H1 唯一；主 CTA → /editor，次 CTA → /templates ---- */}
        {/* 2026-11-09 精雕轮（spec §D.3 / 全局裁决 3）：pt-14→pt-10，hero 与
            站头距离收紧，主 CTA 连同拼贴整体上移进首屏。 */}
        <section className="mx-auto max-w-6xl px-6 pt-10 pb-12 md:pb-24">
          {/* 2026-11-13 v3：hero 单独放宽到 max-w-6xl（其余节保持 max-w-5xl）——
              右栏多出 ~50px 让右下「导出预览」对比卡里的贴纸网格可辨认；
              md 起 pb-24 给对比卡 -bottom-16% 的下探留空间。 */}
          <div className="grid items-center gap-10 lg:grid-cols-[1.1fr_1fr]">
            <div>
              {/* H1 双词同构（2026-11-08 审计）：L1 品牌词 + "Sticker Maker" 连续
                  词组（原 H1 被 Scene 隔开，L2 词组半边落空），little world 情绪钩保留。
                  2026-11-09：文本逐字不动，仅给 "Little World" 包 span 加手绘波浪
                  下划线（spec §6 关键词强调位；Squiggle aria-hidden 不进无障碍树）。
                  2026-11-09 精雕轮（spec §D.2）：折行修正 2rem→5xl→45px 三档——
                  桌面破折号拉回行尾、移动端 5 行并 4 行；文本依旧逐字不动。 */}
              <h1 className="mk-heading text-[2rem] leading-[1.2] sm:text-5xl lg:text-[45px]">
                Sticker Scene Maker — The Free AI Sticker Maker for Your{' '}
                <span className="relative inline-block">
                  Little World
                  <Squiggle className="absolute -bottom-2 left-0 h-2 w-full" />
                </span>
              </h1>
              <p className="mt-4 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
                AI-designed stickers · drag &amp; drop ·{' '}
                <span className="mk-marker">print at home</span>. Build cozy 2.5D
                sticker scenes — no timers, no scores, just the relaxing snap of
                stickers falling into place — then turn them into paper stickers
                you can hold.
              </p>
              <div className="mt-6 flex flex-wrap items-center gap-3">
                {/* 零依赖跳转：<a href> 在预渲染 HTML 里直接可用，不依赖水合。
                    2026-11-09 精雕轮（spec §D.6）：主钮挂 mk-btn-lg 大尺寸档
                    （padding/字号由 A 的类给），转化主行动作视觉权重提级。 */}
                <a href="/editor" className="mk-btn mk-btn-primary mk-btn-lg">
                  Open the Editor — Free
                </a>
                <a href="/templates" className="mk-btn mk-btn-ghost">
                  Browse Templates
                </a>
              </div>
              {/* 信任行（文本不变）：拆成三枚 mk-pill 徽章（spec §6）。
                  2026-11-09 精雕轮（spec §D.4）："No sign-up" 是免费心智主钩，
                  升 mk-pill-free 橙点睛（文案不动，配色 AA 由 A 修正）。 */}
              <div className="mt-4 flex flex-wrap items-center gap-2">
                <span className="mk-pill mk-pill-free">No sign-up</span>
                <span className="mk-pill">Autosaved locally</span>
                <span className="mk-pill">Print-ready</span>
              </div>
              {/* honest note 后置（2026-11-09 精雕轮 spec §D.1 / 全局裁决）：
                  整块移到信任 pills 之后，让位给主 CTA 进首屏；免责语义仍在
                  转化动作附近，文案逐字不动。 */}
              <p className="mt-4 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
                Honest note: today you play with AI-designed packs that are ready
                to go — typing your own prompts arrives in a future update.
              </p>
            </div>
            {/* Hero 展示区 →「完整造景 vs 打印纸样」对比（2026-11-13 v2 用户裁决：
                要 AI 造好的整间房 + 预览图形成"造景→纸"对比，不是单张平铺）。
                主卡 = scene.webp（房间装满家具的成品造景，eager + 固有尺寸防
                CLS 命中 LCP）；对比卡 = showcase.webp（同一套模板的平铺纸样，
                纸上房间+贴纸+虚线），叠右下角 + "Prints as" 引线标签。
                移动端对比卡改为文档流内第二张（不做绝对定位，避免遮挡）。 */}
            <div className="relative mx-auto lg:w-[95%]">
              {/* 主卡（造景）。【2026-11-13 v5 用户裁决】改回旋转样式——
                  mk-rot-r1（+1.5°）+ near 影（大件在拼贴里「被拿起」的最近层）；
                  下方对比卡 mk-rot-l2（-2°）反向起拍，贴纸册页的随手叠放感。 */}
              <div className="mk-rot-r1">
                <div
                  className="mk-sticker relative"
                  style={{ boxShadow: 'var(--mk-shadow-near)' }}
                >
                  {/* 2026-11-13 responsive hero：显示 465px（2x=930），srcset 给
                      960w 档——原来唯一 1280 源在窄屏白load 92KB（Lighthouse
                      "Improve image delivery"）。1280 仍作大屏 2x/1.5x 兜底。 */}
                  <img
                    src={sceneUrl('room_shell_B')}
                    srcSet={`/templates/room_shell_B/scene-960.webp 960w, ${sceneUrl('room_shell_B')} 1280w`}
                    sizes="(min-width: 1024px) 465px, (min-width: 640px) 80vw, 92vw"
                    alt="A finished Warm Cabin sticker scene — every sticker placed on the walls and floor, furniture arranged into a cozy room"
                    width={1280}
                    height={960}
                    loading="eager"
                    fetchPriority="high"
                    className="w-full rounded-[10px] object-cover"
                  />
                  <span
                    aria-hidden="true"
                    className="absolute left-3 top-3 inline-flex items-center rounded-full bg-white/92 px-2.5 py-1 text-[11px] font-semibold shadow"
                    style={{ color: 'var(--mk-ink)' }}
                  >
                    Finished scene
                  </span>
                </div>
              </div>
              {/* 对比卡 = **商品展示卡 export-preview**（2026-11-13 用户裁决：
                  右下角要放导出视角那张，不是 AI 桌面平铺图）。图由
                  tmp/themes-batch/produce.py build_export_preview() 本地合成
                  （2026-11-17 C2 定稿）：微暖底 + 左上成品 + 右上背景 +
                  下方全件白边贴纸 + 柔影，900×1288；重导走
                  tmp/dock-unify/regen_previews.py。
                  【2026-11-13 v5 用户裁决】恢复 mk-rot-l2 旋转 + 右下角外探
                  定位（-right/-bottom 负偏移）；far 影（小件远影档）。
                  md 起叠右下；移动端落文档流跟在主卡后，不遮挡。 */}
              <div className="mk-rot-l2 relative mx-auto mt-5 w-[82%] md:absolute md:-bottom-[12%] md:-right-[7%] md:mt-0 md:w-[46%]">
                <div
                  className="mk-sticker bg-white p-1.5"
                  style={{ boxShadow: 'var(--mk-shadow-far)' }}
                >
                  <img
                    src={exportPreviewUrl('room_shell_B')}
                    alt="The editor's export preview for this scene — the printed sheet with the room render, a bare backdrop, and every sticker laid out with dashed cut lines"
                    width={900}
                    height={1288}
                    loading="lazy"
                    className="w-full rounded-[8px]"
                  />
                </div>
                {/* 引线标签：造景 → 导出预览 的因果关系（装饰，aria-hidden） */}
                <span
                  aria-hidden="true"
                  className="absolute -left-3 -top-3 inline-flex items-center gap-1 rounded-full bg-white px-2.5 py-1 text-[11px] font-semibold shadow"
                  style={{ color: 'var(--mk-ink)' }}
                >
                  Exports as this pack ↓
                </span>
              </div>
              {/* 2026-11-13 v2：漂浮真贴纸与寄样卡整块退役——hero 改「造景 vs
                  纸样」双卡对比后，右下角已由对比卡占位，再叠装饰件会互相遮挡；
                  Print & cut! 徽章与 Sparkle 保留（裁切母题不丢）。 */}
              {/* "Print & cut!" 徽章（spec §D.5）：RoundBadge 组件契约只收
                  text/angle、无法外挂 --lg 尺寸类，且不改 doodles——故直接
                  组合 A 的 mk-badge-round + mk-badge-round--lg（视觉等价
                  RoundBadge(angle=6)，aria-hidden 一致）；字号由 --lg 的 rem
                  值定，外层字号类不参与（em padding 随 --lg 自放大）。 */}
              <span className="absolute right-[-2%] top-[-10%] z-10">
                <span
                  aria-hidden="true"
                  className="mk-badge-round mk-badge-round--lg"
                  style={{ transform: 'rotate(6deg)' }}
                >
                  Print &amp; cut!
                </span>
              </span>
              {/* 装饰星光（doodles 自带 aria-hidden）。
                  2026-11-13 v4：左下这枚压在对片贴纸格上（QA 截图），退役；
                  只留左上角外一枚，做裁切页角的点缀。 */}
              <span className="absolute left-[-4%] top-[-7%] hidden sm:block">
                <Sparkle className="w-9" />
              </span>
            </div>
          </div>
          {/* hero 底部通栏裁切线收边（spec §6）。 */}
          <CutLine className="mt-10 w-full" />
        </section>

        {/* ---- §2.2-§2.6：非 Hero 六节（视觉实现见 components/home/sections.tsx） ---- */}
        <SellingPointsSection points={SELLING_POINTS} />
        <StepsSection steps={STEPS} />
        <FeaturedSection templates={tplList} works={workList} />
        <FaqSection items={FAQ} />
        <CtaSection />
      </main>
      <SiteFooter />
      <HomeJsonLd />
    </div>
  );
}
