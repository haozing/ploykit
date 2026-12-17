import { useJsonLd, useSEO } from '@ploykit/hooks';
import {
  ArrowRight,
  BookOpen,
  Check,
  Compass,
  LifeBuoy,
  ShieldCheck,
  Sparkles,
  Wrench,
} from 'lucide-react';
import { SiteShell } from '../shell';
import { SITE_COLLECTIONS, SITE_DOMAIN, SITE_NAME } from '../lib/site-config';
import {
  SITE_SEO_DEFAULTS,
  faqJsonLd,
  organizationJsonLd,
  webPageJsonLd,
} from '../lib/seo';

function PageHero({
  eyebrow,
  title,
  description,
}: {
  eyebrow: string;
  title: string;
  description: string;
}) {
  return (
    <section className="site-hero-mesh border-b border-border/70">
      <div className="site-container py-12 md:py-16">
        <p className="text-xs font-semibold uppercase tracking-[0.16em] text-primary">{eyebrow}</p>
        <h1 className="mt-3 max-w-3xl text-3xl font-bold tracking-tight text-foreground md:text-5xl">
          {title}
        </h1>
        <p className="mt-4 max-w-2xl text-base leading-7 text-muted-foreground md:text-lg">{description}</p>
      </div>
    </section>
  );
}

const FAQ_ITEMS = [
  {
    question: 'Do I need an account to use the site?',
    answer: 'No. The public tool and all published guides are open to everyone; the admin console is only for site editors.',
  },
  {
    question: 'Can I use the tool offline?',
    answer: 'The tool runs entirely in your browser. Once the page has loaded, your input never leaves your device.',
  },
  {
    question: 'How often is the site updated?',
    answer: 'Guides and comparisons are published from the admin console, so new material can appear at any time.',
  },
  {
    question: 'How do I get in touch?',
    answer: 'Use the contact details on the About page for questions, corrections or partnership requests.',
  },
];

/** /pricing — plans and FAQ (static, pre-rendered). */
export function Pricing() {
  useSEO({
    title: `Pricing · ${SITE_NAME}`,
    description: `${SITE_NAME} pricing: start free with the browser tool and guides, or contact us for a custom setup.`,
    canonical: '/pricing',
    ...SITE_SEO_DEFAULTS,
  });
  useJsonLd([
    webPageJsonLd({
      name: `Pricing · ${SITE_NAME}`,
      description: `${SITE_NAME} pricing and plans.`,
      path: '/pricing',
    }),
    faqJsonLd(FAQ_ITEMS),
  ]);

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
    <SiteShell>
      <main className="flex flex-1 flex-col">
      <PageHero
        eyebrow="Pricing"
        title="Start free. Upgrade only when you need more."
        description="Everything public is free to use. If you need a tailored setup, get in touch and we will work something out."
      />

      <section className="site-container py-12 md:py-16">
        <div className="mx-auto grid max-w-4xl gap-6 md:grid-cols-2">
          {plans.map((plan) => (
            <div
              key={plan.name}
              className={
                'relative rounded-3xl border p-7 shadow-sm transition-shadow hover:shadow-md ' +
                (plan.highlight
                  ? 'border-primary/40 bg-card ring-1 ring-primary/15'
                  : 'border-border/80 bg-card')
              }
            >
              {plan.highlight ? (
                <span className="absolute -top-3 left-6 inline-flex items-center gap-1 rounded-full bg-primary px-3 py-1 text-xs font-semibold text-primary-foreground">
                  <Sparkles size={12} aria-hidden="true" />
                  Most popular
                </span>
              ) : null}
              <h2 className="text-lg font-semibold text-foreground">{plan.name}</h2>
              <p className="mt-3 text-4xl font-bold tracking-tight text-foreground">
                {plan.price}
                <span className="text-sm font-normal text-muted-foreground">{plan.period}</span>
              </p>
              <ul className="mt-6 space-y-3 text-sm text-muted-foreground">
                {plan.features.map((feature) => (
                  <li key={feature} className="flex items-start gap-2">
                    <Check size={16} className="mt-0.5 shrink-0 text-primary" aria-hidden="true" />
                    {feature}
                  </li>
                ))}
              </ul>
              <a
                href={plan.href}
                className={
                  plan.highlight
                    ? 'mt-8 flex items-center justify-center gap-2 rounded-xl bg-primary px-4 py-3 text-center text-sm font-semibold text-primary-foreground shadow-sm transition-opacity hover:opacity-90'
                    : 'mt-8 flex items-center justify-center gap-2 rounded-xl border border-border bg-background px-4 py-3 text-center text-sm font-semibold text-foreground transition-colors hover:border-primary/35 hover:text-primary'
                }
              >
                {plan.cta}
                <ArrowRight size={15} aria-hidden="true" />
              </a>
            </div>
          ))}
        </div>

        <div className="mx-auto mt-16 max-w-4xl">
          <h2 className="text-2xl font-bold tracking-tight text-foreground">Frequently asked questions</h2>
          <div className="mt-6 space-y-3">
            {FAQ_ITEMS.map((item) => (
              <details
                key={item.question}
                className="group rounded-2xl border border-border/80 bg-card px-5 py-4 open:shadow-sm"
              >
                <summary className="flex cursor-pointer list-none items-center justify-between gap-4 text-sm font-semibold text-foreground marker:content-none">
                  {item.question}
                  <span className="text-primary transition-transform group-open:rotate-45" aria-hidden="true">
                    +
                  </span>
                </summary>
                <p className="mt-3 text-sm leading-6 text-muted-foreground">{item.answer}</p>
              </details>
            ))}
          </div>
        </div>
      </section>
      </main>
    </SiteShell>
  );
}

/** /about — site story and contact placeholder (static, pre-rendered). */
export function About() {
  useSEO({
    title: `About · ${SITE_NAME}`,
    description: `What ${SITE_NAME} is, who it is for, and how to get in touch.`,
    canonical: '/about',
    ...SITE_SEO_DEFAULTS,
  });
  useJsonLd([
    webPageJsonLd({
      name: `About ${SITE_NAME}`,
      description: `What ${SITE_NAME} is, who it is for, and how to get in touch.`,
      path: '/about',
      type: 'AboutPage',
    }),
    organizationJsonLd(),
  ]);

  const contactEmail = `hello@${SITE_DOMAIN}`;
  const cards = [
    {
      icon: Wrench,
      title: 'What we do',
      body: `${SITE_NAME} collects one focused browser-based tool and a growing set of practical guides. No account is needed to use the public pages; the admin console is only for site editors.`,
    },
    {
      icon: Compass,
      title: 'How the site works',
      body: 'Pages are pre-rendered at build time and served by a fast Go backend. Guides are stored in the content domain and published from the admin console with clean metadata and sitemaps.',
    },
    {
      icon: ShieldCheck,
      title: 'Privacy first',
      body: 'The browser tool runs locally on your device. Your input is not uploaded, stored or shared with anyone.',
    },
  ];

  return (
    <SiteShell>
      <main className="flex flex-1 flex-col">
      <PageHero
        eyebrow="About"
        title={`About ${SITE_NAME}`}
        description="A lightweight tool and guide site built to be calm, useful and easy to read."
      />

      <section className="site-container py-12 md:py-16">
        <div className="grid gap-5 md:grid-cols-3">
          {cards.map((card) => {
            const Icon = card.icon;
            return (
              <article
                key={card.title}
                className="site-card-lift rounded-2xl border border-border/80 bg-card p-6 shadow-sm"
              >
                <span className="flex size-10 items-center justify-center rounded-xl bg-primary/10 text-primary">
                  <Icon size={18} aria-hidden="true" />
                </span>
                <h2 className="mt-4 text-base font-semibold text-card-foreground">{card.title}</h2>
                <p className="mt-2 text-sm leading-6 text-muted-foreground">{card.body}</p>
              </article>
            );
          })}
        </div>

        <div className="mt-10 flex flex-col items-start justify-between gap-5 rounded-3xl border border-primary/20 bg-primary/5 p-6 md:flex-row md:items-center md:p-8">
          <div className="flex items-start gap-4">
            <span className="flex size-11 shrink-0 items-center justify-center rounded-2xl bg-primary/10 text-primary">
              <LifeBuoy size={20} aria-hidden="true" />
            </span>
            <div>
              <h2 className="text-lg font-semibold text-foreground">Contact</h2>
              <p className="mt-1 text-sm leading-6 text-muted-foreground">
                Questions, corrections or partnership requests: email{' '}
                <a href={`mailto:${contactEmail}`} className="site-prose-link">
                  {contactEmail}
                </a>
                .
              </p>
            </div>
          </div>
          <a
            href="/docs"
            className="inline-flex items-center gap-2 rounded-xl border border-border bg-card px-4 py-2.5 text-sm font-semibold text-foreground shadow-sm transition-colors hover:border-primary/35 hover:text-primary"
          >
            Read the docs
            <ArrowRight size={15} aria-hidden="true" />
          </a>
        </div>
      </section>
      </main>
    </SiteShell>
  );
}

/** /docs — editor and developer quick start (static, pre-rendered). */
export function Docs() {
  const firstCollection = SITE_COLLECTIONS[0];
  const description = `Quick start for ${SITE_NAME} editors and developers: publishing content, site.yaml and environment setup.`;
  useSEO({
    title: `Docs · ${SITE_NAME}`,
    description,
    canonical: '/docs',
    ...SITE_SEO_DEFAULTS,
  });
  useJsonLd(
    webPageJsonLd({ name: `Docs · ${SITE_NAME}`, description, path: '/docs', type: 'WebPage' }),
  );

  return (
    <SiteShell>
      <main className="flex flex-1 flex-col">
      <PageHero
        eyebrow="Documentation"
        title="Docs"
        description="Everything you need to publish content and run or edit this site."
      />

      <section className="site-container grid gap-6 py-12 md:py-16 lg:grid-cols-[1.2fr_0.8fr]">
        <div className="rounded-3xl border border-border/80 bg-card p-6 shadow-sm md:p-8">
          <div className="flex items-center gap-2">
            <BookOpen size={18} className="text-primary" aria-hidden="true" />
            <h2 className="text-xl font-semibold text-foreground">Publishing content</h2>
          </div>
          <ol className="mt-5 space-y-4">
            <li className="flex gap-3">
              <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/10 text-xs font-bold text-primary">
                1
              </span>
              <p className="text-sm leading-6 text-muted-foreground">
                Sign in at{' '}
                <a href="/admin/login" className="site-prose-link">
                  /admin/login
                </a>
                .
              </p>
            </li>
            <li className="flex gap-3">
              <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/10 text-xs font-bold text-primary">
                2
              </span>
              <p className="text-sm leading-6 text-muted-foreground">
                Open a collection in the content console and create a draft.
              </p>
            </li>
            <li className="flex gap-3">
              <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/10 text-xs font-bold text-primary">
                3
              </span>
              <p className="text-sm leading-6 text-muted-foreground">
                Save, preview, then publish. Published entries appear at{' '}
                <code className="rounded bg-muted px-1.5 py-0.5 text-xs text-foreground">
                  {firstCollection?.base ?? '/<collection>'}
                </code>{' '}
                immediately.
              </p>
            </li>
          </ol>

          <div className="mt-8 border-t border-border/70 pt-6">
            <h3 className="text-sm font-semibold uppercase tracking-wide text-muted-foreground">
              Your collections
            </h3>
            <div className="mt-3 grid gap-3 sm:grid-cols-2">
              {SITE_COLLECTIONS.map((collection) => (
                <div
                  key={collection.key}
                  className="rounded-2xl border border-border/80 bg-background/60 p-4"
                >
                  <h4 className="text-sm font-semibold text-foreground">{collection.label}</h4>
                  <p className="mt-1 text-xs leading-5 text-muted-foreground">
                    Public path <code className="text-foreground">{collection.base}</code>
                  </p>
                  <div className="mt-3 flex flex-wrap gap-3 text-xs font-medium">
                    <a href={collection.base} className="site-prose-link">
                      View
                    </a>
                    <a href={`/admin/content/${collection.key}`} className="site-prose-link">
                      Manage
                    </a>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>

        <div className="space-y-5">
          <div className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm">
            <h2 className="text-base font-semibold text-foreground">Changing site configuration</h2>
            <p className="mt-2 text-sm leading-6 text-muted-foreground">
              Site name, language, collections and integrations live in{' '}
              <code className="rounded bg-muted px-1.5 py-0.5 text-xs text-foreground">site.yaml</code>{' '}
              at the repository root. Regenerate the derived files after editing it.
            </p>
          </div>
          <div className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm">
            <h2 className="text-base font-semibold text-foreground">Environment</h2>
            <p className="mt-2 text-sm leading-6 text-muted-foreground">
              Required runtime variables are documented in{' '}
              <code className="rounded bg-muted px-1.5 py-0.5 text-xs text-foreground">.env.example</code>.
              Production boot validates secrets, cookies, trusted proxies and the public base URL
              before serving traffic.
            </p>
          </div>
          <div className="rounded-2xl border border-primary/20 bg-primary/5 p-5">
            <h2 className="text-base font-semibold text-foreground">Need a hand?</h2>
            <p className="mt-2 text-sm leading-6 text-muted-foreground">
              Head to the About page for contact details, or open the admin console directly.
            </p>
            <a
              href="/admin/login"
              className="mt-4 inline-flex items-center gap-2 rounded-xl bg-primary px-4 py-2.5 text-sm font-semibold text-primary-foreground shadow-sm transition-opacity hover:opacity-90"
            >
              Go to admin
              <ArrowRight size={15} aria-hidden="true" />
            </a>
          </div>
        </div>
      </section>
      </main>
    </SiteShell>
  );
}
