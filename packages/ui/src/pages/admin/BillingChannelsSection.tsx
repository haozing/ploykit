
import { useEffect, useState } from 'react';
import { Copy } from 'lucide-react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FormField } from '../../components/FormField';
import {
  PageEmpty,
  PageError,
  PageLoading,
} from '../../components/Page';
import { StatusBadge } from '../../components/StatusBadge';
import { toast } from '../../components/toast';
import { Alert, AlertDescription } from '../../components/ui/alert';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
} from '../../components/ui/card';
import { Input } from '../../components/ui/input';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '../../components/ui/select';
import { Spinner } from '../../components/ui/spinner';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '../../components/ui/tooltip';
import { useApi } from '@ploykit/hooks';
import { t, useT } from '../../i18n';
import { adminError } from './shared';

// BC-6 admin payment channel self-service config (docs/plan-billing-channel-framework-2026-10-23.md):
// GET /api/admin/billing/channels gives one card per channel; ConfigSchema FieldSpec drives the form
// (framework UI can draw the form without knowing concrete channel fields; a fourth channel needs zero UI changes);
// PUT /api/admin/billing/channels/{name} saves, POST test-connection probes,
// one-click copy of the webhook URL to paste into the channel console. Mounted on PlansPage (no new sidebar nav item).

/** Secret field "is set" sentinel (BC-5): a configured secret returns "__SET__"; the real value is never sent back */
export const SECRET_SET = '__SET__';

export interface ChannelFieldOption {
  value: string;
  label: string;
}

export interface ChannelFieldSpec {
  key: string;
  label: string;
  type: 'text' | 'secret' | 'select';
  required: boolean;
  help: string;
  options: ChannelFieldOption[] | null;
}

export interface ChannelCapabilities {
  catalog_based: boolean;
  supports_cancel_url: boolean;
  display_order: number;
  currencies: string[];
}

export interface ChannelCard {
  name: string;
  configured: boolean;
  key_masked: string;
  webhook_configured: boolean;
  capabilities: ChannelCapabilities;
  schema: ChannelFieldSpec[];
  /** text=actual value; secret="__SET__" if set otherwise "" */
  values: Record<string, string>;
  config_source: 'db' | 'env' | '';
  /**
   * Keys of config fields currently supplied by process environment variables for this channel (optional from
   * backend; undefined means old behavior when the backend has not merged). The required empty-value exemption
   * and the mode badge both use this list as the source of truth.
   */
  env_provided?: string[];
}

export interface BillingChannelsEnvelope {
  channels: ChannelCard[];
}

export const BILLING_CHANNELS_QUERY_KEY = ['admin', 'billing-channels'] as const;

export function webhookUrl(origin: string, name: string): string {
  return `${origin}/webhooks/billing/${name}`;
}

// Same degradation strategy as AdminSettingsPage copyCallbackUrl: when the clipboard API is unavailable
// show the full address in a toast (no fallback select-and-copy). Non-React event handler -> module-level t().
function copyWebhookUrl(name: string, url: string) {
  if (typeof navigator.clipboard?.writeText === 'function') {
    void navigator.clipboard
      .writeText(url)
      .then(() => toast.success(t('admin.billingChannels.copied', { name })))
      .catch(() =>
        toast.error(t('admin.billingChannels.copyFailedFull', { url })),
      );
  } else {
    toast.info(t('admin.billingChannels.copyUnsupported', { url }));
  }
}

// Hydration rule (same as AdminSettingsPage smtp_pass): text/select use the actual value from values,
// secret always backfills as empty string ("__SET__" sentinel only drives the "configured" marker, never enters state)
function hydrateDraft(channel: ChannelCard): Record<string, string> {
  const draft: Record<string, string> = {};
  for (const spec of channel.schema) {
    draft[spec.key] = spec.type === 'secret' ? '' : channel.values[spec.key] ?? '';
  }
  return draft;
}

interface ChannelCardFormProps {
  channel: ChannelCard;
}

function ChannelCardForm({ channel }: ChannelCardFormProps) {
  const api = useApi();
  const qc = useQueryClient();
  const t = useT();

  const [draft, setDraft] = useState<Record<string, string>>(() =>
    hydrateDraft(channel),
  );
  const [formError, setFormError] = useState<string | null>(null);
  const [testMsg, setTestMsg] = useState<string | null>(null);

  // Invalidate and refetch after save; when the new channel arrives, reset the draft (same as PlansPage PlanCard)
  useEffect(() => {
    setDraft(hydrateDraft(channel));
    setFormError(null);
  }, [channel]);

  const setField = (key: string, value: string) =>
    setDraft((d) => ({ ...d, [key]: value }));

  // Submit body contract: fields contains all schema keys; blank secret = unchanged (empty string submitted as-is)
  const buildFields = (): {
    fields?: Record<string, string>;
    error?: string;
  } => {
    const fields: Record<string, string> = {};
    const missing: string[] = [];
    for (const spec of channel.schema) {
      const v = (draft[spec.key] ?? '').trim();
      // required validation: text/select mandatory; two empty-value exemptions --
      // a) secret left blank when already configured (__SET__) is valid (unchanged semantics);
      // b) the field is currently provided by an environment variable (in env_provided): blank = fall back to env value after save
      //    (when stripe is configured via STRIPE_SECRET_KEY, an admin supplying only the webhook secret is not blocked)
      if (
        spec.required &&
        v === '' &&
        !(spec.type === 'secret' && channel.values[spec.key] === SECRET_SET) &&
        !(channel.env_provided ?? []).includes(spec.key)
      ) {
        missing.push(spec.label);
      }
      fields[spec.key] = v;
    }
    if (missing.length > 0) {
      return {
        error: t('admin.billingChannels.missingRequired', {
          fields: missing.join(t('admin.shared.listSep')),
        }),
      };
    }
    return { fields };
  };

  const saveM = useMutation({
    mutationFn: (fields: Record<string, string>) =>
      // Response body is a {channel: card} envelope (same style as admin routes_billingops); the result
      // is unused -- annotate the type honestly, do not write a bare ChannelCard to mislead later consumers
      api.put<{ channel: ChannelCard }>(
        `/api/admin/billing/channels/${encodeURIComponent(channel.name)}`,
        { fields },
      ),
    onSuccess: () => {
      toast.success(t('admin.billingChannels.saved', { name: channel.name }));
      void qc.invalidateQueries({ queryKey: BILLING_CHANNELS_QUERY_KEY });
    },
    onError: (e) =>
      setFormError(
        adminError(e, t('admin.billingChannels.saveFailed', { name: channel.name })),
      ),
  });

  // Existing endpoint (same as OrdersPage payment channel card): success has no body, failure 4xx/5xx carries err
  const testConnM = useMutation({
    mutationFn: () =>
      api.post('/api/admin/billing/test-connection', {
        channel: channel.name,
      }),
    onSuccess: () => setTestMsg(t('admin.billingChannels.testOk')),
    onError: (e) =>
      setTestMsg(
        t('admin.billingChannels.testFailed', {
          msg: adminError(e, t('admin.billingChannels.unknownError')),
        }),
      ),
  });

  const submit = () => {
    setFormError(null);
    setTestMsg(null);
    const { fields, error } = buildFields();
    if (!fields) {
      setFormError(error ?? t('admin.shared.formInvalid'));
      return;
    }
    saveM.mutate(fields);
  };

  const url = webhookUrl(
    typeof window === 'undefined' ? '' : window.location.origin,
    channel.name,
  );
  const isTestMode = channel.values.mode === 'test';
  // mode is provided by environment variables (no value in DB): do not guess test/prod, just annotate the source;
  // when values.mode has a value keep the status quo (isTestMode reads the DB value directly)
  const modeFromEnv =
    !channel.values.mode && (channel.env_provided ?? []).includes('mode');

  return (
    <Card size="sm">
      <CardHeader>
        <CardTitle>{channel.name}</CardTitle>
        <CardAction>
          <div className="flex flex-wrap items-center justify-end gap-1.5">
            {channel.configured ? (
              <Badge>{t('admin.billingChannels.badgeConfigured')}</Badge>
            ) : (
              <Badge variant="outline" className="text-muted-foreground">
                {t('admin.billingChannels.badgeNotConfigured')}
              </Badge>
            )}
            {channel.config_source === 'db' && (
              <Badge variant="secondary">
                {t('admin.billingChannels.sourceDb')}
              </Badge>
            )}
            {channel.config_source === 'env' && (
              <Badge variant="outline">
                {t('admin.billingChannels.sourceEnv')}
              </Badge>
            )}
            {modeFromEnv && (
              <Badge variant="outline" className="text-muted-foreground">
                {t('admin.billingChannels.modeFromEnv')}
              </Badge>
            )}
            {channel.webhook_configured ? (
              <StatusBadge
                label={t('admin.billingChannels.webhookSigned')}
                tone="positive"
              />
            ) : (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <span
                      tabIndex={0}
                      className="inline-flex cursor-help"
                    />
                  }
                >
                  <StatusBadge
                    label={t('admin.billingChannels.webhookNotSigned')}
                    tone="warning"
                  />
                </TooltipTrigger>
                <TooltipContent>
                  {t('admin.billingChannels.webhookNotSignedTip')}
                </TooltipContent>
              </Tooltip>
            )}
          </div>
        </CardAction>
      </CardHeader>
      <CardContent className="space-y-4">
        {isTestMode && (
          <Alert role="status" variant="warning">
            <AlertDescription>
              {t('admin.billingChannels.testModeNotice')}
              {channel.name === 'waffo' && (
                <>
                  {' '}
                  {t('admin.billingChannels.testCards')}
                </>
              )}
            </AlertDescription>
          </Alert>
        )}

        <div>
          <p className="text-sm font-medium">
            {t('admin.billingChannels.webhookUrlTitle')}
          </p>
          <div className="mt-1.5 flex flex-wrap items-center gap-2">
            <code className="min-w-0 flex-1 rounded bg-muted px-2 py-1 font-mono text-xs break-all text-muted-foreground">
              {url}
            </code>
            <Tooltip>
              {/* Same TooltipTrigger render recipe as MembersPage's transfer button */}
              <TooltipTrigger
                render={
                  <Button
                    variant="outline"
                    size="sm"
                    aria-label={t('admin.billingChannels.copyWebhookAria', {
                      name: channel.name,
                    })}
                    onClick={() => copyWebhookUrl(channel.name, url)}
                  />
                }
              >
                <Copy size={12} aria-hidden="true" />
                {t('admin.billingChannels.copy')}
              </TooltipTrigger>
              <TooltipContent>
                {t('admin.billingChannels.copyWebhookAria', {
                  name: channel.name,
                })}
              </TooltipContent>
            </Tooltip>
          </div>
          <p className="mt-1 text-xs text-muted-foreground">
            {t('admin.billingChannels.pasteHint')}
          </p>
        </div>

        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          {channel.schema.length > 0 && (
            <div className="grid gap-4 sm:grid-cols-2">
              {channel.schema.map((spec) => {
                const fieldId = `ch-${channel.name}-${spec.key}`;
                const value = draft[spec.key] ?? '';
                // secret already set -> show "configured" next to the label (mask/sentinel never enters the input)
                const label =
                  spec.type === 'secret' &&
                  channel.values[spec.key] === SECRET_SET
                    ? t('admin.billingChannels.secretSetSuffix', {
                        label: spec.label,
                      })
                    : spec.label;
                const description =
                  spec.type === 'secret'
                    ? spec.help
                      ? t('admin.billingChannels.helpKeepEmpty', {
                          help: spec.help,
                        })
                      : t('admin.billingChannels.keepEmpty')
                    : spec.help || undefined;
                return (
                  <FormField
                    key={spec.key}
                    label={label}
                    description={description}
                    required={spec.required}
                    htmlFor={fieldId}
                  >
                    {spec.type === 'select' ? (
                      <Select
                        value={value}
                        onValueChange={(v) => setField(spec.key, v)}
                      >
                        <SelectTrigger
                          id={fieldId}
                          size="sm"
                          className="w-full"
                          aria-label={spec.label}
                        >
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent align="start">
                          {(spec.options ?? []).map((o) => (
                            <SelectItem key={o.value} value={o.value}>
                              {o.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    ) : (
                      <Input
                        id={fieldId}
                        type={spec.type === 'secret' ? 'password' : 'text'}
                        autoComplete={
                          spec.type === 'secret' ? 'new-password' : 'off'
                        }
                        placeholder={
                          spec.type === 'secret' ? '******' : undefined
                        }
                        value={value}
                        onChange={(e) => setField(spec.key, e.target.value)}
                      />
                    )}
                  </FormField>
                );
              })}
            </div>
          )}

          <div className="flex flex-wrap items-center gap-3">
            <Button type="submit" size="sm" disabled={saveM.isPending}>
              {saveM.isPending && <Spinner aria-hidden="true" />}
              {t('admin.shared.save')}
            </Button>
            <Tooltip>
              {/* Disabled buttons do not dispatch pointer events; the Tooltip Trigger needs a span wrapper */}
              <TooltipTrigger render={<span className="inline-flex" />}>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={!channel.configured || testConnM.isPending}
                  onClick={() => {
                    setTestMsg(null);
                    testConnM.mutate();
                  }}
                >
                  {testConnM.isPending
                    ? t('admin.billingChannels.testing')
                    : t('admin.billingChannels.testConn')}
                </Button>
              </TooltipTrigger>
              <TooltipContent>
                {!channel.configured
                  ? t('admin.billingChannels.testDisabledTip')
                  : t('admin.billingChannels.testReadonlyTip')}
              </TooltipContent>
            </Tooltip>
            {/* Test connection reads saved config: a newly pasted key in the form is unsaved, so testing uses the old value */}
            <span className="text-xs text-muted-foreground">
              {t('admin.billingChannels.testSavedHint')}
            </span>
          </div>

          {formError && (
            <Alert variant="destructive">
              <AlertDescription>{formError}</AlertDescription>
            </Alert>
          )}
          {testMsg && (
            <Alert role="status" className="bg-muted">
              <AlertDescription>{testMsg}</AlertDescription>
            </Alert>
          )}
        </form>
      </CardContent>
    </Card>
  );
}

export function BillingChannelsSection() {
  const api = useApi();
  const t = useT();

  const channelsQ = useQuery({
    queryKey: BILLING_CHANNELS_QUERY_KEY,
    queryFn: () =>
      api.get<BillingChannelsEnvelope>('/api/admin/billing/channels'),
  });

  const channels = [...(channelsQ.data?.channels ?? [])].sort(
    (a, b) =>
      a.capabilities.display_order - b.capabilities.display_order ||
      a.name.localeCompare(b.name),
  );

  return (
    <section className="mt-10">
      <h2 className="text-base font-semibold">
        {t('admin.billingChannels.title')}
      </h2>
      <p className="mt-1 mb-4 text-sm text-muted-foreground">
        {t('admin.billingChannels.description')}
      </p>
      {channelsQ.isError ? (
        <PageError
          message={adminError(channelsQ.error, t('admin.billingChannels.loadFailed'))}
          onRetry={() => void channelsQ.refetch()}
        />
      ) : channelsQ.isPending ? (
        <PageLoading label={t('admin.billingChannels.loading')} />
      ) : channels.length === 0 ? (
        <PageEmpty
          label={t('admin.billingChannels.emptyLabel')}
          hint={t('admin.billingChannels.emptyHint')}
        />
      ) : (
        <div className="space-y-3">
          {channels.map((ch) => (
            <ChannelCardForm key={ch.name} channel={ch} />
          ))}
        </div>
      )}
    </section>
  );
}
