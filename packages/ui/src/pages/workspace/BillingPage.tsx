
import { useState } from 'react'
import { useSearchParamsCompat } from '../../router'
import { useQueryClient } from '@tanstack/react-query'
import { PageHeader, PageLoading, PageError, PageEmpty } from '../../components/Page'
import { DataTable, type Column } from '../../components/DataTable'
import { SettingsCard } from '../../components/SettingsCard'
import { useConfirm } from '../../components/ConfirmDialog'
import { toast } from '../../components/toast'
import { Button } from '../../components/ui/button'
import { Alert, AlertDescription } from '../../components/ui/alert'
import { Spinner } from '../../components/ui/spinner'
import { Badge } from '../../components/ui/badge'
import { StatusBadge } from '../../components/StatusBadge'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '../../components/ui/select'
import { useApi } from '@ploykit/hooks'
import { useBilling } from '@ploykit/hooks'
import { useSiteConfig } from '@ploykit/hooks'
import { useUsage } from '@ploykit/hooks'
import { useWorkspace, permKeyVisible, roleSatisfies } from '@ploykit/hooks'
import {
  queryKeys, type PKOrder, type PKPlan, type PKSubscription,
} from '@ploykit/hooks'
import { formatDateTime, cn } from '../../lib/utils'
import { apiErrorMessage } from '../../lib/api-error'
import { rememberPendingCheckout } from '../../lib/checkout-session'
import { useT, useLang } from '../../i18n'

type Interval = 'monthly' | 'yearly'
type CheckoutInterval = Interval | 'one_time'

// i18n (g6 shard): label copy goes into the dictionary, the code table keeps only keys; channel/period/limit values are resolved via t() inside the component.
const INTERVAL_LABEL_KEY: Record<Interval, string> = {
  monthly: 'workspace.billing.intervalMonthly',
  yearly: 'workspace.billing.intervalYearly',
}
const INTERVAL_UNIT_KEY: Record<Interval, string> = {
  monthly: 'workspace.billing.unitMonthly',
  yearly: 'workspace.billing.unitYearly',
}



const CHANNEL_LABEL_KEY: Record<string, string> = {
  stripe: 'workspace.billing.channelStripe',
  alipay: 'workspace.billing.channelAlipay',
  wechat: 'workspace.billing.channelWechat',
  manual: 'workspace.billing.channelManual',
}


const LIMIT_LABEL_KEY: Record<string, string> = {
  tasks_monthly: 'workspace.billing.limitTasksMonthly',
  workspaces: 'workspace.billing.limitWorkspaces',
  seats: 'workspace.billing.limitSeats',
  webhooks: 'workspace.billing.limitWebhooks',
}

function priceCentsOf(plan: PKPlan, interval: Interval): number {
  const derived = interval === 'yearly' ? plan.yearly : plan.monthly
  if (typeof derived === 'number' && derived >= 0) return derived
  const key = interval === 'yearly' ? 'price_yearly_cents' : 'price_monthly_cents'
  return plan.limits[key] ?? 0
}

function oneTimePriceCentsOf(plan: PKPlan): number {
  if (typeof plan.one_time === 'number' && plan.one_time >= 0) return plan.one_time
  return plan.limits.price_one_time_cents ?? 0
}

function sellableIntervalsOf(plan: PKPlan): string[] | null {
  return Array.isArray(plan.sellable_intervals) ? plan.sellable_intervals : null
}

function hasSubscriptionPriceKey(plan: PKPlan): boolean {
  return (
    plan.limits.price_monthly_cents !== undefined ||
    plan.limits.price_yearly_cents !== undefined ||
    (typeof plan.monthly === 'number' && plan.monthly >= 0) ||
    (typeof plan.yearly === 'number' && plan.yearly >= 0)
  )
}

// ADR 0020: sellable_intervals is the server-derived authority when present.
// Mirrors billing/app PlanView.IsSubscriptionPlan: monthly/yearly sellable
// wins; a free tier (empty sellable_intervals, non-positive one_time price)
// stays a subscription candidate. Old backends without the field keep the
// price-key capability fallback.
function isSubscriptionCandidate(plan: PKPlan): boolean {
  const sellable = sellableIntervalsOf(plan)
  if (sellable) {
    if (sellable.some((iv) => iv === 'monthly' || iv === 'yearly')) return true
    return sellable.length === 0 && oneTimePriceCentsOf(plan) <= 0
  }
  return hasSubscriptionPriceKey(plan)
}

// A subscription card may only sell intervals the server declares sellable.
// Without sellable_intervals, fall back to the legacy positive-price
// capability (a 0-priced free tier stays visible but is not purchasable).
function supportsSubscriptionInterval(plan: PKPlan, interval: Interval): boolean {
  const sellable = sellableIntervalsOf(plan)
  if (sellable) return sellable.includes(interval)
  return priceCentsOf(plan, interval) > 0
}

// One-time offers are declared by the server via sellable_intervals including
// "one_time"; old backends fall back to a one-time-only price key. Unsellable
// offers (no positive price, or not declared sellable) stay out of the UI.
function isSellableOneTimeOffer(plan: PKPlan): boolean {
  if (oneTimePriceCentsOf(plan) <= 0) return false
  const sellable = sellableIntervalsOf(plan)
  if (sellable) return sellable.includes('one_time')
  if (hasSubscriptionPriceKey(plan)) return false
  return plan.limits.price_one_time_cents !== undefined || (typeof plan.one_time === 'number' && plan.one_time > 0)
}



// Zero price (free tier) is not handled here: call sites use t('workspace.billing.freePrice') to show "Free".
function fmtCents(cents: number, currency?: string): string {
  if (cents === 0) return ''
  const cur = (currency ?? 'CNY').toUpperCase()
  const symbol = cur === 'CNY' ? '¥' : `${cur} `
  return `${symbol}${(cents / 100).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`
}

export interface BillingPageProps {

  channel?: string
}

export function BillingPage({ channel = 'stripe' }: BillingPageProps = {}) {
  const t = useT()
  const lang = useLang()
  const { current } = useWorkspace()
  const { subscription, plans, loading, error: loadError, refresh } = useBilling()
  // Purchases and order cancellation require billing:manage on the server.
  const canManageBilling = current?.role_perms
    ? permKeyVisible(current.role_perms, 'billing:manage')
    : roleSatisfies(current?.role, 'admin')
  const { usage } = useUsage()
  const api = useApi()
  const confirm = useConfirm()
  const qc = useQueryClient()

  const intervalLabel = (it: string): string => {
    if (it === 'one_time') return lang === 'zh' ? '一次性' : 'One-time'
    const key = INTERVAL_LABEL_KEY[it as Interval]
    return key ? t(key) : it
  }
  const channelLabel = (code: string): string => {
    const key = CHANNEL_LABEL_KEY[code]
    return key ? t(key) : code
  }


  const [searchParams, setSearchParams] = useSearchParamsCompat()
  const [interval, setInterval] = useState<Interval>(
    searchParams.get('interval') === 'yearly' ? 'yearly' : 'monthly',
  )
  const [payChannelSel, setPayChannelSel] = useState(searchParams.get('channel') ?? channel)
  const [checkoutPlan, setCheckoutPlan] = useState<string | null>(null)
  const targetPlanCode = searchParams.get('plan')

  const [manualNote, setManualNote] = useState<string | null>(null)


  const syncParams = (next: { interval?: Interval; channel?: string }) => {
    const p = new URLSearchParams(searchParams)
    if (next.interval) p.set('interval', next.interval)
    if (next.channel) p.set('channel', next.channel)
    setSearchParams(p, { replace: true })
  }




  const configQ = useSiteConfig()
  const billingChannels = configQ.data?.billing_channels


  const channelOptions = billingChannels !== undefined ? billingChannels : Object.keys(CHANNEL_LABEL_KEY)


  const payChannel =
    billingChannels !== undefined && billingChannels.length > 0 && !billingChannels.includes(payChannelSel)
      ? billingChannels[0]
      : payChannelSel
  const noChannels = billingChannels !== undefined && billingChannels.length === 0

  const wsId = current?.id ?? ''


  const orders: PKOrder[] = subscription?.orders ?? []
  const currentPlanCode = subscription?.plan_code ?? null
  // UP-8/D4 + ADR 0020: subscription cards and one-time offers are separate
  // surfaces. Subscription candidates mirror PlanView.IsSubscriptionPlan;
  // one-time offers are only shown when actually sellable.
  const sortedPlans = [...plans]
    .filter(isSubscriptionCandidate)
    .sort((a, b) => a.sort_no - b.sort_no)
  const oneTimeOffers = [...plans]
    .filter(isSellableOneTimeOffer)
    .sort((a, b) => a.sort_no - b.sort_no)
  // Persistent credit wallet projection from /api/usage (ADR 0020): shown
  // separately from subscription allowances so purchased credits are visible
  // to the buyer immediately after a one-time checkout.
  const walletEntries = Object.entries(usage?.wallet ?? {})
    .filter(([, bal]) => bal && (bal.available > 0 || bal.debt > 0))
    .sort(([a], [b]) => a.localeCompare(b))
  const walletTitle = lang === 'zh' ? '积分余额' : 'Credit balance'
  const walletDescription =
    lang === 'zh'
      ? '一次性购买所得的持久积分，跨月有效，优先按消费顺序扣除。'
      : 'Persistent credits from one-time purchases; they carry across months and are spent in expiry order.'

  // Only intervals some subscription plan can actually be checked out with
  // are selectable; a monthly-only catalog never exposes a submit-able yearly
  // cycle. If the URL/state asks for an interval nobody sells, clamp to the
  // first sellable one.
  const availableIntervals: Interval[] = (['monthly', 'yearly'] as Interval[]).filter((iv) =>
    sortedPlans.some((p) => supportsSubscriptionInterval(p, iv)),
  )
  const activeInterval: Interval =
    availableIntervals.length === 0 || availableIntervals.includes(interval)
      ? interval
      : availableIntervals[0]

  const oneTimeTitle = lang === 'zh' ? '一次性积分包' : 'One-time credit packs'
  const oneTimeDescription =
    lang === 'zh'
      ? '一次性购买，不改变当前订阅套餐。'
      : 'One-time purchases that do not change your current subscription plan.'
  const buyLabel = lang === 'zh' ? '购买' : 'Buy'
  const intervalUnavailableNote =
    lang === 'zh' ? '所选计费周期不可用。' : 'Not available for the selected billing interval.'
  const offerUnavailableNote =
    lang === 'zh'
      ? '暂不可购买：站点未配置任何支付渠道，请联系管理员。'
      : 'Purchase unavailable: no payment channels are configured on this site. Please contact the admin.'

  const offerFeaturesOf = (plan: PKPlan): string[] => {
    if (Array.isArray(plan.features) && plan.features.length > 0) {
      return plan.features.filter((f) => f.trim() !== '')
    }
    return Object.entries(plan.limits)
      .filter(([k]) => !k.startsWith('price_') && k !== 'trial_days')
      .map(([k, v]) => t('workspace.billing.featureLine', {
        label: LIMIT_LABEL_KEY[k] ? t(LIMIT_LABEL_KEY[k]) : k,
        value: v < 0 ? t('workspace.billing.unlimited') : v,
      }))
  }

  const checkoutDescription =
    payChannel === 'manual'
      ? t('workspace.billing.checkoutDescManual')
      : payChannel === 'stripe'
        ? t('workspace.billing.checkoutDescStripe')
        : t('workspace.billing.checkoutDescOther')

  const refreshBilling = () => qc.invalidateQueries({ queryKey: queryKeys.billing })

  const handleCheckout = async (plan: PKPlan, checkoutInterval: CheckoutInterval) => {
    if (!canManageBilling) return
    if (checkoutInterval === 'one_time') {
      if (!isSellableOneTimeOffer(plan)) return
    } else if (!supportsSubscriptionInterval(plan, checkoutInterval)) {
      return
    }
    if (noChannels || (billingChannels !== undefined && billingChannels.length > 0 && !billingChannels.includes(payChannel))) {
      toast.error(t('workspace.billing.channelNotConfigured'))
      return
    }
    setCheckoutPlan(plan.code)
    setManualNote(null)
    const startedAt = Date.now()
    try {
      const res = await api.post<{ action_url?: string; order_id?: string }>('/api/billing/checkout', {
        plan_code: plan.code, interval: checkoutInterval, channel: payChannel,
      })
      if (res.action_url) {
        // The gateway redirect is a full page load, so the in-memory query
        // cache does not survive it. Persist this checkout's order id for the
        // success page to poll the exact order (POST /api/billing/checkout
        // already returns order_id; older backends omit it and the success
        // page falls back to its baseline flow).
        if (res.order_id) {
          rememberPendingCheckout({ orderId: res.order_id, startedAt, wsId })
        }
        window.location.href = res.action_url
      } else if (payChannel === 'manual') {



        setManualNote(t('workspace.billing.orderCreatedNote', { plan: plan.name }))
        toast.success(t('workspace.billing.orderCreatedToast'))
        await refreshBilling()
      } else {
        toast.error(t('workspace.billing.noRedirect'))
      }
    } catch (e) {
      toast.error(apiErrorMessage(e, t('workspace.billing.checkoutFailed')))
    } finally {
      setCheckoutPlan(null)
    }
  }

  const handleCancel = async (order: PKOrder) => {

    if (!(await confirm({
      title: t('workspace.billing.cancelOrderTitle'),
      description: t('workspace.billing.cancelOrderDesc', {
        plan: order.plan_code,
        interval: intervalLabel(order.interval),
      }),
      confirmText: t('workspace.billing.cancelOrderTitle'), danger: true,
    }))) return
    try {
      await api.post(`/api/billing/orders/${order.id}/cancel`)
      await refreshBilling()
      toast.success(t('workspace.billing.orderCanceled'))
    } catch (e) {
      toast.error(apiErrorMessage(e, t('workspace.billing.cancelFailed')))
    }
  }

  const orderColumns: Column<PKOrder>[] = [
    { key: 'plan_code', header: t('workspace.billing.colPlan'), render: (o) => <span className="font-medium">{o.plan_code}</span> },
    { key: 'interval', header: t('workspace.billing.colInterval'), render: (o) => intervalLabel(o.interval) },
    { key: 'amount_cents', header: t('workspace.billing.colAmount'), render: (o) => o.amount_cents === 0 ? t('workspace.billing.freePrice') : fmtCents(o.amount_cents, o.currency) },
    { key: 'status', header: t('workspace.billing.colStatus'), render: (o) => <StatusBadge status={o.status} /> },
    { key: 'created_at', header: t('workspace.billing.colCreatedAt'), render: (o) => <span className="text-muted-foreground">{formatDateTime(o.created_at)}</span> },
    {
      key: 'actions', header: t('workspace.billing.colActions'), className: 'text-right',
      render: (o) =>
        o.status === 'pending' && canManageBilling ? (
          <Button size="sm" variant="outline" onClick={() => handleCancel(o)}>{t('workspace.billing.cancel')}</Button>
        ) : null,
    },
  ]

  if (!wsId) {
    return (
      <div>
        <PageHeader title={t('workspace.billing.title')} />
        <PageEmpty label={t('workspace.billing.emptyNoWs')} />
      </div>
    )
  }
  if (loading) return <PageLoading label={t('workspace.billing.loading')} />

  if (loadError) {
    return (
      <div>
        <PageHeader title={t('workspace.billing.title')} />
        <PageError
          message={apiErrorMessage(loadError, t('workspace.billing.loadFailed'))}
          onRetry={() => {
            void refresh()
          }}
        />
      </div>
    )
  }

  return (
    <div>
      <PageHeader title={t('workspace.billing.title')} />

      {/* Current plan */}
      <SettingsCard
        title={t('workspace.billing.currentPlanCard')}
        cta={<Badge variant="outline">{currentPlanCode ?? t('workspace.billing.unknownPlan')}</Badge>}
      >
        <p className="text-sm text-muted-foreground">
          {t('workspace.billing.summaryPlanPrefix')}<span className="font-medium text-foreground">{currentPlanCode ?? '—'}</span>
          {t('workspace.billing.summaryOrders', { total: orders.length, pending: orders.filter((o) => o.status === 'pending').length })}
        </p>
      </SettingsCard>

      {/* Plan selection */}
      <SettingsCard title={t('workspace.billing.choosePlan')} description={checkoutDescription}>
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          {/* interval switch pill (formbricks layout); unsellable periods disabled */}
          <div className="w-fit rounded-xl border bg-muted p-1" role="group" aria-label={t('workspace.billing.billingCycleAria')}>
            {(['monthly', 'yearly'] as Interval[]).map((it) => {
              const supported = availableIntervals.includes(it)
              return (
                <button
                  key={it}
                  type="button"
                  disabled={!supported}
                  onClick={() => { setInterval(it); syncParams({ interval: it }) }}
                  className={cn(
                    'rounded-lg px-3 py-1.5 text-sm font-medium transition-colors',
                    activeInterval === it
                      ? 'bg-primary text-primary-foreground shadow-sm'
                      : 'text-muted-foreground hover:text-foreground',
                    !supported && 'cursor-not-allowed opacity-50 hover:text-muted-foreground',
                  )}
                >
                  {intervalLabel(it)}
                </button>
              )
            })}
          </div>
          <div className="flex items-center gap-2">
            <Select value={payChannel} onValueChange={(v) => {
              if (typeof v === 'string') { setPayChannelSel(v); syncParams({ channel: v }) }
            }}>
              <SelectTrigger size="sm" className="w-44" aria-label={t('workspace.billing.channelAria')}>
                <SelectValue>{channelLabel(payChannel)}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                {channelOptions.map((code) => (
                  <SelectItem key={code} value={code}>{channelLabel(code)}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>

        {/* B1/G4: offline payment guidance for manual with empty InfoURL (stays visible when the order succeeds but there is no checkout) */}
        {manualNote && (
          <Alert className="mb-4 border-(--warning)/40 bg-(--warning)/15">
            <AlertDescription className="text-(--warning)/90">{manualNote}</AlertDescription>
          </Alert>
        )}

        {sortedPlans.length === 0 && (
          <PageEmpty label={t('workspace.billing.noPlans')} hint={t('workspace.billing.noPlansHint')} />
        )}

        <div className="grid gap-4 lg:grid-cols-3" data-testid="billing-subscription-plans">
          {sortedPlans.map((plan) => {
            const isCurrent = plan.code === currentPlanCode
            const isTarget = plan.code === targetPlanCode
            const intervalSellable = supportsSubscriptionInterval(plan, activeInterval)
            const price = priceCentsOf(plan, activeInterval)
            const features = Object.entries(plan.limits)
              .filter(([k]) => !k.startsWith('price_') && k !== 'trial_days')
              .map(([k, v]) => t('workspace.billing.featureLine', {
                label: LIMIT_LABEL_KEY[k] ? t(LIMIT_LABEL_KEY[k]) : k,
                value: v < 0 ? t('workspace.billing.unlimited') : v,
              }))
            return (
              <div
                key={plan.code}
                data-plan-code={plan.code}
                className={cn(
                  'flex flex-col rounded-xl border bg-card p-5 shadow-xs',
                  isCurrent && 'border-primary/40',
                  isTarget && !isCurrent && 'border-primary/60',
                )}
              >
                <div className="flex items-center justify-between">
                  <p className="font-semibold">{plan.name}</p>
                  {isCurrent && <Badge>{t('workspace.billing.currentPlanBadge')}</Badge>}
                </div>
                <p className="mt-3 text-3xl font-bold tabular-nums">
                  {price === 0 ? t('workspace.billing.freePrice') : fmtCents(price, plan.currency)}
                  {price > 0 && (
                    <span className="text-sm font-normal text-muted-foreground">
                      {` / ${t(INTERVAL_UNIT_KEY[activeInterval])}`}
                    </span>
                  )}
                </p>
                <Button
                  className="mt-4 w-full"
                  variant={isCurrent ? 'secondary' : 'default'}
                  disabled={!canManageBilling || isCurrent || checkoutPlan !== null || noChannels || !intervalSellable}
                  onClick={() => handleCheckout(plan, activeInterval)}
                >
                  {isCurrent
                    ? t('workspace.billing.currentPlanBadge')
                    : checkoutPlan === plan.code
                      ? (
                        <span className="inline-flex items-center gap-1.5">
                          <Spinner className="size-3.5" aria-hidden="true" />
                          {t('workspace.billing.redirecting')}
                        </span>
                      )
                      : t('workspace.billing.upgrade')}
                </Button>
                {/* F8: make upgrade-unavailable reasons visible (not just title hover). B1/G4: with the dynamic channel table only
                  * "site has zero channels" remains as an unavailable scenario; copy is honest and no longer self-contradictory. */}
                {!isCurrent && !intervalSellable && !noChannels && (
                  <p className="mt-2 text-xs text-muted-foreground" role="note">
                    {intervalUnavailableNote}
                  </p>
                )}
                {!isCurrent && noChannels && (
                  <p className="mt-2 text-xs text-muted-foreground" role="note">
                    {t('workspace.billing.upgradeUnavailable')}
                  </p>
                )}
                {features.length > 0 && (
                  <ul className="mt-6 space-y-3 border-t pt-6 text-sm text-muted-foreground">
                    {features.map((f) => (
                      <li key={f} className="flex items-center gap-2">
                        <span className="text-primary">✓</span> {f}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )
          })}
        </div>
      </SettingsCard>

      {/* Persistent credit wallet balance (/api/usage.wallet): visible after purchase to verify arrival */}
      {walletEntries.length > 0 && (
        <SettingsCard title={walletTitle} description={walletDescription}>
          <dl className="grid gap-3 sm:grid-cols-2" data-testid="billing-wallet">
            {walletEntries.map(([key, bal]) => (
              <div
                key={key}
                data-wallet-key={key}
                className="flex items-center justify-between gap-3 rounded-xl border bg-card p-4"
              >
                <dt className="font-mono text-sm text-muted-foreground">
                  {LIMIT_LABEL_KEY[key] ? t(LIMIT_LABEL_KEY[key]) : key}
                </dt>
                <dd className="text-right">
                  <span className="text-2xl font-bold tabular-nums" data-wallet-available={bal.available}>
                    {bal.available}
                  </span>
                  {bal.debt > 0 && (
                    <span className="ml-2 text-xs text-destructive" data-wallet-debt={bal.debt}>
                      {lang === 'zh' ? `欠款 ${bal.debt}` : `debt ${bal.debt}`}
                    </span>
                  )}
                </dd>
              </div>
            ))}
          </dl>
        </SettingsCard>
      )}

      {/* One-time credit pack: independent of the subscription grid, submits interval=one_time per channel */}
      {oneTimeOffers.length > 0 && (
        <SettingsCard title={oneTimeTitle} description={oneTimeDescription}>
          <div className="grid gap-4 lg:grid-cols-3" data-testid="billing-one-time-offers">
            {oneTimeOffers.map((plan) => {
              const price = oneTimePriceCentsOf(plan)
              const features = offerFeaturesOf(plan)
              const isTarget = plan.code === targetPlanCode
              return (
                <div
                  key={plan.code}
                  data-offer-code={plan.code}
                  data-offer-price={price}
                  className={cn(
                    'flex flex-col rounded-xl border bg-card p-5 shadow-xs',
                    isTarget && 'border-primary/60',
                  )}
                >
                  <div className="flex items-center justify-between gap-2">
                    <p className="font-semibold">{plan.name}</p>
                    <Badge variant="outline">{lang === 'zh' ? '一次性' : 'One-time'}</Badge>
                  </div>
                  <p className="mt-3 text-3xl font-bold tabular-nums">
                    {price > 0 ? fmtCents(price, plan.currency) : t('workspace.billing.freePrice')}
                  </p>
                  <Button
                    className="mt-4 w-full"
                    disabled={!canManageBilling || checkoutPlan !== null || noChannels}
                    onClick={() => handleCheckout(plan, 'one_time')}
                  >
                    {checkoutPlan === plan.code ? (
                      <span className="inline-flex items-center gap-1.5">
                        <Spinner className="size-3.5" aria-hidden="true" />
                        {t('workspace.billing.redirecting')}
                      </span>
                    ) : (
                      buyLabel
                    )}
                  </Button>
                  {noChannels && (
                    <p className="mt-2 text-xs text-muted-foreground" role="note">
                      {offerUnavailableNote}
                    </p>
                  )}
                  {features.length > 0 && (
                    <ul className="mt-6 space-y-3 border-t pt-6 text-sm text-muted-foreground">
                      {features.map((f) => (
                        <li key={f} className="flex items-center gap-2">
                          <span className="text-primary">✓</span> {f}
                        </li>
                      ))}
                    </ul>
                  )}
                  {plan.refund_note && (
                    <p className="mt-4 text-xs leading-5 text-muted-foreground">{plan.refund_note}</p>
                  )}
                </div>
              )
            })}
          </div>
        </SettingsCard>
      )}

      {/* Orders */}
      <SettingsCard title={t('workspace.billing.ordersTitle')} bodyClassName="px-4 pt-4 pb-4">
        <DataTable
          columns={orderColumns}
          rows={orders}
          rowKey={(o) => o.id}
          empty={<PageEmpty label={t('workspace.billing.noOrders')} hint={t('workspace.billing.noOrdersHint')} />}
        />
      </SettingsCard>
    </div>
  )
}
