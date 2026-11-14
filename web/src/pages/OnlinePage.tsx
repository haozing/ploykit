import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';

/**
 * /online 独立工具 landing page（docs/12 §1：sticker maker online 2.4K/月
 * L3 簇头 + sticker creator online 390；SEO 文档裁定必建）。
 *
 * 内容直给工具意图：free / no sign-up / 预生成包模式说明（诚实红线：MVP
 * 只说 AI-designed packs ready to play，不承诺实时 prompt 生成）/ 三步 /
 * 单张贴纸段（工单 2，docs/seo-page-plan-2026-11-14.md：承接 create a
 * sticker，卖点均对应 editor 真实实现，见该节注释）/ CTA → /editor。
 * WebApplication JSON-LD 内联 body（head 栅栏禁 script）。
 */

const SITE_NAME = 'Sticker Scene Maker';

/** 三步（与首页 Pick·Place·Print 同构，措辞贴 "online" 意图）。 */
const STEPS = [
  {
    n: '1',
    title: 'Open the editor in your browser',
    desc: 'Nothing to install, no account to create. The editor runs entirely in your browser — on Windows, Mac, a Chromebook or a tablet.',
  },
  {
    n: '2',
    title: 'Pick a room and drop in stickers',
    desc: 'Choose a 2.5D isometric room, then place AI-designed sticker packs that are ready to play: furniture hugs the walls, rugs lie flat, everything snaps into perspective.',
  },
  {
    n: '3',
    title: 'Print your stickers at home',
    desc: 'Export a print-ready bundle with crop lines for A4/A3 paper and a 100mm check strip, cut it out with scissors, and stand your scene on a desk.',
  },
];

/** WebApplication JSON-LD（price 0；/online 是工具意图页，产品实体挂这里）。 */
function OnlineJsonLd() {
  const data = {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'WebApplication',
        name: SITE_NAME,
        alternateName: 'Online Sticker Maker',
        applicationCategory: 'DesignApplication',
        operatingSystem: 'Web',
        url: '/online',
        description:
          'Free online sticker maker — no sign-up to play: arrange AI-designed 2.5D sticker scenes in the browser and print at home; die-cut downloads take a free account.',
        offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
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

export function OnlinePage() {
  useSEO({
    title: 'Online Sticker Maker — Free, No Sign-up',
    description:
      'Create a sticker or a 2.5D scene online for free — no sign-up to play. AI-designed packs, print at home with crop lines; downloads take a free account.',
    canonical: '/online',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage: '/templates/room_shell_B/og.jpg',
    ogImageAlt: `${SITE_NAME_EN} — the online sticker maker's 2.5D room preview`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-3xl px-6 py-12">
        <p className="mk-pill mk-pill-free">Free · no sign-up · runs in your browser</p>
        <h1 className="mk-heading mt-4 text-4xl leading-tight sm:text-5xl">
          An online sticker maker that ends on paper
        </h1>
        <p className="mt-4 text-lg" style={{ color: 'var(--mk-ink)' }}>
          Most online sticker makers hand you a PNG and stop there. This one is
          free, needs no account, and follows through: arrange stickers inside a
          2.5D room in your browser, then print the whole scene at home —
          backdrop, stickers, crop lines and all.
        </p>

        {/* 预生成包模式说明（诚实红线：只说 AI-designed packs ready to play，
            不承诺也不预告实时 prompt 生成；生成线恢复入口时再改口） */}
        <div
          className="mt-6 rounded-2xl border-2 p-4 text-sm"
          style={{ borderColor: 'var(--mk-blue)', background: '#fff' }}
        >
          <p className="mk-heading" style={{ color: 'var(--mk-blue-deep)' }}>
            How the “AI” part works today
          </p>
          <p className="mt-1.5" style={{ color: 'var(--mk-ink)' }}>
            Every room ships with AI-designed sticker packs that are ready to
            play — you browse and arrange rather than wait for a generation.
          </p>
        </div>

        {/* 三步 */}
        <section className="mt-10" aria-label="How it works">
          <h2 className="mk-heading text-2xl">Three steps, zero friction</h2>
          <ol className="mt-6 space-y-4">
            {STEPS.map((s) => (
              <li key={s.n} className="mk-card flex gap-4 p-5">
                <span
                  className="mk-heading flex h-9 w-9 flex-none items-center justify-center rounded-full text-lg text-white"
                  style={{ background: 'var(--mk-accent)' }}
                  aria-hidden="true"
                >
                  {s.n}
                </span>
                <div>
                  <h3 className="mk-heading text-base">{s.title}</h3>
                  <p className="mt-1.5 text-sm leading-6" style={{ color: 'var(--mk-ink)' }}>
                    {s.desc}
                  </p>
                </div>
              </li>
            ))}
          </ol>
        </section>

        {/* 工单 2（docs/seo-page-plan-2026-11-14.md §3）：承接 create a sticker
            （2400/月，SERP 里 apple/instagram 帮助页说明"做单张贴纸"意图真实）。
            卖点全部对应真实实现，无虚构：货架拖放落件（editor/panel.ts）、腿式
            缩放/旋转（editor/overlay-buttons.ts）、翻转（panel 操作区）、导出坞
            主按钮 Download Sticker Pack（editor/exportPanel.ts）逐件 die-cut
            PNG（editor/export.ts stickers/ 目录，透明留白）+ 整景包
            full/background/sticker_sheet。导出有登录软门（boot.ts onExportGate，
            2026-11-08），正文按此披露 "a free account unlocks the download"，
            不写成零门槛。内链 /templates 已在下方 CTA，不重复堆。 */}
        <section className="mt-10" aria-label="Create a single sticker or a whole scene">
          <h2 className="mk-heading text-2xl">Create a sticker — a single one or a whole scene</h2>
          <p className="mt-4" style={{ color: 'var(--mk-ink)' }}>
            Need just one sticker rather than a whole room? The same editor
            covers that. Drag one in from the shelf, then adjust it: drag its
            legs to resize it, rotate or flip it as you like. Click{' '}
            <strong>Download Sticker Pack</strong> in the export panel — a free
            account unlocks the download — and the ZIP includes that sticker as
            its own die-cut PNG with a transparent edge. One sticker placed,
            one cut-ready file out. Print it at home from the included sheet,
            or hand the file to a sticker shop.
          </p>
          <p className="mt-3" style={{ color: 'var(--mk-ink)' }}>
            A full scene simply adds the rest of the bundle: the room render, a
            background-only PNG, and print sheets with crop lines for cutting
            the set by hand.
          </p>
        </section>

        <div className="mt-10 flex flex-wrap items-center gap-3">
          <a href="/editor" className="mk-btn mk-btn-primary">
            Open the Editor — Free
          </a>
          <a href="/templates" className="mk-btn mk-btn-ghost">
            Browse Templates
          </a>
        </div>
        <p className="mt-3 text-sm font-bold" style={{ color: 'var(--mk-blue-deep)' }}>
          No sign-up · Autosaved locally · Print-ready
        </p>
        <OnlineJsonLd />
      </main>
      <SiteFooter />
    </div>
  );
}
