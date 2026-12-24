
import { useQuery } from '@tanstack/react-query';
import { useApi } from '@ploykit/hooks';
import { PageError, PageLoading } from '../../components/Page';
import { StatusBadge } from '../../components/StatusBadge';
import { Badge } from '../../components/ui/badge';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '../../components/ui/card';
import type { StatusTone } from '../../lib/utils';
import { useT } from '../../i18n';
import { adminError } from './shared';

/**
 * AdminComplianceCard -- admin-side compliance reconciliation card, P0 lite
 * (docs/plan-legal-compliance-framework-2026-10-25.md §6 LC-9 / §8).
 *
 * Self-contained component: uses its own useQuery to fetch `GET /api/admin/legal/compliance` (envelope
 * contract in the types below; backend integrators implement to it), following the NavVisibilityCard
 * precedent and mounted in the product AdminShell / AdminSettingsPage children slot -- not inside
 * framework pages.
 *
 * Renders two blocks:
 * - **Missing-key red lights**: each unfilled legal_* key as key + description (turning F1's manual
 *   grep step into an admin red light);
 * - **Promise reconciliation list**: whether the export endpoint exists, whether the retention job runs,
 *   whether the cancel endpoint is direct channel or ops queue, whether refund policy is configured on
 *   the channel side -- ok/warn/manual tri-color status rows (manual = manual item, with detail text).
 *
 * P2 (full LC-9) adds acceptance coverage / DSAR counts / cancel queue counts; this card reserves no placeholders.
 */

/** Unfilled legal_* keys (key + description for admins) */
export interface AdminComplianceMissingKey {
  key: string;
  description: string;
}

/** Current legal entity config (resolved legal_* keys; empty string = unfilled, corresponding red light) */
export interface AdminComplianceLegalConfig {
  entity_name: string;
  jurisdiction: string;
  processor_name: string;
  billing_model: string;
}

export type AdminComplianceCheckStatus = 'ok' | 'warn' | 'manual';

/** Promise reconciliation row: manual = item the framework cannot judge automatically, with detail */
export interface AdminComplianceCheck {
  id: string;
  label: string;
  status: AdminComplianceCheckStatus;
  detail?: string;
}

/** GET /api/admin/legal/compliance response envelope (plan §8 + LC-9 lite) */
export interface AdminComplianceEnvelope {
  missing_keys: AdminComplianceMissingKey[];
  legal_config: AdminComplianceLegalConfig;
  checks: AdminComplianceCheck[];
}

export const ADMIN_LEGAL_COMPLIANCE_QUERY_KEY = ['admin', 'legal-compliance'] as const;

// Tri-color semantics: ok green / warn yellow / manual gray (manual item). The copy is a state word (i18n key,
// resolved by t() at render time); check.label is the "what is checked".
const CHECK_STATUS: Record<AdminComplianceCheckStatus, { tone: StatusTone; labelKey: string }> = {
  ok: { tone: 'positive', labelKey: 'admin.compliance.statusOk' },
  warn: { tone: 'warning', labelKey: 'admin.compliance.statusWarn' },
  manual: { tone: 'neutral', labelKey: 'admin.compliance.statusManual' },
};

function LegalFact({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex min-w-0 gap-2">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <span className="min-w-0 truncate font-medium">{value || '—'}</span>
    </div>
  );
}

export function AdminComplianceCard() {
  const api = useApi();
  const t = useT();

  const complianceQ = useQuery({
    queryKey: ADMIN_LEGAL_COMPLIANCE_QUERY_KEY,
    queryFn: () => api.get<AdminComplianceEnvelope>('/api/admin/legal/compliance'),
  });

  if (complianceQ.isPending) {
    return <PageLoading label={t('admin.compliance.loading')} />;
  }
  if (complianceQ.isError) {
    return (
      <PageError
        message={adminError(complianceQ.error, t('admin.compliance.loadFailed'))}
        onRetry={() => void complianceQ.refetch()}
      />
    );
  }

  const { missing_keys: missing, legal_config: legal, checks } = complianceQ.data;

  return (
    <Card>
      <CardHeader>
        <CardDescription>{t('admin.compliance.description')}</CardDescription>
        <CardTitle>{t('admin.compliance.title')}</CardTitle>
        <CardAction>
          {missing.length > 0 ? (
            <Badge variant="destructive">
              {t('admin.compliance.missingCount', { count: missing.length })}
            </Badge>
          ) : (
            <Badge variant="secondary">{t('admin.compliance.allSet')}</Badge>
          )}
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        {/* Current legal entity config (resolved legal_* keys): comparison context for the red-light list, empty values shown honestly -- */}
        <div className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-2">
          <LegalFact label={t('admin.compliance.factEntityName')} value={legal.entity_name} />
          <LegalFact label={t('admin.compliance.factJurisdiction')} value={legal.jurisdiction} />
          <LegalFact label={t('admin.compliance.factProcessor')} value={legal.processor_name} />
          <LegalFact label={t('admin.compliance.factBillingModel')} value={legal.billing_model} />
        </div>

        {/* Missing-key red lights: F1's manual grep step moved to the backend */}
        {missing.length > 0 && (
          <div>
            <p className="text-sm font-medium text-destructive">
              {t('admin.compliance.missingTitle')}
            </p>
            <ul className="mt-1.5 space-y-1.5">
              {missing.map((m) => (
                <li
                  key={m.key}
                  className="flex flex-wrap items-baseline gap-x-2 text-sm"
                >
                  <code className="rounded bg-destructive/10 px-1.5 py-0.5 font-mono text-xs text-destructive">
                    {m.key}
                  </code>
                  <span className="text-muted-foreground">{m.description}</span>
                </li>
              ))}
            </ul>
          </div>
        )}

        {/* Promise reconciliation list: ok green / warn yellow / manual gray */}
        {checks.length > 0 && (
          <div>
            <p className="text-sm font-medium">{t('admin.compliance.checksTitle')}</p>
            <ul className="mt-1.5 space-y-1.5">
              {checks.map((c) => {
                const s = CHECK_STATUS[c.status] ?? CHECK_STATUS.manual;
                return (
                  <li key={c.id} className="text-sm">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="min-w-0 flex-1">{c.label}</span>
                      <StatusBadge tone={s.tone} label={t(s.labelKey)} />
                    </div>
                    {c.detail && (
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        {c.detail}
                      </p>
                    )}
                  </li>
                );
              })}
            </ul>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
