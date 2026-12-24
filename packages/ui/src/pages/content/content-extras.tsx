import {
  asFaqs,
  asKeyFacts,
  asLastVerified,
  formatContentDate,
  type ContentFaq,
  type ContentKeyFact,
} from './content-props'

function cx(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(' ')
}

/**
 * Renders the optional answer-style fields from an entry's `data` object
 * (`last_verified`, `key_facts`, `faqs`). Shared by the built-in `article`
 * template and the site-owned templates so every content template presents
 * the same facts visibly; FAQPage JSON-LD is emitted automatically by
 * ContentEntry from `data.faqs`.
 */
export function ContentLastVerified({
  value,
  className,
}: {
  value: string | null | undefined
  className?: string
}) {
  const raw = asLastVerified(value)
  if (!raw) return null
  const display = formatContentDate(raw) || raw
  return (
    <span
      className={cx('inline-flex items-center gap-1 text-sm text-muted-foreground', className)}
      data-content-last-verified=""
    >
      Last verified: <time dateTime={raw}>{display}</time>
    </span>
  )
}

export function ContentKeyFactsSection({
  facts,
  className,
}: {
  facts: readonly ContentKeyFact[]
  className?: string
}) {
  const items = asKeyFacts(facts)
  if (items.length === 0) return null
  return (
    <section
      aria-label="Key facts"
      className={cx('w-full', className)}
      data-content-key-facts=""
    >
      <h2 className="text-xl font-semibold tracking-tight text-foreground">Key facts</h2>
      <dl className="mt-5 grid gap-3 sm:grid-cols-2">
        {items.map((fact, index) => (
          <div
            key={`${fact.label}-${index}`}
            className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm"
          >
            {fact.label ? (
              <dt className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                {fact.label}
              </dt>
            ) : null}
            <dd className={cx('text-sm font-medium text-card-foreground', fact.label && 'mt-1.5')}>
              {fact.value}
            </dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

export function ContentFaqSection({
  faqs,
  className,
}: {
  faqs: readonly ContentFaq[]
  className?: string
}) {
  const items = asFaqs(faqs)
  if (items.length === 0) return null
  return (
    <section
      aria-label="Frequently asked questions"
      className={cx('w-full', className)}
      data-content-faq=""
    >
      <h2 className="text-xl font-semibold tracking-tight text-foreground">
        Frequently asked questions
      </h2>
      <div className="mt-5 space-y-3">
        {items.map((faq, index) => (
          <div
            key={`${faq.question}-${index}`}
            className="rounded-2xl border border-border/80 bg-card p-5 shadow-sm"
          >
            <h3 className="text-base font-semibold text-card-foreground">{faq.question}</h3>
            <p className="mt-2 text-sm leading-6 text-muted-foreground">{faq.answer}</p>
          </div>
        ))}
      </div>
    </section>
  )
}
