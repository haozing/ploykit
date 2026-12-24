import { cn, statusLabel, statusTone, STATUS_TONE_CLASS, type StatusTone } from '../lib/utils'
import { useLang } from '../i18n'

// Business-semantic component (no shadcn equivalent; kept per the "use stock if it exists, otherwise keep in business layer" rule):
// a badge mapping subscription/order/delivery business states to tone and copy, moved out of the stock-mirrored badge.tsx.
// Optional label/tone overrides: when a business-layer state set (e.g. WS connection state) reuses the same visuals,
// it skips statusLabel/statusTone default mapping; omitting them keeps behavior exactly as before.
export function StatusBadge({
  status,
  label,
  tone,
  className,
}: {
  /** Business state key (derives default copy/tone); meaningless when both label+tone are omitted, and when all given only className applies */
  status?: string
  /** Override default copy (statusLabel(status)) */
  label?: string
  /** Override default tone (statusTone(status)), a key of STATUS_TONE_CLASS */
  tone?: StatusTone
  className?: string
}) {
  // Subscribe to the language context so a lang switch re-renders the badge
  // and re-resolves statusLabel() against the new locale.
  useLang()
  return (
    <span className={cn('inline-flex items-center rounded-full border px-2.5 py-0.5 text-xs font-medium whitespace-nowrap',
      STATUS_TONE_CLASS[tone ?? statusTone(status ?? '')], className)}>
      {label ?? statusLabel(status ?? '')}
    </span>
  )
}
