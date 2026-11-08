import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';
import type { TemplateInfo } from '../lib/templates';
import { MOCK_TEMPLATES } from '../lib/templates';
import type { WorkListItem } from '../lib/works';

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
 */

/** 卖点区（docs/12 §2.2 差异化核心："From Screen to Real Stickers"）。 */
const SELLING_POINTS = [
  {
    emoji: '✂',
    title: 'Print at Home',
    desc: 'Every scene exports as print-ready pages with crop lines for A4 and A3 paper, plus a 100mm check strip so you can verify true size before cutting. No sticker machine needed — scissors are enough.',
  },
  {
    emoji: '🖼',
    title: 'Full Backdrop',
    desc: 'Scenes are not loose stickers floating on white. Each one ships with its full room backdrop, printable from 300 to 600 mm wide, so your stickers stand inside a little world instead of on a bare page.',
  },
  {
    emoji: '🏭',
    title: 'Factory Die-Cut',
    desc: 'Want crisp machine-cut edges? The export bundle includes a factory-ready PDF with CutContour spot-color outlines plus a sticker asset ZIP that professional die-cut shops accept as-is. Creators: the same export is where your own sticker book starts.',
  },
];

/** How-it-works 三步（docs/12 §2.3：Pick → Place → Print）。 */
const STEPS = [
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
const FAQ = [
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
      dangerouslySetInnerHTML={{ __html: JSON.stringify(data) }}
    />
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
        <section className="mx-auto grid max-w-5xl items-center gap-10 px-6 pt-14 pb-10 lg:grid-cols-[1.1fr_1fr]">
          <div>
            {/* H1 双词同构（2026-11-08 审计）：L1 品牌词 + "Sticker Maker" 连续
                词组（原 H1 被 Scene 隔开，L2 词组半边落空），little world 情绪钩保留。 */}
            <h1 className="mk-heading text-4xl leading-tight sm:text-5xl">
              Sticker Scene Maker — The Free AI Sticker Maker for Your Little
              World
            </h1>
            <p className="mt-4 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
              AI-designed stickers · drag &amp; drop · print at home. Build cozy
              2.5D sticker scenes — no timers, no scores, just the relaxing snap
              of stickers falling into place — then turn them into paper
              stickers you can hold.
            </p>
            <p className="mt-3 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
              Honest note: today you play with AI-designed packs that are ready
              to go — typing your own prompts arrives in a future update.
            </p>
            <div className="mt-6 flex flex-wrap items-center gap-3">
              {/* 零依赖跳转：<a href> 在预渲染 HTML 里直接可用，不依赖水合 */}
              <a href="/editor" className="mk-btn mk-btn-primary">
                Open the Editor — Free
              </a>
              <a href="/templates" className="mk-btn mk-btn-ghost">
                Browse Templates
              </a>
            </div>
            <p className="mt-4 text-sm font-bold" style={{ color: 'var(--mk-blue-deep)' }}>
              No sign-up · Autosaved locally · Print-ready
            </p>
          </div>
          {/* Hero 展示区（奶油底，docs/12 §4 内容层暖色位）；图带固有尺寸防 CLS，
              eager 命中 LCP。 */}
          <div className="mk-soft rounded-3xl p-4">
            <img
              src="/templates/room_shell_B/shell.png"
              alt="A 2.5D isometric room scene — two walls and a floor ready to be filled with printable stickers"
              width={1152}
              height={864}
              loading="eager"
              className="w-full rounded-2xl border-2 border-white object-cover"
            />
          </div>
        </section>

        {/* ---- §2.2 卖点区：From Screen to Real Stickers（竞品没人占的位） ---- */}
        <section className="mx-auto max-w-5xl px-6 py-10" aria-labelledby="selling-points">
          <h2 id="selling-points" className="mk-heading text-2xl sm:text-3xl">
            From Screen to Real Stickers
          </h2>
          <p className="mt-2 text-base" style={{ color: 'var(--mk-ink-soft)' }}>
            Every other sticker maker stops at a download. This one follows
            through to paper: home printing, full backdrops, or factory die-cut —
            your call.
          </p>
          <div className="mt-6 grid gap-5 sm:grid-cols-3">
            {SELLING_POINTS.map((p) => (
              <div key={p.title} className="mk-card p-5">
                <div className="mk-heading text-3xl" aria-hidden="true">
                  {p.emoji}
                </div>
                <h3 className="mk-heading mt-2 text-lg">{p.title}</h3>
                <p className="mt-2 text-sm leading-6" style={{ color: 'var(--mk-ink)' }}>
                  {p.desc}
                </p>
              </div>
            ))}
          </div>
        </section>

        {/* ---- §2.3 How it works：Pick → Place → Print ---- */}
        <section className="mx-auto max-w-5xl px-6 py-10" aria-labelledby="how-it-works">
          <h2 id="how-it-works" className="mk-heading text-2xl sm:text-3xl">
            Pick · Place · Print
          </h2>
          <ol className="mt-6 grid gap-5 sm:grid-cols-3">
            {STEPS.map((s) => (
              <li key={s.n} className="mk-card p-5">
                <div
                  className="mk-heading flex h-9 w-9 items-center justify-center rounded-full text-lg text-white"
                  style={{ background: 'var(--mk-blue)' }}
                  aria-hidden="true"
                >
                  {s.n}
                </div>
                <h3 className="mk-heading mt-3 text-lg">{s.title}</h3>
                <p className="mt-2 text-sm leading-6" style={{ color: 'var(--mk-ink)' }}>
                  {s.desc}
                </p>
              </li>
            ))}
          </ol>
        </section>

        {/* ---- §2.4 精选区（奶油底内容层）：6 模板卡 + 4 作品卡 ---- */}
        <section className="mk-soft py-12" aria-labelledby="featured">
          <div className="mx-auto max-w-5xl px-6">
            <h2 id="featured" className="mk-heading text-2xl sm:text-3xl">
              Start from a ready-made scene
            </h2>

            <h3 className="mk-heading mt-6 text-lg">Room templates</h3>
            <div className="mt-4 grid grid-cols-2 gap-5 lg:grid-cols-3">
              {tplList.map((t) => (
                <a
                  key={t.id}
                  href={`/templates/${t.id}`}
                  className="mk-card mk-wiggle-hover group block no-underline"
                >
                  <img
                    src={t.previewUrl}
                    alt={`${t.name} — 2.5D isometric room template preview`}
                    width={1152}
                    height={864}
                    loading="lazy"
                    className="aspect-[4/3] w-full object-cover"
                  />
                  <div className="flex items-center justify-between gap-2 px-4 py-3">
                    <span className="mk-heading truncate text-base" style={{ color: 'var(--mk-ink)' }}>
                      {t.name}
                    </span>
                    <span className="mk-pill mk-pill-free">Free</span>
                  </div>
                </a>
              ))}
            </div>

            <h3 className="mk-heading mt-10 text-lg">Curated sticker scenes</h3>
            {workList.length > 0 ? (
              <div className="mt-4 grid grid-cols-2 gap-5 sm:grid-cols-3 lg:grid-cols-4">
                {workList.map((w) => (
                  <a key={w.slug} href={`/gallery/${w.slug}`} className="mk-card block no-underline">
                    <div className="relative">
                      <img
                        src={w.cover}
                        alt={`${w.title} — a finished sticker scene by ${w.author}`}
                        width={1280}
                        height={720}
                        loading="lazy"
                        className="aspect-video w-full object-cover"
                      />
                      <span className="mk-hover-reveal mk-btn mk-btn-primary mk-btn-sm absolute right-2 bottom-2">
                        ✂ Edit this style
                      </span>
                    </div>
                    <div className="px-3 py-2.5">
                      <p className="mk-heading truncate text-sm" style={{ color: 'var(--mk-ink)' }}>
                        {w.title}
                      </p>
                      <p className="mt-0.5 truncate text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
                        by {w.author} · {w.remixCount} remixes
                      </p>
                    </div>
                  </a>
                ))}
              </div>
            ) : (
              // /assets/works/index.json 缺失/为空的优雅降级：主线拷入数据即自动点亮。
              <div className="mt-4 rounded-2xl border-2 border-dashed p-8 text-center"
                style={{ borderColor: 'var(--mk-accent)', background: '#fff' }}>
                <p className="mk-heading text-lg" style={{ color: 'var(--mk-accent-deep)' }}>
                  🖼 Coming soon
                </p>
                <p className="mt-2 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
                  The first curated sticker scenes are being printed, photographed
                  and packed. Check back shortly — each one will be openable in
                  the editor with a single click.
                </p>
              </div>
            )}
            <p className="mt-4 text-sm">
              <a href="/gallery" className="font-bold no-underline hover:underline" style={{ color: 'var(--mk-blue-deep)' }}>
                Browse the full gallery →
              </a>
            </p>
          </div>
        </section>

        {/* ---- §2.5 FAQ（吃 PAA；JSON-LD FAQPage 见 HomeJsonLd） ---- */}
        <section className="mx-auto max-w-3xl px-6 py-12" aria-labelledby="faq">
          <h2 id="faq" className="mk-heading text-2xl sm:text-3xl">
            Frequently asked questions
          </h2>
          <div className="mt-6 space-y-3">
            {FAQ.map((f) => (
              <details key={f.q} className="mk-faq">
                <summary>{f.q}</summary>
                <div>{f.a}</div>
              </details>
            ))}
          </div>
        </section>

        {/* ---- §2.6 CTA 收底 ---- */}
        <section className="mk-soft py-12">
          <div className="mx-auto max-w-3xl px-6 text-center">
            <h2 className="mk-heading text-2xl sm:text-3xl">
              Ready to build your little world?
            </h2>
            <p className="mt-3 text-base" style={{ color: 'var(--mk-ink)' }}>
              Open the editor, pick a room, and your first scene can be on paper
              tonight.
            </p>
            <div className="mt-6 flex flex-wrap items-center justify-center gap-3">
              <a href="/editor" className="mk-btn mk-btn-primary">
                Open the Editor — Free
              </a>
              <a href="/templates" className="mk-btn mk-btn-ghost">
                Browse Templates
              </a>
            </div>
          </div>
        </section>
      </main>
      <SiteFooter />
      <HomeJsonLd />
    </div>
  );
}
