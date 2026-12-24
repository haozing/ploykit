
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { DataTable, type Column } from '../../components/DataTable';
import { PageEmpty, PageError, PageLoading } from '../../components/Page';
import { StatusBadge } from '../../components/StatusBadge';
import { toast } from '../../components/toast';
import { Button } from '../../components/ui/button';
import { useApi } from '@ploykit/hooks';
import { useT } from '../../i18n';
import { adminError, formatCents } from './shared';
import {
  BILLING_CHANNELS_QUERY_KEY,
  type BillingChannelsEnvelope,
} from './BillingChannelsSection';

// BC-7 catalog-based channel product mapping (docs/plan-billing-channel-framework-2026-10-23.md):
// GET /api/admin/billing/catalog -> registered mapping rows + plan price list; for catalog_based channels
// x plan x [monthly, yearly] empty slots gives "unregistered" rows and a register button (subsumes the one-off
// create-products script); after a price change, row-by-row "sync price" aligns the channel catalog price.
// The price source of truth is in DB (plan limits): row state compares against the joined plan price, not an inline snapshot.

export interface CatalogMappingRow {
  channel: string;
  plan_code: string;
  interval: string;
  channel_product_id: string;
  synced_price_cents: number;
  plan_price_cents: number;
  synced_at: string;
}

export interface CatalogPlan {
  code: string;
  name: string;
  currency: string;
  monthly_cents: number;
  yearly_cents: number;
}

export interface BillingCatalogEnvelope {
  rows: CatalogMappingRow[];
  plans: CatalogPlan[];
}

export const BILLING_CATALOG_QUERY_KEY = ['admin', 'billing-catalog'] as const;

const INTERVALS = ['monthly', 'yearly'] as const;

// Period -> i18n key (resolved via t() at render/toast time; unknown periods echo as-is)
const INTERVAL_LABEL: Record<string, string> = {
  monthly: 'admin.catalogMapping.intervalMonthly',
  yearly: 'admin.catalogMapping.intervalYearly',
};

interface MappingRow {
  channel: string;
  planCode: string;
  planName: string;
  currency: string;
  interval: string;
  registered: CatalogMappingRow | null;
  /** Current plan list price (computed by joining plans; orphan rows fall back to inline plan_price_cents) */
  expectedCents: number;
}

function buildMappings(
  channels: BillingChannelsEnvelope['channels'],
  rows: CatalogMappingRow[],
  plans: CatalogPlan[],
): MappingRow[] {
  const out: MappingRow[] = [];
  const covered = new Set<string>();
  const comboKey = (c: string, p: string, i: string) => `${c}\u0000${p}\u0000${i}`;

  const catalogChannels = [...channels]
    .filter((c) => c.capabilities.catalog_based)
    .sort(
      (a, b) =>
        a.capabilities.display_order - b.capabilities.display_order ||
        a.name.localeCompare(b.name),
    );

  for (const ch of catalogChannels) {
    for (const plan of plans) {
      for (const interval of INTERVALS) {
        covered.add(comboKey(ch.name, plan.code, interval));
        const registered =
          rows.find(
            (r) =>
              r.channel === ch.name &&
              r.plan_code === plan.code &&
              r.interval === interval,
          ) ?? null;
        out.push({
          channel: ch.name,
          planCode: plan.code,
          planName: plan.name,
          currency: plan.currency,
          interval,
          registered,
          expectedCents:
            interval === 'monthly' ? plan.monthly_cents : plan.yearly_cents,
        });
      }
    }
  }

  // Orphan row: stock mapping whose plan was removed or whose channel is non-catalog; show as-is (price falls back to inline snapshot)
  for (const r of rows) {
    if (covered.has(comboKey(r.channel, r.plan_code, r.interval))) continue;
    covered.add(comboKey(r.channel, r.plan_code, r.interval));
    out.push({
      channel: r.channel,
      planCode: r.plan_code,
      planName: r.plan_code,
      currency: '',
      interval: r.interval,
      registered: r,
      expectedCents: r.plan_price_cents,
    });
  }

  return out;
}

export function CatalogMapping() {
  const api = useApi();
  const qc = useQueryClient();
  const t = useT();

  function intervalLabel(interval: string): string {
    const key = INTERVAL_LABEL[interval];
    return key ? t(key) : interval;
  }

  // Same key and source as BillingChannelsSection (shared react-query cache), read-only reuse
  const channelsQ = useQuery({
    queryKey: BILLING_CHANNELS_QUERY_KEY,
    queryFn: () =>
      api.get<BillingChannelsEnvelope>('/api/admin/billing/channels'),
  });
  const catalogQ = useQuery({
    queryKey: BILLING_CATALOG_QUERY_KEY,
    queryFn: () => api.get<BillingCatalogEnvelope>('/api/admin/billing/catalog'),
  });

  // Row-level in-flight tracking: in react-query v5, when the same useMutation instance mutates concurrently
  // isPending/variables reflect only the last call, and registerM/syncM are two instances
  // of which the old code checked only one -- concurrent registration of multiple rows / registration+sync in flight misjudged the other rows. Now a self-recorded set keyed by row
  // (channel:plan:interval, same format as DataTable rowKey): onMutate adds,
  // onSettled removes; row A in flight disables only row A, row B is independent, both mutations checked together.
  const [pendingRows, setPendingRows] = useState<Set<string>>(() => new Set());

  interface MappingVars {
    channel: string;
    plan_code: string;
    interval: string;
  }

  const mappingRowKey = (v: MappingVars) =>
    `${v.channel}:${v.plan_code}:${v.interval}`;

  const trackRow = (v: MappingVars) =>
    setPendingRows((prev) => {
      if (prev.has(mappingRowKey(v))) return prev;
      const next = new Set(prev);
      next.add(mappingRowKey(v));
      return next;
    });

  const untrackRow = (v: MappingVars) =>
    setPendingRows((prev) => {
      if (!prev.has(mappingRowKey(v))) return prev;
      const next = new Set(prev);
      next.delete(mappingRowKey(v));
      return next;
    });

  const registerM = useMutation({
    mutationFn: (v: MappingVars) =>
      api.post<{ channel_product_id: string }>(
        `/api/admin/billing/channels/${encodeURIComponent(v.channel)}/register-product`,
        { plan_code: v.plan_code, interval: v.interval },
      ),
    onMutate: (v) => trackRow(v),
    onSettled: (_d, _e, v) => untrackRow(v),
    onSuccess: (_d, v) => {
      toast.success(
        t('admin.catalogMapping.registered', {
          channel: v.channel,
          plan: v.plan_code,
          interval: intervalLabel(v.interval),
        }),
      );
      void qc.invalidateQueries({ queryKey: BILLING_CATALOG_QUERY_KEY });
    },
    onError: (e) =>
      toast.error(adminError(e, t('admin.catalogMapping.registerFailed'))),
  });

  const syncM = useMutation({
    mutationFn: (v: MappingVars) =>
      api.post<{ synced_price_cents: number }>(
        `/api/admin/billing/channels/${encodeURIComponent(v.channel)}/sync-price`,
        { plan_code: v.plan_code, interval: v.interval },
      ),
    onMutate: (v) => trackRow(v),
    onSettled: (_d, _e, v) => untrackRow(v),
    onSuccess: (_d, v) => {
      toast.success(
        t('admin.catalogMapping.priceSynced', {
          channel: v.channel,
          plan: v.plan_code,
          interval: intervalLabel(v.interval),
        }),
      );
      void qc.invalidateQueries({ queryKey: BILLING_CATALOG_QUERY_KEY });
    },
    onError: (e) =>
      toast.error(adminError(e, t('admin.catalogMapping.priceSyncFailed'))),
  });

  // No catalog-based channel registered -> hide the whole card (BC-6: only catalog_based channels have product mapping);
  // loading/failure also renders nothing (channel-region errors are shown above in the "Payment channels" region)
  const hasCatalogChannel = (channelsQ.data?.channels ?? []).some(
    (c) => c.capabilities.catalog_based,
  );
  if (!hasCatalogChannel) return null;

  const rows = buildMappings(
    channelsQ.data?.channels ?? [],
    catalogQ.data?.rows ?? [],
    catalogQ.data?.plans ?? [],
  );

  const pendingCombo = (row: MappingRow): boolean =>
    pendingRows.has(`${row.channel}:${row.planCode}:${row.interval}`);

  const columns: Column<MappingRow>[] = [
    {
      key: 'channel',
      header: t('admin.catalogMapping.colChannel'),
      className: 'w-24',
      render: (r) => <span className="text-muted-foreground">{r.channel}</span>,
    },
    {
      key: 'plan',
      header: t('admin.catalogMapping.colPlan'),
      render: (r) => (
        <div className="min-w-0 max-w-[12rem]">
          <p className="truncate">{r.planName}</p>
          <p className="truncate font-mono text-xs text-muted-foreground">
            {r.planCode}
          </p>
        </div>
      ),
    },
    {
      key: 'interval',
      header: t('admin.catalogMapping.colInterval'),
      className: 'w-16',
      render: (r) => intervalLabel(r.interval),
    },
    {
      key: 'product',
      header: t('admin.catalogMapping.colProductId'),
      render: (r) =>
        r.registered ? (
          <span className="font-mono text-xs break-all text-muted-foreground">
            {r.registered.channel_product_id}
          </span>
        ) : (
          <span className="text-muted-foreground">—</span>
        ),
    },
    {
      key: 'price',
      header: t('admin.catalogMapping.colSyncedPrice'),
      className: 'w-40',
      render: (r) => {
        if (!r.registered)
          return <span className="text-muted-foreground">—</span>;
        // Currency-aware formatCents (zero-decimal currencies like JPY are not divided by 100); orphan rows cannot join a plan,
        // currency unknown, conservatively fall back to CNY with two decimals (old behavior)
        const currency = r.currency || 'CNY';
        const synced = formatCents(r.registered.synced_price_cents, currency);
        if (r.registered.synced_price_cents === r.expectedCents)
          return (
            <span className="whitespace-nowrap tabular-nums">{synced}</span>
          );
        return (
          <span className="whitespace-nowrap tabular-nums">
            {synced}
            <span className="text-muted-foreground">
              {' '}
              {t('admin.catalogMapping.target', {
                price: formatCents(r.expectedCents, currency),
              })}
            </span>
          </span>
        );
      },
    },
    {
      key: 'status',
      header: t('admin.catalogMapping.colStatus'),
      className: 'w-28',
      render: (r) => {
        if (!r.registered)
          return (
            <StatusBadge
              label={t('admin.catalogMapping.statusNotRegistered')}
              tone="neutral"
            />
          );
        return r.registered.synced_price_cents === r.expectedCents ? (
          <StatusBadge
            label={t('admin.catalogMapping.statusSynced')}
            tone="positive"
          />
        ) : (
          <StatusBadge
            label={t('admin.catalogMapping.statusPendingSync')}
            tone="warning"
          />
        );
      },
    },
    {
      key: 'actions',
      header: t('admin.catalogMapping.colAction'),
      className: 'w-28',
      render: (r) => {
        const pending = pendingCombo(r);
        const args = {
          channel: r.channel,
          plan_code: r.planCode,
          interval: r.interval,
        };
        return r.registered ? (
          <Button
            variant="outline"
            size="sm"
            disabled={pending}
            onClick={() => syncM.mutate(args)}
          >
            {pending
              ? t('admin.catalogMapping.btnSyncing')
              : t('admin.catalogMapping.btnSyncPrice')}
          </Button>
        ) : (
          <Button
            variant="outline"
            size="sm"
            disabled={pending}
            onClick={() => registerM.mutate(args)}
          >
            {pending
              ? t('admin.catalogMapping.btnRegistering')
              : t('admin.catalogMapping.btnRegister')}
          </Button>
        );
      },
    },
  ];

  return (
    <section className="mt-10">
      <h2 className="text-base font-semibold">
        {t('admin.catalogMapping.title')}
      </h2>
      <p className="mt-1 mb-4 text-sm text-muted-foreground">
        {t('admin.catalogMapping.description')}
      </p>
      {catalogQ.isError ? (
        <PageError
          message={adminError(
            catalogQ.error,
            t('admin.catalogMapping.loadFailed'),
          )}
          onRetry={() => void catalogQ.refetch()}
        />
      ) : catalogQ.isPending ? (
        <PageLoading label={t('admin.catalogMapping.loading')} />
      ) : (catalogQ.data?.plans ?? []).length === 0 ? (
        <PageEmpty
          label={t('admin.catalogMapping.emptyLabel')}
          hint={t('admin.catalogMapping.emptyHint')}
        />
      ) : (
        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(r) => `${r.channel}:${r.planCode}:${r.interval}`}
        />
      )}
    </section>
  );
}
