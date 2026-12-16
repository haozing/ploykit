import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteNav } from '../shell';
import { OG_LOCALE, SITE_NAME } from '../lib/site-config';

const SHELL = 'mx-auto max-w-3xl px-4 py-12';

function PageTitle({ children }: { children: React.ReactNode }) {
  return <h1 className="text-3xl font-bold tracking-tight text-foreground sm:text-4xl">{children}</h1>;
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="mt-10">
      <h2 className="text-xl font-semibold text-foreground">{title}</h2>
      <div className="mt-3 space-y-3 text-base leading-7 text-muted-foreground">{children}</div>
    </section>
  );
}

/** /pricing — plans and FAQ (static, pre-rendered). */
export function Pricing() {
  useSEO({
    title: `Pricing · ${SITE_NAME}`,
    description: `${SITE_NAME} pricing: start free with the browser tool and guides, or contact us for a custom setup.`,
    canonical: '/pricing',
    ogSiteName: SITE_NAME,
    ogLocale: OG_LOCALE,
  });
  const plans = [
    {
      name: 'Free',
      price: '$0',
      period: '/month',
      features: ['Browser tool', 'All public guides', 'No account required'],
      cta: 'Open the tool',
      href: '/tool',
      highlight: true,
    },
    {
      name: 'Pro',
      price: 'Contact us',
      period: '',
      features: ['Everything in Free', 'Priority support', 'Custom integrations'],
      cta: 'Get in touch',
      href: '/about',
      highlight: false,
    },
  ];
  return (
    <div className="min-h-screen bg-background">
      <SiteNav />
      <main className={SHELL}>
        <PageTitle>Pricing</PageTitle>
        <p className="mt-3 text-lg text-muted-foreground">
          Start free. Upgrade only when you need more.
        </p>
        <div className="mt-10 grid gap-6 sm:grid-cols-2">
          {plans.map((plan) => (
            <div
              key={plan.name}
              className={
                'rounded-xl border p-6 ' +
                (plan.highlight ? 'border-primary' : 'border-border')
              }
            >
              <h2 className="text-lg font-semibold text-foreground">{plan.name}</h2>
              <p className="mt-2 text-3xl font-bold text-foreground">
                {plan.price}
                <span className="text-sm font-normal text-muted-foreground">{plan.period}</span>
              </p>
              <ul className="mt-5 space-y-2 text-sm text-muted-foreground">
                {plan.features.map((feature) => (
                  <li key={feature}>✓ {feature}</li>
                ))}
              </ul>
              <a
                href={plan.href}
                className="mt-6 block rounded-lg border border-input py-2.5 text-center font-medium text-foreground hover:bg-muted"
              >
                {plan.cta}
              </a>
            </div>
          ))}
        </div>
        <SiteFooter />
      </main>
    </div>
  );
}

/** /about — site story and contact placeholder (static, pre-rendered). */
export function About() {
  useSEO({
    title: `About · ${SITE_NAME}`,
    description: `What ${SITE_NAME} is, who it is for, and how to get in touch.`,
    canonical: '/about',
    ogSiteName: SITE_NAME,
    ogLocale: OG_LOCALE,
  });
  return (
    <div className="min-h-screen bg-background">
      <SiteNav />
      <main className={SHELL}>
        <PageTitle>About {SITE_NAME}</PageTitle>
        <p className="mt-3 text-lg text-muted-foreground">
          A lightweight tool and guide site built on ploykit.
        </p>
        <Section title="What we do">
          <p>
            {SITE_NAME} collects one focused browser-based tool and a set of practical guides.
            No account is needed to use the public pages; the admin console is only for site
            editors.
          </p>
        </Section>
        <Section title="How the site works">
          <p>
            Pages are pre-rendered at build time and served by a Go backend. Guides are stored in
            the content domain and published from the admin console.
          </p>
        </Section>
        <Section title="Contact">
          <p>
            Questions, corrections or partnership requests: email{' '}
            <a href="mailto:hello@example.com" className="text-primary hover:underline">
              hello@example.com
            </a>
            .
          </p>
        </Section>
        <SiteFooter />
      </main>
    </div>
  );
}

/** /docs — editor and developer quick start (static, pre-rendered). */
export function Docs() {
  useSEO({
    title: `Docs · ${SITE_NAME}`,
    description: `Quick start for ${SITE_NAME} editors and developers: publishing guides, site.yaml and environment setup.`,
    canonical: '/docs',
    ogSiteName: SITE_NAME,
    ogLocale: OG_LOCALE,
  });
  return (
    <div className="min-h-screen bg-background">
      <SiteNav />
      <main className={SHELL}>
        <PageTitle>Docs</PageTitle>
        <p className="mt-3 text-lg text-muted-foreground">
          Everything you need to run and edit this site.
        </p>
        <Section title="Publishing a guide">
          <ol className="list-decimal space-y-2 pl-5">
            <li>
              Sign in at <a href="/admin/login" className="text-primary hover:underline">/admin/login</a>.
            </li>
            <li>
              Open the content console at{' '}
              <a href="/admin/content/guides" className="text-primary hover:underline">
                /admin/content/guides
              </a>{' '}
              and create a draft.
            </li>
            <li>Save, preview, then publish. Published guides appear at /guides immediately.</li>
          </ol>
        </Section>
        <Section title="Changing site configuration">
          <p>
            Site name, language, collections and integrations live in <code>site.yaml</code> at the
            repository root. Regenerate the derived files (internal/site/site.go and
            web/src/lib/site-config.ts) after editing it.
          </p>
        </Section>
        <Section title="Environment">
          <p>
            Required runtime variables are documented in <code>.env.example</code>. Production
            boot validates secrets, cookies, trusted proxies and the public base URL before
            serving traffic.
          </p>
        </Section>
        <SiteFooter />
      </main>
    </div>
  );
}
