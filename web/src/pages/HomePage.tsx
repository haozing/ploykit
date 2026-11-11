import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';
import type { TemplateInfo } from '../lib/templates';
import { MOCK_TEMPLATES } from '../lib/templates';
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
import { jsonLd } from '../lib/jsonld';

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
 *   寄样卡（裁决 5 采纳，md 起）：3×2 虚线刀版格 + 2 格真贴纸缩略 + 卡角
 *   微缩剪刀，叠拼贴右下避让毛线篮，整卡 aria-hidden；画框/圆毯浮贴去掉
 *   lg 门禁恢复移动端显示（负偏移收在小百分位内不出视口）。
 * - 红线自检：SEO/JSON-LD/全部既有文案一字不动；新 img 全带 w/h + lazy
 *   （壳图 eager + fetchPriority 是 LCP 例外）；装饰件 alt="" + aria-hidden；
 *   零 JS（DieCell/寄样卡均为纯渲染 JSX，无 hook）。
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
      {
        '@type': 'WebSite',
        '@id': '/#website',
        name: SITE_NAME_EN,
        url: '/',
        inLanguage: 'en',
      },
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
 * 寄样卡刀版格单元（2026-11-09 精雕轮 spec §D.5）：单格虚线刀版轮廓。
 * 虚线双轨定规：盒框虚线走 CSS border-dashed，裁切母题走 SVG——这里
 * 是刀版格所以用 SVG dashed rect（strokeDasharray 对齐 CutLine 的 7 6
 * 节距语言，等比缩小）。纯渲染 SVG，零 hook，SSR 安全。
 */
function DieCell() {
  return (
    <svg viewBox="0 0 40 40" className="block w-full" fill="none" aria-hidden="true">
      <rect
        x={1}
        y={1}
        width={38}
        height={38}
        rx={6}
        stroke="currentColor"
        strokeWidth={1.5}
        strokeDasharray="3.5 3"
      />
    </svg>
  );
}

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
        <section className="mx-auto max-w-5xl px-6 pt-10 pb-12">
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
            {/* Hero 展示区 →「打印桌拼贴」（spec §6）：壳图进模切白框微旋，
                eager + 固有尺寸防 CLS 命中 LCP；四周漂浮透明真贴纸（硬影随
                alpha 轮廓），容器 relative + 百分比定位错落；压角贴纸偏移都
                收在小百分位内，绝不横向溢出。
                2026-11-09 精雕轮（spec §D.5）：容器收 lg:w-[95%] mx-auto 让
                拼贴在桌面档收紧居中；rug 浮贴前移到主框 div 之前（DOM 在前 =
                被主框压住左半，半藏景深，定位类不变）；画框/圆毯浮贴去掉
                lg 门禁恢复移动端显示（负偏移在小百分位内，不出视口）。 */}
            <div className="relative mx-auto lg:w-[95%]">
              {/* rug 浮贴（提前到主框之前 = 半藏景深，spec §D.5）。
                  装饰物 alt="" + 外层 aria-hidden；lazy。 */}
              <div aria-hidden="true">
                <img
                  src="/templates/room_shell_B/refs/style_rug_floor.webp"
                  alt=""
                  width={435}
                  height={346}
                  loading="lazy"
                  className="mk-float-sticker mk-rot-l1 absolute bottom-[-6%] left-[-3%] w-[22%]"
                />
              </div>
              <div className="mk-rot-r1">
                {/* 主框挂近影档（spec §D.5 / A.3：--mk-shadow-near = 5px 5px 0，
                    拼贴里「被拿起」的最近一层；默认 3px 档留给卡片系统）。 */}
                <div className="mk-sticker" style={{ boxShadow: 'var(--mk-shadow-near)' }}>
                  {/* 画中贴纸包裹层（spec §D.5）：贴纸贴进 shell 场景内
                      （左墙挂画框、地板铺圆毯）＝「场景完成态」叙事；百分比
                      相对图区起猜（2026-11-09），QA 截图迭代定稿。 */}
                  <div className="relative">
                    {/* 壳图：eager + LCP 地位不变；精雕轮再提 fetchPriority=high
                        （spec §D.6，React 19 驼峰 props，渲染为 fetchpriority）。 */}
                    <img
                      src="/templates/room_shell_B/shell.webp"
                      alt="A 2.5D isometric room scene — two walls and a floor ready to be filled with printable stickers"
                      width={1152}
                      height={864}
                      loading="eager"
                      fetchPriority="high"
                      className="w-full rounded-[10px] object-cover"
                    />
                    {/* 画中贴纸：装饰件 alt="" + aria-hidden + lazy + w/h
                        （CLS 红线；绝对定位不占布局流，双重保险）。 */}
                    <img
                      src="/templates/room_shell_B/refs/style_wall_decor.webp"
                      alt=""
                      width={308}
                      height={367}
                      loading="lazy"
                      aria-hidden="true"
                      /* 2026-11-09 QA 迭代1：18%/22%/16% 起猜值正压左墙自带的窗洞
                         （窗占 x 16-24.3% / y 26-45%），且左上角越过墙顶线；移到
                         窗右与背角之间的空墙带（26.5-39.5%），顶 17% 避墙顶、
                         底 36% 避踢脚线，宽收 12% 适配窄带。 */
                      className="absolute left-[26.5%] top-[17%] w-[12%]"
                    />
                    <img
                      src="/templates/room_shell_B/refs/style_rug_floor.webp"
                      alt=""
                      width={435}
                      height={346}
                      loading="lazy"
                      aria-hidden="true"
                      /* 2026-11-09 QA 迭代1：36%/bottom-10% 时地毯左下象限悬出
                         地板前缘（悬在台面侧板/奶油底上）；上移右移到 38% /
                         bottom-15%，整椭圆回到木地板面内（对照 shell 地板菱形
                         前缘斜线逐点核算）。 */
                      className="absolute bottom-[15%] left-[38%] w-[20%]"
                    />
                  </div>
                </div>
              </div>
              {/* 漂浮真贴纸（§2 ✅ 清单）：装饰物 alt="" + 外层 aria-hidden；lazy。
                  style_center=毛线篮右下（精雕轮放大到 sm:w-[30%]，
                  spec §D.5）/ style_wall_decor=画框左上（移动端恢复显示）。 */}
              <div aria-hidden="true">
                <img
                  src="/templates/room_shell_B/refs/style_wall_decor.webp"
                  alt=""
                  width={308}
                  height={367}
                  loading="lazy"
                  /* 2026-11-09 QA 迭代1：平板 768 单栏档下 -12% 上飘（≈-65px）
                     超过栅格 gap-10（40px），贴纸盖住上方 honest note 末行；
                     收到 -5%（-33px 含旋出仍在 gap 内），lg 双栏拼贴与文案
                     分列、无遮字面，恢复原 -12% 高位层叠。left 同理 768 档
                     -3% 旋出左缘 2px，收到 -2%，lg 恢复 -3%。 */
                  className="mk-float-sticker mk-rot-l2 absolute left-[-2%] top-[-5%] w-[20%] lg:left-[-3%] lg:top-[-12%]"
                />
                <img
                  src="/templates/room_shell_B/refs/style_center.webp"
                  alt=""
                  width={351}
                  height={334}
                  loading="lazy"
                  className="mk-float-sticker mk-rot-r2 absolute bottom-[-8%] right-[-2%] w-[24%] sm:w-[30%]"
                />
              </div>
              {/* 寄样卡（2026-11-09 精雕轮 spec §D.5 / 全局裁决 5 采纳）：md 起
                  叠在拼贴右下、毛线篮上侧避让——「信里附来的刀版样张」呼应
                  寄样母题：3×2 虚线刀版格（SVG dashed rect），两格嵌真贴纸
                  缩略、余格空刀版待裁；卡角微缩剪刀（自绘墨线，与 CutLine
                  指环+交叉刃同语言）；mk-rot-l2 + far 影 + 白底墨线卡体。
                  定位/尺寸为起猜值，QA 截图迭代定稿；整卡 aria-hidden 纯装饰
                  （缩略图亦 alt=""）。 */}
              <div
                aria-hidden="true"
                className="mk-rot-l2 absolute bottom-[28%] right-[2%] hidden w-[150px] rounded-xl border-2 bg-white p-2 md:block"
                style={{
                  borderColor: 'var(--mk-line)',
                  boxShadow: 'var(--mk-shadow-far)',
                  color: 'var(--mk-ink)',
                }}
              >
                {/* 卡角微缩剪刀：压出卡缘一半，像样张刚裁下来 */}
                <svg
                  viewBox="0 0 26 20"
                  className="absolute -left-2 -top-2 w-6"
                  fill="none"
                  aria-hidden="true"
                >
                  <ellipse cx={5} cy={6} rx={2.8} ry={2.3} stroke="currentColor" strokeWidth={1.5} />
                  <ellipse cx={5} cy={14} rx={2.8} ry={2.3} stroke="currentColor" strokeWidth={1.5} />
                  <path
                    d="M7.5 7 Q13 10.5 20 12.5"
                    stroke="currentColor"
                    strokeWidth={1.5}
                    strokeLinecap="round"
                  />
                  <path
                    d="M7.5 13 Q13 9.5 20 7.5"
                    stroke="currentColor"
                    strokeWidth={1.5}
                    strokeLinecap="round"
                  />
                </svg>
                {/* 3×2 刀版格：格 1 嵌毛线篮缩略、格 5 嵌五斗柜缩略（对角错落） */}
                <div className="grid grid-cols-3 gap-[3px]">
                  <span className="relative">
                    <DieCell />
                    <img
                      src="/templates/room_shell_B/refs/style_center.webp"
                      alt=""
                      width={351}
                      height={334}
                      loading="lazy"
                      className="absolute left-[12%] top-[12%] h-[76%] w-[76%] object-contain"
                    />
                  </span>
                  <DieCell />
                  <DieCell />
                  <DieCell />
                  <span className="relative">
                    <DieCell />
                    <img
                      src="/templates/room_shell_B/refs/style_wall_left.webp"
                      alt=""
                      width={196}
                      height={373}
                      loading="lazy"
                      className="absolute left-[12%] top-[12%] h-[76%] w-[76%] object-contain"
                    />
                  </span>
                  <DieCell />
                </div>
              </div>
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
              {/* 装饰星光（doodles 自带 aria-hidden，明确装饰位）。
                  2026-11-09 精雕轮：左上 Sparkle w-8→w-10（spec §D.5）。 */}
              <span className="absolute left-[10%] top-[6%] hidden sm:block">
                <Sparkle className="w-10" />
              </span>
              <span className="absolute bottom-[10%] right-[24%]">
                <Sparkle className="w-5" />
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
