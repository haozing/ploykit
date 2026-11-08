import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';

/**
 * /online 独立工具 landing page（docs/12 §1：sticker maker online 2.4K/月
 * L3 簇头 + sticker creator online 390；SEO 文档裁定必建）。
 *
 * 内容直给工具意图：free / no sign-up / 预生成包模式说明（诚实红线：MVP
 * 只说 AI-designed packs ready to play，不承诺实时 prompt 生成）/ 三步 /
 * CTA → /editor。WebApplication JSON-LD 内联 body（head 栅栏禁 script）。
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
          'Free online sticker maker with no sign-up: arrange AI-designed 2.5D sticker scenes in the browser and print them at home or send them to a die-cut shop.',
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
      'Make stickers online for free with no sign-up: pick a 2.5D room, place AI-designed sticker packs, and print your scene at home with crop lines. Runs in your browser.',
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

        {/* 预生成包模式说明（诚实红线：不承诺实时 prompt 生成，V1.1 到来再改口） */}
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
            Typing your own sticker ideas is planned for a future update; when it
            arrives, this page will say so.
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
