import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';

/**
 * /privacy（docs/12 §7.1 清单逐条，英文，法律语气平实不装）：
 * ① IndexedDB 本地存储 + 清除指引；② Cookie + GA4（现状如实 + Consent
 * Mode 口径：儿童流量关闭个性化广告信号）；③ AI 数据去向（MVP 如实 + V1.1
 * 段落预留，不写未经核实的"绝不训练"）；④ 儿童向声明（家长须知 / 不向儿童
 * 个性化广告 / 不售儿童信息 / V1.1 账号 age gate 预留）；⑤ 第三方处理器
 * 清单（按实：Google Fonts / GA4（可选启用）/ hiapi.ai / Amazon Associates
 * 占位）；⑥ 联系方式 / 变更记录 / 用户权利（如实）。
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

export function PrivacyPage() {
  useSEO({
    title: `Privacy Policy · ${SITE_NAME_EN}`,
    description:
      'How Sticker Scene Maker handles data: scenes are saved locally in your browser, no uploads are collected, no accounts are required, and how AI generation requests are processed.',
    canonical: '/privacy',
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
        <h1 className="mk-heading text-4xl">Privacy Policy</h1>
        <p className="mt-3 text-base" style={{ color: 'var(--mk-ink-soft)' }}>
          Version 1.0 · Effective 2026-11-08. Written in plain language on
          purpose: this site is built for families and classrooms, and the
          honest answer to most data questions here is "we never receive it".
        </p>

        <Section id="local-storage" title="1. Your scenes stay in your browser">
          <p>
            Scenes you build are saved in your own browser's local storage
            (IndexedDB) on your device. They are never uploaded to us — there is
            no upload path in the current version. This also means:
          </p>
          <ul>
            <li>Clearing your browser's site data deletes your saved scenes permanently. To do it, clear site data for this site in your browser settings (Chrome: Settings → Privacy → Cookies → See all site data).</li>
            <li>Scenes do not sync across devices or browsers.</li>
            <li>Anyone using the same browser profile can see and edit those scenes.</li>
          </ul>
        </Section>

        <Section id="cookies" title="2. Cookies and analytics">
          <p>
            The site itself sets no advertising cookies and runs no ad scripts.
            For site statistics we integrate Google Analytics 4, which stays
            <strong> switched off until the site operator configures it</strong>.
            If it is enabled:
          </p>
          <ul>
            <li>GA4 sets its own cookies (such as <code>_ga</code>) to count visits and page views;</li>
            <li>we run it with ads personalization signals disabled — appropriate for a site with children's traffic, and consistent with Google's Consent Mode;</li>
            <li>you can opt out with your browser's Do Not Track setting, a tracking blocker, or Google's own opt-out add-on.</li>
          </ul>
          <p>
            The current released build ships with analytics disabled (no
            analytics script runs until configured). This section will be
            updated before that changes.
          </p>
        </Section>

        <Section id="ai-data" title="3. What happens when you generate a sticker pack">
          <p>
            You do not upload images or files to this site — there is no upload
            feature, and we do not collect any uploaded content. When you open
            the editor and start a generation, our server asks an AI image
            provider to paint the sticker pack for your chosen room:
          </p>
          <ul>
            <li>what is sent: the room template's scene images plus the style/theme description you typed (optional, up to 200 characters);</li>
            <li>who processes it: our AI provider, hiapi.ai, solely to produce the sticker images;</li>
            <li>what we keep: generation results (sticker images and metadata) so your editor session can load them; typed descriptions are kept only as part of that generation record;</li>
            <li>what never happens: we do not use your text or scenes to build advertising profiles, and we do not publish them.</li>
          </ul>
          <p>
            <em>Reserved for a future version:</em> as features grow, prompts and
            reference images may flow through third-party AI channels beyond
            hiapi.ai. Whether any provider trains on such content will be stated
            here only after we verify the provider's terms — we will not claim
            "never used for training" until we can stand behind it.
          </p>
        </Section>

        <Section id="children" title="4. A note for parents and teachers">
          <p>
            This site is friendly to children and built to need as little data
            as possible:
          </p>
          <ul>
            <li>No account is required, so we collect no names, emails or birthdays.</li>
            <li>We do not serve personalized advertising, and we do not sell anyone's information — including children's.</li>
            <li>When public sharing of scenes arrives, publishing by children under 14 will require a parent or guardian's consent, and public profiles stay nickname-based (no real names).</li>
            <li>Parents: you can delete everything your child made by clearing this site's data in the browser (see Section 1).</li>
            <li>If accounts are introduced in a future version, we will re-evaluate this policy and add an appropriate age gate before launch.</li>
          </ul>
        </Section>

        <Section id="processors" title="5. Third parties we rely on">
          <table>
            <thead>
              <tr>
                <th>Processor</th>
                <th>What for</th>
                <th>When</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>Google Fonts</td>
                <td>Display typefaces (Baloo 2, Nunito) loaded when pages render</td>
                <td>Always (your browser fetches them from Google)</td>
              </tr>
              <tr>
                <td>hiapi.ai</td>
                <td>AI image generation of sticker packs</td>
                <td>When you start a generation</td>
              </tr>
              <tr>
                <td>Google Analytics 4</td>
                <td>Anonymous visit statistics, personalization signals off</td>
                <td>Only if the operator enables it (off in the current build)</td>
              </tr>
              <tr>
                <td>Amazon Associates</td>
                <td>Affiliate links, disclosed per FTC rules</td>
                <td>Reserved — no affiliate links exist yet</td>
              </tr>
            </tbody>
          </table>
        </Section>

        <Section id="rights" title="6. Your rights, honestly">
          <p>
            Because the current version has no accounts and collects no personal
            information server-side, most data rights are trivially yours: what
            we never received, we cannot misuse. You can inspect, export or
            destroy everything you have made at any time — it is all in your
            browser. If accounts or cloud sync arrive, this page will spell out
            access, correction, deletion and portability rights before those
            features launch.
          </p>
        </Section>

        <Section id="contact" title="7. Contact and change log">
          <p>
            Questions or requests:{' '}
            <a href={`mailto:${CONTACT_EMAIL}`}>{CONTACT_EMAIL}</a> (placeholder
            address until the production domain mailbox is set up).
          </p>
          <ul>
            <li>2026-11-08 — Version 1.0 first published.</li>
          </ul>
        </Section>
      </main>
      <SiteFooter />
    </div>
  );
}
