/**
 * GA4 analytics bootstrap (docs/visitor-analytics.md Route 1 product wiring).
 *
 * The measurement ID arrives through the public /config payload
 * (ga4_measurement_id: site.yaml integrations.ga4 default, admin settings, or
 * GA4_MEASUREMENT_ID env). It is a public identifier, not a credential.
 * SPA navigations need no extra code: GA4 enhanced measurement observes the
 * history API, which TanStack Router navigations use.
 */

/** Module-level one-shot gate: effects re-run across SPA navigations; inject once. */
let booted = false

export function bootGA4(measurementId: string) {
  if (typeof window === 'undefined' || booted || !measurementId) return
  booted = true

  const w = window as any
  w.dataLayer = w.dataLayer || []
  w.gtag = function (...args: unknown[]) {
    w.dataLayer.push(args)
  }
  w.gtag('js', new Date())
  w.gtag('config', measurementId)

  const s = document.createElement('script')
  s.async = true
  s.src = `https://www.googletagmanager.com/gtag/js?id=${encodeURIComponent(measurementId)}`
  document.head.appendChild(s)
}
