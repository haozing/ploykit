
import { useConfirm } from '../../components/ConfirmDialog'
import { SettingsCard } from '../../components/SettingsCard'
import { StatusBadge } from '../../components/StatusBadge'
import { Alert, AlertDescription } from '../../components/ui/alert'
import { Button } from '../../components/ui/button'
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from '../../components/ui/item'
import { Spinner } from '../../components/ui/spinner'
import { formatDate } from '../../lib/utils'
import { useT } from '../../i18n'

/**
 * LegalAndPrivacySection -- optional "Legal & Privacy" block for account settings pages
 * (docs/plan-legal-compliance-framework-2026-10-25.md §6 LC-4 / §9; audit L2/L8).
 *
 * Two self-service entries:
 * - **Data export** (LC-5 DSAR): `onExportData` is wired by the product (download or redirect);
 * - **Subscription cancellation** (LC-4 CA ARL "cancel in same medium with same difficulty"): the confirm
 *   dialog branches the promised copy by channel `ChannelCaps.CancelTiming` -- immediate/period_end/unknown,
 *   and the unknown branch (channel has no direct cancel, request goes to an ops queue) **never pretends
 *   self-service stop of billing**; it only promises "accepted, completed manually in the channel console".
 *
 * Pure display + callback component: **no fetch**. Subscription snapshot, busy, error (including the
 * cancel result outcome, e.g. honestly reporting operator_pending) are all fed in by the caller -- the
 * same philosophy as SignInForm's "optional props omitted mean not rendered": no subscription props, no
 * cancel region; no onExportData, no export button; zero visible content (no subscription and no export
 * entry) returns null for the whole block, zero-cost embedding in product account pages.
 *
 * The confirm dialog reuses the global ConfirmProvider (useConfirm / ConfirmDialogBody lazy asset); the
 * host must mount ConfirmProvider -- AppProviders includes it by default.
 */

/** Subscription snapshot (fed by the product from useBilling()/its own state; the component does not fetch) */
export interface LegalAndPrivacySubscription {
  /** Current plan code/name (display only) */
  plan: string
  /** Next renewal time (ISO); the "keep until" in period_end cancellation copy refers to this */
  renewsAt?: string
  /** Channel cancel timing (passthrough of ChannelCaps.CancelTiming), determines the confirm dialog's promised copy */
  cancelTiming?: 'immediate' | 'period_end' | ''
  /** Time a cancel request was already submitted (ISO): the button switches to a disabled "cancellation accepted" state */
  cancelRequestedAt?: string
}

export interface LegalAndPrivacySectionProps {
  subscription?: LegalAndPrivacySubscription
  /** DSAR export entry: click fires the callback; the component sends no request */
  onExportData?: () => void
  /** Cancel subscription entry: fires after the confirm dialog passes; the request and result display are the caller's responsibility */
  onCancelSubscription?: () => void
  /** Caller request in progress: disable all action buttons */
  busy?: boolean
  /** Failure/result copy rendered by the caller (e.g. honest notice that cancellation went to the ops queue) */
  error?: string | null
}

// Confirm dialog copy has three branches (LC-4): matching the Caps timing one-to-one; comma-separated short sentences
// are externally promised copy -- align with §6 LC-4 decisions before editing. i18n (plan B): via the
// g7 shard account.legal.* dictionary.
function cancelTimingCopy(sub: LegalAndPrivacySubscription, t: (key: string, vars?: Record<string, string | number>) => string): string {
  if (sub.cancelTiming === 'immediate') return t('account.legal.timingImmediate')
  if (sub.cancelTiming === 'period_end') {
    return sub.renewsAt
      ? t('account.legal.timingPeriodEnd', { date: formatDate(sub.renewsAt) })
      : t('account.legal.timingPeriodEndFallback')
  }
  return t('account.legal.timingUnknown')
}

export function LegalAndPrivacySection({
  subscription,
  onExportData,
  onCancelSubscription,
  busy = false,
  error = null,
}: LegalAndPrivacySectionProps) {
  const confirm = useConfirm()
  const t = useT() // i18n (plan B): block copy comes from the dictionary (g7 shard account.legal.*)

  // Zero-visible-complexity ruling (§9): render nothing for the whole block when there is neither a subscription snapshot nor an export entry.
  // busy/error are companion states of actions; no action means nothing to present.
  if (!subscription && !onExportData) return null

  const cancelRequested = Boolean(subscription?.cancelRequestedAt)

  const handleCancelClick = () => {
    if (!subscription) return
    void confirm({
      title: t('account.legal.cancel'),
      description: cancelTimingCopy(subscription, t),
      confirmText: t('account.legal.confirmCancel'),
      danger: true,
    }).then((ok) => {
      if (ok) onCancelSubscription?.()
    })
  }

  return (
    <SettingsCard
      title={t('account.legal.title')}
      description={t('account.legal.desc')}
    >
      <div className="space-y-3">
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}

        {onExportData && (
          <Item variant="outline">
            <ItemContent className="min-w-0">
              <ItemTitle>{t('account.legal.myData')}</ItemTitle>
              <ItemDescription>
                {t('account.legal.exportDesc')}
              </ItemDescription>
            </ItemContent>
            <ItemActions>
              <Button
                variant="outline"
                size="sm"
                disabled={busy}
                onClick={onExportData}
              >
                {busy && <Spinner aria-hidden="true" />}
                {t('account.legal.export')}
              </Button>
            </ItemActions>
          </Item>
        )}

        {subscription && (
          <Item variant="outline">
            <ItemContent className="min-w-0">
              <ItemTitle>{t('account.legal.subscription')}</ItemTitle>
              <ItemDescription data-testid="legal-subscription">
                {subscription.plan}
                {subscription.renewsAt &&
                  t('account.legal.renewsOn', { date: formatDate(subscription.renewsAt) })}
              </ItemDescription>
            </ItemContent>
            <ItemActions>
              {cancelRequested ? (
                // A cancel request was already submitted: cannot start another (LC-4 ops queue semantics,
                // result/outcome reported honestly by the caller via error/external state)
                onCancelSubscription ? (
                  <Button variant="outline" size="sm" disabled>
                    {t('account.legal.cancelRequested')}
                  </Button>
                ) : (
                  <StatusBadge label={t('account.legal.cancelRequested')} tone="neutral" />
                )
              ) : (
                onCancelSubscription && (
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={busy}
                    onClick={handleCancelClick}
                  >
                    {busy && <Spinner aria-hidden="true" />}
                    {t('account.legal.cancel')}
                  </Button>
                )
              )}
            </ItemActions>
          </Item>
        )}
      </div>
    </SettingsCard>
  )
}
