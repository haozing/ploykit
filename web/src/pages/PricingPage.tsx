import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';

/**
 * /pricing（docs/12 §7.2 结构：先骨头后肉）。
 *
 * 现状唯一真档位 = 免费（如实卡：无限玩 / AI 场景生成每月 5 次免费——配额
 * 真值见 cmd/app/main.go provisioning Credits（tasks_monthly/generations_monthly=5）/
 * 本地保存无账号 / 导出素材包需免费账号 / 水印现状如实——当前导出无水印，
 * 若有变化先改此页）。三个 Coming soon 占位
 * 卡（credit packs / theme packs 买断 $2.9–4.9 对 $15 实体书降维 / Pro 订阅
 * 商用授权）——占位卡标 Coming soon，除文档点名的主题包价格带外不放假价格。
 * FAQ 四问：现在收费吗 / AI 生成配额 / 水印能去吗 / 商用授权。
 * 空 Offer 不加 JSON-LD（docs/12 §3：pricing 的 Product+Offer 等 SKU 落地
 * 再加）。
 */

/** 免费档真卡（唯一可购买/可用的档位，全部如实）。 */
const FREE_FEATURES = [
  'Unlimited play — every room template, no caps (AI scene generation: 5 free per month)',
  'Saved locally in your browser — no account, no sign-up',
  'Export trio: full scene PNG · per-sticker die-cut PNGs · print sheet PNG',
  'Complete asset pack ZIP (stickers, backdrop, manifest, README)',
  'Home-print pages with crop lines for A4/A3 + 100mm check strip',
  'Factory die-cut PDF (CutContour spot color) where the scene provides it',
  'No watermark on exports today',
];

/** Coming soon 占位卡（计划，非在售；不放假价格）。 */
const COMING_SOON = [
  {
    name: 'Credit packs',
    tag: 'Pay as you go',
    desc: 'Pay-as-you-go credits for premium extras — early access to new theme packs and other add-ons, for people who prefer not to subscribe.',
    price: 'Coming soon',
  },
  {
    name: 'Theme packs',
    tag: 'One-time purchase',
    desc: 'Themed sticker packs (holiday, seasonal, storybook) as one-time buys. Planned to sit well below a $15 paper sticker scene book — one evening of play for less than the cost of the book.',
    price: '$2.9 – $4.9 planned',
  },
  {
    name: 'Pro subscription',
    tag: 'For sellers & teachers',
    desc: 'Commercial licensing for selling printed stickers, plus bulk export conveniences. This is the last tier we will build — personal creators do not need it.',
    price: 'Coming soon',
  },
];

/** FAQ 三问（docs/12 §7.2）。 */
const FAQ = [
  {
    q: 'Do I have to pay anything now?',
    a: 'No. Playing is free with no account: unlimited play and local saving, right in your browser. Exporting your sticker pack needs a free account — it takes one click to sign up. Nothing on this page is purchasable yet — the "coming soon" cards are plans we are working toward, not offers.',
  },
  {
    q: 'How many AI scenes can I generate?',
    a: 'Free accounts get 5 AI scene generations per month — the editor itself is unlimited. You can arrange, restyle and play with every room template as much as you like; the monthly cap only applies when you ask the AI to generate a brand-new scene from a template page.',
  },
  {
    q: 'Is there a watermark? Can it be removed?',
    a: 'Exports carry no watermark today. If a watermark is ever introduced as the free/paid boundary, it will be clearly announced on this page first, and paid removal will be an optional extra — the free tier will always keep a genuinely usable export.',
  },
  {
    q: 'Can I use my stickers commercially?',
    a: 'Not yet. You own what you arrange and may print and share it personally, but selling stickers or prints needs the commercial license, which ships with the Pro tier (planned, not yet available). See the Terms page for details.',
  },
];

export function PricingPage() {
  useSEO({
    title: `Pricing — Free Today · ${SITE_NAME_EN}`,
    description:
      'Sticker Scene Maker pricing: play free in your browser with no account — exporting your sticker pack takes a free, one-click sign-up. Paid tiers are marked coming soon.',
    canonical: '/pricing',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage: '/templates/room_shell_B/og.jpg',
    ogImageAlt: `${SITE_NAME_EN} preview`,
    ogImageWidth: 1200,
    ogImageHeight: 630,
  });

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-5xl px-6 py-12">
        <h1 className="mk-heading text-4xl">Pricing</h1>
        <p className="mt-3 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
          One real plan: free. Everything else on this page is a plan for the
          future, labeled as such — we do not sell vaporware.
        </p>

        <div className="mt-10 grid gap-6 md:grid-cols-2 lg:grid-cols-[1.2fr_1fr_1fr_1fr]">
          {/* 免费真卡 */}
          <div className="mk-card p-6" style={{ borderColor: 'var(--mk-accent)' }}>
            <div className="flex items-center justify-between gap-2">
              <h2 className="mk-heading text-xl">Free</h2>
              <span className="mk-pill mk-pill-free">The real plan today</span>
            </div>
            <p className="mt-3">
              <span className="mk-heading text-4xl" style={{ color: 'var(--mk-accent-deep)' }}>
                $0
              </span>
              <span className="text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
                {' '}forever — free to play, no credit card
              </span>
            </p>
            <ul className="mt-5 space-y-2 text-sm" style={{ color: 'var(--mk-ink)' }}>
              {FREE_FEATURES.map((f) => (
                <li key={f}>✓ {f}</li>
              ))}
            </ul>
            <a href="/editor" className="mk-btn mk-btn-primary mt-6 w-full">
              Open the Editor — Free
            </a>
            <p className="mt-3 text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
              Watermark status kept honest: exports are watermark-free today. If
              that ever changes, this card changes first.
            </p>
          </div>

          {/* Coming soon 占位卡 ×3（标 Coming soon，不放假价格） */}
          {COMING_SOON.map((c) => (
            <div
              key={c.name}
              className="mk-card p-6"
              style={{ borderColor: 'var(--mk-line)', opacity: 0.85 }}
              aria-label={`${c.name} — coming soon`}
            >
              <div className="flex items-center justify-between gap-2">
                <h2 className="mk-heading text-xl">{c.name}</h2>
                <span className="mk-pill mk-pill-blue shrink-0">Coming soon</span>
              </div>
              <p className="mt-1 text-xs font-bold" style={{ color: 'var(--mk-blue-deep)' }}>
                {c.tag}
              </p>
              <p className="mt-3">
                <span className="mk-heading text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
                  {c.price}
                </span>
              </p>
              <p className="mt-3 text-sm leading-6" style={{ color: 'var(--mk-ink)' }}>
                {c.desc}
              </p>
              <span
                className="mk-btn mk-btn-ghost mt-6 w-full"
                aria-disabled="true"
                title="Not for sale yet"
              >
                Not for sale yet
              </span>
            </div>
          ))}
        </div>

        {/* FAQ 三问 */}
        <section className="mx-auto mt-12 max-w-3xl" aria-labelledby="pricing-faq">
          <h2 id="pricing-faq" className="mk-heading text-2xl">
            Pricing questions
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
      </main>
      <SiteFooter />
    </div>
  );
}
