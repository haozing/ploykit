import { useEffect, useRef, useState } from 'react'
import { useNavigate } from '../../router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Skeleton } from '../../components/ui/skeleton'
import { Spinner } from '../../components/ui/spinner'
import { Button } from '../../components/ui/button'
import { PageEmpty, PageError } from '../../components/Page'
import { toast } from '../../components/toast'
import { useApi, useWorkspace, queryKeys, type PKOrder, type PKSubscription } from '@ploykit/hooks'
import { apiErrorMessage } from '../../lib/api-error'
import { useT } from '../../i18n'
import {
  checkoutOrderIdFromLocation,
  clearPendingCheckout,
  readPendingCheckout,
  type PendingCheckout,
} from '../../lib/checkout-session'

const POLL_MS = 5_000
const MAX_TRIES = 12
const TIMEOUT_MS = POLL_MS * MAX_TRIES
/** Browser vs server clock skew allowance for the created_at fallback. */
const ORDER_CREATED_SKEW_MS = 5_000

function toBaseline(sub: PKSubscription): { plan: string; paidIds: string } {
  return {
    plan: sub.plan_code,
    paidIds: sub.orders.filter((o) => o.status === 'paid').map((o) => o.id).sort().join(','),
  }
}

function isFailedOrder(order: PKOrder): boolean {
  return order.status === 'failed' || order.status === 'canceled' || order.status === 'refunded'
}

/** Fallback when the recent-orders window (latest 20) no longer contains the
 * checkout's order id: a paid order created at/after this checkout started. */
function hasNewPaidOrderSince(sub: PKSubscription, startedAt: number): boolean {
  return sub.orders.some((o) => {
    if (o.status !== 'paid') return false
    const ts = Date.parse(o.created_at)
    return Number.isFinite(ts) && ts >= startedAt - ORDER_CREATED_SKEW_MS
  })
}

export interface BillingSuccessPageProps {
  redirectTo?: string
}

export function BillingSuccessPage({ redirectTo = '/settings/workspace/billing' }: BillingSuccessPageProps = {}) {
  const t = useT()
  const { current } = useWorkspace()
  const wsId = current?.id ?? ''

  if (!wsId) {
    return (
      <div className="flex min-h-[60vh] flex-col items-center justify-center gap-3 p-6">
        <PageEmpty label={t('workspace.billingSuccess.noWsLabel')} hint={t('workspace.billingSuccess.noWsHint')} />
        <Button variant="link" render={<a href={redirectTo} />}>
          {t('workspace.billingSuccess.goBilling')}
        </Button>
      </div>
    )
  }

  // Keyed by workspace: switching workspaces remounts the flow, resetting the
  // baseline / poll counter / done flag instead of comparing across tenants.
  return <BillingSuccessPending key={wsId} wsId={wsId} redirectTo={redirectTo} />
}

function BillingSuccessPending({ wsId, redirectTo }: { wsId: string; redirectTo: string }) {
  const t = useT()
  const api = useApi()
  const qc = useQueryClient()
  const navigate = useNavigate()

  // Snapshot the pending checkout once per workspace mount. URL ?order_id=
  // wins when the success URL carries it; otherwise use the value BillingPage
  // saved before the full-page redirect.
  const [checkout] = useState<PendingCheckout | null>(() => {
    const stored = readPendingCheckout()
    const storedMatches = stored && stored.wsId === wsId ? stored : null
    const fromUrl = checkoutOrderIdFromLocation()
    if (fromUrl) {
      return {
        orderId: fromUrl,
        startedAt: storedMatches?.orderId === fromUrl ? storedMatches.startedAt : Date.now(),
        wsId,
      }
    }
    return storedMatches
  })

  const [baseline, setBaseline] = useState<{ plan: string; paidIds: string } | null>(() => {
    if (!wsId) return null
    const cached = qc.getQueryData<PKSubscription>(queryKeys.billingSubscription(wsId))
    return cached ? toBaseline(cached) : null
  })
  const tries = useRef(0)
  const done = useRef(false)

  const subQ = useQuery({
    queryKey: queryKeys.billingSubscription(wsId),
    queryFn: () => api.get<PKSubscription>('/api/billing/subscription'),
    enabled: !!wsId,
    refetchInterval: POLL_MS,
  })

  const finish = (ok: boolean, reason?: 'failed') => {
    if (done.current) return
    done.current = true
    if (ok) toast.success(t('workspace.billingSuccess.paidToast'))
    else if (reason === 'failed') toast.error(t('workspace.billingSuccess.failedToast'))
    else toast.info(t('workspace.billingSuccess.timeoutToast'))
    if (checkout) clearPendingCheckout()
    navigate(redirectTo)
  }
  // Keep the latest finish closure reachable from the wall-clock timer.
  const finishRef = useRef(finish)
  finishRef.current = finish

  // Wall-clock deadline, independent of query success: a persistent 500 or
  // offline poll never changes dataUpdatedAt, so the old counter-based timeout
  // spun forever. This timer always fires.
  useEffect(() => {
    const timer = setTimeout(() => finishRef.current(false), TIMEOUT_MS)
    return () => clearTimeout(timer)
  }, [])

  useEffect(() => {
    const sub = subQ.data
    if (!sub || done.current) return

    if (checkout) {
      // Confirm against THIS checkout's order facts — a full-page redirect
      // leaves no pre-payment baseline to compare against, and the plan/order
      // snapshot may already be post-payment by the time the first poll lands.
      const order = sub.orders.find((o) => o.id === checkout.orderId)
      if (order) {
        if (order.status === 'paid') {
          finishRef.current(true)
          return
        }
        if (isFailedOrder(order)) {
          finishRef.current(false, 'failed')
          return
        }
      } else if (hasNewPaidOrderSince(sub, checkout.startedAt)) {
        finishRef.current(true)
        return
      }
    } else {
      if (baseline === null) {
        setBaseline(toBaseline(sub))
        return
      }
      const planChanged = sub.plan_code !== baseline.plan
      const newPaid = toBaseline(sub).paidIds !== baseline.paidIds
      if (planChanged || newPaid) {
        finishRef.current(true)
        return
      }
    }

    tries.current += 1
    if (tries.current >= MAX_TRIES) finishRef.current(false)
    // baseline/checkout are mount-stable; polling advances only on dataUpdatedAt.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [subQ.dataUpdatedAt]) // eslint-disable-line react-hooks/exhaustive-deps

  if (subQ.isError) {
    return (
      <div className="flex min-h-[60vh] flex-col items-center justify-center gap-4 p-6">
        <PageError
          message={apiErrorMessage(subQ.error, t('workspace.billingSuccess.loadFailed'))}
          onRetry={subQ.refetch ? () => void subQ.refetch() : undefined}
        />
      </div>
    )
  }

  return (
    <div className="flex min-h-[60vh] flex-col items-center justify-center gap-4 p-6">
      <Spinner className="size-8 text-primary" />
      <p className="text-sm font-medium">{t('workspace.billingSuccess.confirming')}</p>
      <p className="text-xs text-muted-foreground">{t('workspace.billingSuccess.waitHint')}</p>
      <div className="mt-4 w-full max-w-md space-y-2" aria-hidden="true">
        <Skeleton className="h-4 w-full" />
        <Skeleton className="h-4 w-3/4" />
        <Skeleton className="h-4 w-1/2" />
      </div>
    </div>
  )
}
