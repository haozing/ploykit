import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';

/**
 * /terms（docs/12 §7.1 配套清单，英文）：现状提供（as-is）/ 用户拥有自产
 * 内容 / 商用授权档预留（不放假授权）/ 侵权禁止 / 联盟披露（FTC）占位。
 */

const CONTACT_EMAIL = 'hello@example.com'; // 上线前替换为产品域邮箱（占位如实标注）

function Section({ id, title, children }: { id: string; title: string; children: React.ReactNode }) {
  return (
    <section id={id} className="mk-prose mt-10" aria-labelledby={`${id}-h`}>
      <h2 id={`${id}-h`}>{title}</h2>
      {children}
    </section>
  );
}

export function TermsPage() {
  useSEO({
    title: `Terms of Service · ${SITE_NAME_EN}`,
    description:
      'The plain-language terms of Sticker Scene Maker: what the free service provides as-is, what you own, what you may not do, and how commercial licensing will work when it arrives.',
    canonical: '/terms',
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
      <main className="mx-auto max-w-3xl px-6 py-12">
        <h1 className="mk-heading text-4xl">Terms of Service</h1>
        <p className="mt-3 text-base" style={{ color: 'var(--mk-ink-soft)' }}>
          Version 1.0 · Effective 2026-11-08. Short and plain on purpose. By
          using {SITE_NAME_EN} you agree to these terms.
        </p>

        <Section id="service" title="1. What we provide">
          <p>
            {SITE_NAME_EN} is a free, browser-based sticker scene editor: room
            templates, AI-designed sticker packs, and print-ready exports. The
            service is provided <strong>as is</strong> and <strong>as
            available</strong>, without warranties of any kind. We may change,
            suspend or discontinue any part of it; features marked "coming
            soon" anywhere on this site are plans, not promises, until they
            ship.
          </p>
        </Section>

        <Section id="your-creations" title="2. What you own">
          <p>
            You own the scenes you arrange: the placement, combination and
            creative choices you make in the editor are yours. You may print
            them, share printed copies with friends, family, classes or
            groups, and keep them forever. The sticker artwork and room
            templates themselves remain ours (AI-designed by {SITE_NAME_EN}) and
            are licensed to you for personal, non-commercial use as part of the
            service.
          </p>
        </Section>

        <Section id="commercial" title="3. Commercial use — planned, not yet available">
          <p>
            Selling printed stickers, scenes or prints made with this site — or
            using them in products for sale — requires a commercial license.
            Commercial licensing tiers are planned but <strong>do not exist
            yet</strong>: no price, no terms and no purchase path are offered
            today, and nothing on the pricing page is currently for sale. Until
            a commercial tier ships, use of outputs is limited to Section 2. If
            you have a concrete proposal before then, contact us.
          </p>
        </Section>

        <Section id="acceptable-use" title="4. What you may not do">
          <ul>
            <li>Don't infringe: don't use the service to reproduce text, characters or artwork you have no rights to, and don't publish scenes that aren't yours to share (when publishing arrives).</li>
            <li>Don't attack the service: no scraping at disruptive scale, no abuse of the free generation pipeline, no attempts to break rate limits or access other people's data.</li>
            <li>Don't resell access: don't redistribute the site's templates, sticker packs or exports as your own product.</li>
          </ul>
          <p>
            We may remove content or block access for violations, and illegal
            use will be reported where the law requires.
          </p>
        </Section>

        <Section id="affiliate" title="5. Affiliate disclosure (reserved)">
          <p>
            Some pages may in the future contain affiliate links (for example,
            to paper sticker scene books or printers). If they do, this site
            will disclose the relationship clearly in or next to the link, per
            the FTC's endorsement guides. <strong>No affiliate links exist in
            the current version.</strong>
          </p>
        </Section>

        <Section id="changes" title="6. Changes and contact">
          <ul>
            <li>2026-11-08 — Version 1.0 first published.</li>
          </ul>
          <p>
            Material changes will be announced on this page with a new version
            and effective date. Questions: <a href={`mailto:${CONTACT_EMAIL}`}>{CONTACT_EMAIL}</a>{' '}
            (placeholder address until the production domain mailbox is set up).
            See also our <a href="/privacy">Privacy Policy</a>.
          </p>
        </Section>
      </main>
      <SiteFooter />
    </div>
  );
}
