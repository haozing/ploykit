
import { useEffect, useState, type ReactNode } from 'react';
import { Copy } from 'lucide-react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FormField } from '../../components/FormField';
import { PageError, PageHeader, PageLoading } from '../../components/Page';
import { toast } from '../../components/toast';
import { Alert, AlertDescription } from '../../components/ui/alert';
import { Badge } from '../../components/ui/badge';
import { Button } from '../../components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '../../components/ui/card';
import { Input } from '../../components/ui/input';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '../../components/ui/input-group';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '../../components/ui/select';
import { Switch } from '../../components/ui/switch';
import { Textarea } from '../../components/ui/textarea';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '../../components/ui/tooltip';
import { useApi } from '@ploykit/hooks';
import { SiteBanner } from '../../components/SiteBanner';
import { SITE_CONFIG_QUERY_KEY } from '@ploykit/hooks';
import { adminError } from './shared';
import { ReauthDialog } from '../../components/ReauthDialog';
import { useReauth } from '../../hooks/useReauth';
// i18n (plan B): components use useT(); module-level functions (parseRateLimit/copyCallbackUrl etc.
// non-React call sites) use same-named module-level t(), aligned with the Provider's setUiLang
import { t, useT } from '../../i18n';


interface OAuthProviderInfo {
  name: string;
  callback_url: string;
}

interface AdminSettingsEnvelope {
  
  items: Record<string, string>;
  
  effective: Record<string, string>;
  defaults: Record<string, string>;
  descriptions: Record<string, string>;
  /** Outbound email channel (UP-1): smtp | dev | "" */
  mail_mode: string;
  /** OAuth provider status (UP-6); missing field = backend not wired, hide the whole card */
  oauth?: OAuthProviderInfo[];
}


interface TestEmailResult {
  mode?: string;
  hint?: string;
  status?: string;
}


interface KeySaveResult {
  key: string;
  label: string;
  ok: boolean;
  err?: unknown;
}


const ERROR_TOAST_MS = 8_000;

// Full set of framework built-in keys (= backend settings.KeyOrder). This page renders a generic config card for
// keys in effective that are not in the built-in set (products register via settings.RegisterKeys); built-in keys
// each have a dedicated card or page and never go into the generic card. Sync this list when the backend adds/removes
// built-in keys (the BUILTIN list snapshot in AdminSettingsPage.test.tsx guards against drift).
export const BUILTIN_SETTING_KEYS = [
  'banner_text',
  'banner_kind',
  'maintenance_mode',
  'allow_signup',
  'allowed_domains',
  'rate_limit_per_user_per_min',
  'rate_limit_per_ip_per_min',
  'rate_limit_allowlist',
  'smtp_host',
  'smtp_port',
  'smtp_user',
  'smtp_pass',
  'smtp_from',
  'site_verification_meta',
  'shell_nav_hidden',
];

// Masked echo value (settings.MaskedValue): sensitive keys always read back like this; the input uses it to
// decide "configured + never refill".
const MASKED = '******';


function parseRateLimit(
  raw: string,
): { ok: true; v: string } | { ok: false; msg: string } {
  const s = raw.trim();
  if (s === '') {
    return { ok: false, msg: t('admin.settings.rlErrEmpty') };
  }
  const n = Number(s);
  if (!Number.isFinite(n) || !Number.isInteger(n) || n < 0 || n > 100000) {
    return { ok: false, msg: t('admin.settings.rlErrRange') };
  }
  return { ok: true, v: s };
}


// SMTP port: empty is valid (backend defaults to 587); non-empty must be an integer in 1..65535
function parseSmtpPort(
  raw: string,
): { ok: true; v: string } | { ok: false; msg: string } {
  const s = raw.trim();
  if (s === '') {
    return { ok: true, v: '' };
  }
  const n = Number(s);
  if (!Number.isFinite(n) || !Number.isInteger(n) || n < 1 || n > 65535) {
    return { ok: false, msg: t('admin.settings.smtpPortErrRange') };
  }
  return { ok: true, v: s };
}


async function putKeys(
  api: { put: (url: string, body: unknown) => Promise<unknown> },
  entries: { key: string; label: string; value: string }[],
): Promise<KeySaveResult[]> {
  const results: KeySaveResult[] = [];
  for (const e of entries) {
    try {
      await api.put(`/api/admin/settings/${e.key}`, { value: e.value });
      results.push({ key: e.key, label: e.label, ok: true });
    } catch (err) {
      results.push({ key: e.key, label: e.label, ok: false, err });
    }
  }
  return results;
}


// UP-6 sign-in methods card: copy callback URL (same degradation strategy as copying workspace ID in OverviewPage)
function copyCallbackUrl(name: string, url: string) {
  if (typeof navigator.clipboard?.writeText === 'function') {
    void navigator.clipboard
      .writeText(url)
      .then(() => toast.success(t('admin.settings.oauthCallbackCopied', { name })))
      .catch(() => toast.error(t('admin.settings.oauthCopyFailed', { url })));
  } else {
    toast.info(t('admin.settings.oauthCopyUnsupported', { url }));
  }
}

// shuijing field report (2026-10-25): the page had zero extension points —
// product cards had to be sibling nodes with their own data sources. Two
// seams now: `children` renders after every framework card (fully custom
// cards), and registered keys (settings.RegisterKeys on the backend) render
// as a generic card from the same list envelope — no product endpoints, no
// product page code.
export function AdminSettingsPage({
  children,
  signupEnabled = true,
}: {
  children?: ReactNode
  /** Password-only products have no self-service signup routes to gate. */
  signupEnabled?: boolean
}) {
  const t = useT();
  const api = useApi();
  const qc = useQueryClient();
  const reauth = useReauth();

  const settingsQ = useQuery({
    queryKey: ['admin', 'settings'],
    queryFn: () => api.get<AdminSettingsEnvelope>('/api/admin/settings'),
  });

  
  const [bannerText, setBannerText] = useState('');
  const [bannerKind, setBannerKind] = useState<'info' | 'warn'>('info');
  const [maintenance, setMaintenance] = useState(false);
  const [allowSignup, setAllowSignup] = useState(true);
  const [domains, setDomains] = useState('');
  
  const [rlPerUser, setRlPerUser] = useState('0');
  const [rlPerIP, setRlPerIP] = useState('30');
  const [rlAllowlist, setRlAllowlist] = useState('');
  const [rlError, setRlError] = useState<string | null>(null);
  const [smtpHost, setSmtpHost] = useState('');
  const [smtpPort, setSmtpPort] = useState('');
  const [smtpUser, setSmtpUser] = useState('');
  // UP-1 hydration rule: smtp_pass is never refilled (neither the real value nor the masked echo enters state),
  // state stays empty and placeholder shows the mask; saving blank = do not change the password
  const [smtpPass, setSmtpPass] = useState('');
  const [smtpFrom, setSmtpFrom] = useState('');
  const [smtpError, setSmtpError] = useState<string | null>(null);
  const [verifyMeta, setVerifyMeta] = useState('');
  const [hydrated, setHydrated] = useState(false);

  const eff = settingsQ.data?.effective;

  // Product-registered keys (settings.RegisterKeys): keys in effective outside the built-in set
  // and without a billing_channel. prefix. Masked keys (sensitive) keep state empty and never refill,
  // following the same hydration rule as smtp_pass.
  const extraKeys = Object.keys(settingsQ.data?.effective ?? {})
    .filter(
      (k) =>
        !BUILTIN_SETTING_KEYS.includes(k) &&
        !k.startsWith('billing_channel.'),
    )
    .sort();
  const [extraVals, setExtraVals] = useState<Record<string, string>>({});
  const [extraHydrated, setExtraHydrated] = useState(false);
  // dirty set (v2.7.2 fix, oauth backend design §2.3.1): submit only keys the user actually
  // edited. The old implementation PUT all non-sensitive registered keys at once -- hydrated values came from effective
  // (possibly env fallback values), so a single unrelated save froze env values into the table (D2 fork failure
  // mode); when env was unset it even wrote an empty-string row that permanently masked the fallback with no DELETE endpoint to clear it.
  // Non-sensitive key dirty+cleared = explicitly disabled (submit empty string); sensitive keys keep blank = unchanged.
  const [extraDirty, setExtraDirty] = useState<Record<string, boolean>>({});
  const extraDirtyCount = extraKeys.filter((k) => extraDirty[k]).length;
  useEffect(() => {
    if (!eff || extraHydrated) return;
    const next: Record<string, string> = {};
    for (const k of extraKeys) {
      if (eff[k] !== MASKED) next[k] = eff[k];
    }
    setExtraVals(next);
    setExtraHydrated(true);
    // extraKeys depends on eff's key set, fixed after one hydration
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [eff, extraHydrated]);

  useEffect(() => {
    if (!eff || hydrated) return;
    setBannerText(eff.banner_text ?? '');
    setBannerKind(eff.banner_kind === 'warn' ? 'warn' : 'info');
    setMaintenance(eff.maintenance_mode === '1');
    setAllowSignup(eff.allow_signup !== '0');
    setDomains(eff.allowed_domains ?? '');
    setRlPerUser(eff.rate_limit_per_user_per_min ?? '0');
    setRlPerIP(eff.rate_limit_per_ip_per_min ?? '30');
    setRlAllowlist(eff.rate_limit_allowlist ?? '');
    setSmtpHost(eff.smtp_host ?? '');
    setSmtpPort(eff.smtp_port ?? '');
    setSmtpUser(eff.smtp_user ?? '');
    setSmtpFrom(eff.smtp_from ?? '');
    setVerifyMeta(eff.site_verification_meta ?? '');
    setHydrated(true);
  }, [eff, hydrated]);

  const afterSave = () => {
    qc.invalidateQueries({ queryKey: ['admin', 'settings'] });
    
    qc.invalidateQueries({ queryKey: SITE_CONFIG_QUERY_KEY });
  };

  
  
  const rollbackToServer = async () => {
    // Refresh the cached values only. Wiping hydrated flags here used to
    // re-seed every form from the server, destroying the failed key's input
    // (and every other unsaved edit on the page) while leaving its dirty flag
    // set — a second save then PUT nothing and toasted success.
    await qc.invalidateQueries({ queryKey: ['admin', 'settings'] });
  };

  
  const reportKeySaves = (
    results: KeySaveResult[],
    successMsg: string,
    what: string,
    retry?: () => Promise<unknown>,
  ) => {
    const okCount = results.filter((r) => r.ok).length;
    const failed = results.filter((r) => !r.ok);
    afterSave(); 
    // Nothing was submitted (e.g. sensitive extra key left blank) — not a save.
    if (results.length === 0) return;
    // Step-up-guarded settings PUT (strong profile): rerun the same batch after
    // the dialog completes the password/MFA proof.
    if (failed.length > 0 && retry && reauth.requestReauth(failed[0].err, retry)) return;
    if (failed.length === 0) {
      toast.success(successMsg);
      return;
    }
    const failedLabel = failed.map((f) => f.label).join(t('admin.settings.labelSep'));
    const reason = adminError(failed[0].err, t('admin.settings.errSaveFailed'));
    if (okCount > 0) {
      toast.error(
        t('admin.settings.partialSaveToast', {
          what,
          ok: okCount,
          total: results.length,
          failed: failedLabel,
          reason,
        }),
        { duration: ERROR_TOAST_MS },
      );
    } else {
      toast.error(t('admin.settings.saveFailedToast', { what, failed: failedLabel, reason }), {
        duration: ERROR_TOAST_MS,
      });
    }
    void rollbackToServer(); 
  };

  
  const saveM = useMutation({
    mutationFn: (p: { key: string; value: string; label: string }) =>
      api.put(`/api/admin/settings/${p.key}`, { value: p.value }),
    onSuccess: (_r, p) => {
      toast.success(t('admin.settings.keySaved', { label: p.label }));
      afterSave();
    },
    onError: (e, p) => {
      if (reauth.requestReauth(e, () => saveM.mutateAsync(p))) return;
      toast.error(adminError(e, t('admin.settings.keySaveFailed', { label: p.label })), {
        duration: ERROR_TOAST_MS,
      });
      void rollbackToServer();
    },
  });


  const bannerM = useMutation<KeySaveResult[], Error, void>({
    mutationFn: () =>
      putKeys(api, [
        { key: 'banner_text', label: t('admin.settings.lblBannerText'), value: bannerText },
        { key: 'banner_kind', label: t('admin.settings.lblBannerKind'), value: bannerKind },
      ]),
    onSuccess: (results) =>
      reportKeySaves(results, t('admin.settings.bannerSaved'), t('admin.settings.whatBanner'), retryBanner),
  });


  const domainsM = useMutation({
    mutationFn: () =>
      api.put('/api/admin/settings/allowed_domains', { value: domains.trim() }),
    onSuccess: () => {
      toast.success(t('admin.settings.domainsSaved'));
      afterSave();
    },
    onError: (e) => {
      if (reauth.requestReauth(e, () => domainsM.mutateAsync())) return;
      toast.error(adminError(e, t('admin.settings.domainsSaveFailed')), {
        duration: ERROR_TOAST_MS,
      });
      void rollbackToServer();
    },
  });


  const rateLimitM = useMutation<KeySaveResult[], Error, void>({
    mutationFn: async () => {
      const perUser = parseRateLimit(rlPerUser);
      const perIP = parseRateLimit(rlPerIP);
      if (!perUser.ok) throw new Error(t('admin.settings.rlErrPerUser', { msg: perUser.msg }));
      if (!perIP.ok) throw new Error(t('admin.settings.rlErrPerIp', { msg: perIP.msg }));
      setRlError(null);
      return putKeys(api, [
        {
          key: 'rate_limit_per_user_per_min',
          label: t('admin.settings.lblRlPerUser'),
          value: perUser.v,
        },
        { key: 'rate_limit_per_ip_per_min', label: t('admin.settings.lblRlPerIp'), value: perIP.v },
        { key: 'rate_limit_allowlist', label: t('admin.settings.lblRlAllowlist'), value: rlAllowlist.trim() },
      ]);
    },
    onSuccess: (results) =>
      reportKeySaves(results, t('admin.settings.rlSaved'), t('admin.settings.whatRl'), retryRateLimit),
    onError: (e) => {
      if (reauth.requestReauth(e, retryRateLimit)) return;
      const msg = e instanceof Error ? e.message : t('admin.settings.rlSaveFailed');
      setRlError(msg);
      toast.error(msg, { duration: ERROR_TOAST_MS });
    },
  });


  // SMTP sending config (UP-1): five keys submitted together; when smtp_pass is blank (including untouched mask)
  // drop it from the submit list -- never persist empty values/masks
  const smtpM = useMutation<KeySaveResult[], Error, void>({
    mutationFn: async () => {
      const port = parseSmtpPort(smtpPort);
      if (!port.ok) throw new Error(t('admin.settings.smtpPortErr', { msg: port.msg }));
      setSmtpError(null);
      const entries: { key: string; label: string; value: string }[] = [
        { key: 'smtp_host', label: t('admin.settings.lblSmtpHost'), value: smtpHost.trim() },
        { key: 'smtp_port', label: t('admin.settings.lblSmtpPort'), value: port.v },
        { key: 'smtp_user', label: t('admin.settings.lblSmtpUser'), value: smtpUser.trim() },
        ...(smtpPass !== ''
          ? [{ key: 'smtp_pass', label: t('admin.settings.lblSmtpPass'), value: smtpPass }]
          : []),
        { key: 'smtp_from', label: t('admin.settings.lblSmtpFrom'), value: smtpFrom.trim() },
      ];
      return putKeys(api, entries);
    },
    onSuccess: (results) =>
      reportKeySaves(results, t('admin.settings.smtpSaved'), t('admin.settings.whatSmtp'), retrySmtp),
    onError: (e) => {
      if (reauth.requestReauth(e, retrySmtp)) return;
      const msg = e instanceof Error ? e.message : t('admin.settings.smtpSaveFailed');
      setSmtpError(msg);
      toast.error(msg, { duration: ERROR_TOAST_MS });
    },
  });


  // Webmaster verification (UP-2): submit as-is, backend normalizes to name|content storage (400 = validation rejection)
  const verifyM = useMutation({
    mutationFn: () =>
      api.put('/api/admin/settings/site_verification_meta', {
        value: verifyMeta.trim(),
      }),
    onSuccess: () => {
      toast.success(t('admin.settings.siteVerifySaved'));
      afterSave();
    },
    onError: (e) => {
      if (reauth.requestReauth(e, () => verifyM.mutateAsync())) return;
      toast.error(adminError(e, t('admin.settings.siteVerifySaveFailed')), {
        duration: ERROR_TOAST_MS,
      });
      void rollbackToServer();
    },
  });

  // Generic card for product-registered keys: one key per PUT; submit only dirty keys (see extraDirty comment).
  // Sensitive keys (read back masked) still have "blank = unchanged" on top of dirty -- never persist
  // masks/empty values; non-sensitive key dirty + empty string = explicitly disabled and must be submitted.
  const extraM = useMutation({
    mutationFn: async () => {
      const descriptions = settingsQ.data?.descriptions ?? {};
      const entries = extraKeys
        .filter((k) => {
          if (!extraDirty[k]) return false;
          if (eff?.[k] === MASKED) return (extraVals[k] ?? '') !== '';
          return true;
        })
        .map((k) => ({
          key: k,
          label: descriptions[k] || k,
          value: (extraVals[k] ?? '').trim(),
        }));
      return putKeys(api, entries);
    },
    onSuccess: (results) => {
      // Successful keys clear dirty (failed keys stay, fix and save again); after submitting a sensitive key
      // clear the plaintext in state -- reads always return a mask, and state returns to empty to avoid lingering in memory.
      const okKeys = new Set(results.filter((r) => r.ok).map((r) => r.key));
      setExtraDirty((prev) => {
        const next = { ...prev };
        for (const k of okKeys) delete next[k];
        return next;
      });
      setExtraVals((prev) => {
        const next = { ...prev };
        for (const k of okKeys) {
          if (eff?.[k] === MASKED) next[k] = '';
        }
        return next;
      });
      reportKeySaves(results, t('admin.settings.extraSaved'), t('admin.settings.lblExtra'), retryExtra);
    },
    onError: (e) => {
      if (reauth.requestReauth(e, retryExtra)) return;
      toast.error(adminError(e, t('admin.settings.extraSaveFailed')), {
        duration: ERROR_TOAST_MS,
      });
      void rollbackToServer();
    },
  });

  function retryBanner(): Promise<unknown> { return bannerM.mutateAsync(); }
  function retryRateLimit(): Promise<unknown> { return rateLimitM.mutateAsync(); }
  function retrySmtp(): Promise<unknown> { return smtpM.mutateAsync(); }
  function retryExtra(): Promise<unknown> { return extraM.mutateAsync(); }

  const [testTo, setTestTo] = useState('');
  const [testMsg, setTestMsg] = useState<string | null>(null);
  const testEmailM = useMutation({
    mutationFn: () =>
      api.post<TestEmailResult>('/api/admin/settings/test-email', {
        to: testTo.trim(),
      }),
    onSuccess: (r) => {
      setTestMsg(
        r?.mode === 'dev'
          ? t('admin.settings.devChannelToast', {
              // The backend hint is a hard-coded Chinese string; use the
              // localized default unless the server returns an English hint.
              hint:
                r.hint && !/[\u4e00-\u9fff]/.test(r.hint)
                  ? r.hint
                  : t('admin.settings.devChannelHintDefault'),
            })
          : t('admin.settings.testEmailSent'),
      );
    },
    onError: (e) =>
      setTestMsg(t('admin.settings.testEmailFailed', { reason: adminError(e, t('admin.settings.unknownError')) })),
  });

  if (settingsQ.isPending) {
    return <PageLoading label={t('admin.settings.loading')} />;
  }
  if (settingsQ.isError) {
    return (
      <PageError
        message={adminError(settingsQ.error, t('admin.settings.loadFailed'))}
        onRetry={() => void settingsQ.refetch()}
      />
    );
  }
  const mailMode = settingsQ.data?.mail_mode ?? '';
  const oauth = settingsQ.data?.oauth;

  return (
    <div className="space-y-6">
      <PageHeader title={t('admin.settings.pageTitle')} />

      {/* (1) Site announcement */}
      <Card>
        <CardHeader>
          <CardDescription>{t('admin.settings.bannerCardDesc')}</CardDescription>
          <CardTitle>{t('admin.settings.bannerCardTitle')}</CardTitle>
          <CardAction>
            <Badge variant={bannerText.trim() ? 'secondary' : 'outline'}>
              {bannerText.trim() ? t('admin.settings.badgeShowing') : t('admin.settings.badgeHidden')}
            </Badge>
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-4">
          {/* Live preview: same component/same props as the product shell top bar */}
          <div className="rounded-lg border border-dashed">
            <SiteBanner text={bannerText} kind={bannerKind} />
          </div>
          <FormField label={t('admin.settings.lblBannerText')} htmlFor="banner-text">
            {/* stock Textarea: min-h-16/w-full come from the component tokens,
              * so FormField's injected aria-invalid variant works */}
            <Textarea
              id="banner-text"
              placeholder={t('admin.settings.bannerTextPh')}
              maxLength={500}
              value={bannerText}
              onChange={(e) => setBannerText(e.target.value)}
            />
          </FormField>
          <FormField label={t('admin.settings.lblStyle')} htmlFor="banner-kind">
            <Select
              value={bannerKind}
              onValueChange={(v) =>
                setBannerKind(v === 'warn' ? 'warn' : 'info')
              }
            >
              <SelectTrigger
                id="banner-kind"
                size="sm"
                aria-label={t('admin.settings.lblBannerKind')}
                className="w-40"
              >
                <SelectValue>
                  {bannerKind === 'warn'
                    ? t('admin.settings.kindWarn')
                    : t('admin.settings.kindInfo')}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="info">{t('admin.settings.kindInfo')}</SelectItem>
                <SelectItem value="warn">{t('admin.settings.kindWarn')}</SelectItem>
              </SelectContent>
            </Select>
          </FormField>
          <div>
            <Button
              size="sm"
              disabled={bannerM.isPending || !hydrated}
              onClick={() => bannerM.mutate()}
            >
              {bannerM.isPending ? t('admin.settings.saving') : t('admin.settings.saveBanner')}
            </Button>
          </div>
        </CardContent>
      </Card>

      {/* (2) Maintenance mode (B-settings-7: add status badge, matching announcement/registration/rate-limit card shapes) */}
      <Card>
        <CardHeader>
          <CardDescription>{t('admin.settings.lblMaintenance')}</CardDescription>
          <CardTitle>{t('admin.settings.maintenanceCardTitle')}</CardTitle>
          <CardAction>
            <div className="flex items-center gap-2">
              <Badge variant={maintenance ? 'destructive' : 'outline'}>
                {maintenance
                  ? t('admin.settings.badgeMaintOn')
                  : t('admin.settings.badgeRunning')}
              </Badge>
              <Switch
                checked={maintenance}
                onCheckedChange={(v) => {

                  if (saveM.isPending) return;
                  setMaintenance(v);
                  saveM.mutate({
                    key: 'maintenance_mode',
                    value: v ? '1' : '0',
                    label: t('admin.settings.lblMaintenance'),
                  });
                }}
                aria-label={t('admin.settings.maintenanceSwitchAria')}
              />
            </div>
          </CardAction>
        </CardHeader>
        <CardContent>
          <p className="text-sm text-muted-foreground">{t('admin.settings.maintenanceHint')}</p>
        </CardContent>
      </Card>

      {/* (3) Registration controls */}
      {signupEnabled ? (
      <Card>
        <CardHeader>
          <CardDescription>{t('admin.settings.signupCardDesc')}</CardDescription>
          <CardTitle>{t('admin.settings.signupCardTitle')}</CardTitle>
          <CardAction>
            <Switch
              checked={allowSignup}
              onCheckedChange={(v) => {

                if (saveM.isPending) return;
                setAllowSignup(v);
                saveM.mutate({
                  key: 'allow_signup',
                  value: v ? '1' : '0',
                  label: t('admin.settings.lblSignup'),
                });
              }}
              aria-label={t('admin.settings.signupSwitchAria')}
            />
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-4">
          <p className="text-sm text-muted-foreground">
            {t('admin.settings.signupHint')}
          </p>
          <div className="flex items-center gap-2 text-sm">
            <Badge variant={allowSignup ? 'secondary' : 'destructive'}>
              {allowSignup
                ? t('admin.settings.badgeOpenSignup')
                : t('admin.settings.badgeInviteOnly')}
            </Badge>
          </div>
          <FormField
            label={t('admin.settings.lblDomains')}
            htmlFor="allowed-domains"
          >
            <Input
              id="allowed-domains"
              placeholder={t('admin.settings.domainsPh')}
              value={domains}
              onChange={(e) => setDomains(e.target.value)}
            />
          </FormField>
          <div>
            <Button
              size="sm"
              variant="outline"
              disabled={domainsM.isPending || !hydrated}
              onClick={() => domainsM.mutate()}
            >
              {domainsM.isPending ? t('admin.settings.saving') : t('admin.settings.saveDomains')}
            </Button>
          </div>
        </CardContent>
      </Card>
      ) : null}

      <Card>
        <CardHeader>
          <CardDescription>{t('admin.settings.rlCardDesc')}</CardDescription>
          <CardTitle>{t('admin.settings.rlCardTitle')}</CardTitle>
          <CardAction>
            <Badge
              variant={
                rlPerUser !== '0' || rlPerIP !== '0' ? 'secondary' : 'outline'
              }
            >
              {rlPerUser !== '0' || rlPerIP !== '0'
                ? t('admin.settings.badgeEnabled')
                : t('admin.settings.badgeDefaults')}
            </Badge>
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-4">
          <p className="text-sm text-muted-foreground">
            {t('admin.settings.rlHint')}
          </p>
          <div className="grid max-w-3xl gap-4 sm:grid-cols-2">
            {/* B-settings-10: text + inputMode (type=number silently empties garbage characters,
              * which would be stored as blank -> 0 = rate limiting off); empty/invalid values rejected with inline error before save */}
            <FormField
              label={t('admin.settings.lblRlPerUserField')}
              htmlFor="rl-per-user"
              error={
                rlError?.startsWith(t('admin.settings.lblRlPerUser')) ? rlError : undefined
              }
            >
              <Input
                id="rl-per-user"
                type="text"
                inputMode="numeric"
                placeholder={t('admin.settings.rlPerUserPh')}
                value={rlPerUser}
                onChange={(e) => {
                  setRlPerUser(e.target.value);
                  if (rlError?.startsWith(t('admin.settings.lblRlPerUser'))) setRlError(null);
                }}
                aria-invalid={rlError?.startsWith(t('admin.settings.lblRlPerUser')) ? true : undefined}
              />
            </FormField>
            <FormField
              label={t('admin.settings.lblRlPerIpField')}
              htmlFor="rl-per-ip"
              error={rlError?.startsWith(t('admin.settings.lblRlPerIp')) ? rlError : undefined}
            >
              <Input
                id="rl-per-ip"
                type="text"
                inputMode="numeric"
                placeholder={t('admin.settings.rlPerIpPh')}
                value={rlPerIP}
                onChange={(e) => {
                  setRlPerIP(e.target.value);
                  if (rlError?.startsWith(t('admin.settings.lblRlPerIp'))) setRlError(null);
                }}
                aria-invalid={rlError?.startsWith(t('admin.settings.lblRlPerIp')) ? true : undefined}
              />
            </FormField>
          </div>
          <FormField
            label={t('admin.settings.lblRlAllowlistField')}
            htmlFor="rl-allowlist"
          >
            <Input
              id="rl-allowlist"
              className="font-mono"
              placeholder={t('admin.settings.rlAllowlistPh')}
              value={rlAllowlist}
              onChange={(e) => setRlAllowlist(e.target.value)}
            />
          </FormField>
          <div>
            <Button
              size="sm"
              variant="outline"
              disabled={rateLimitM.isPending || !hydrated}
              onClick={() => rateLimitM.mutate()}
            >
              {rateLimitM.isPending ? t('admin.settings.saving') : t('admin.settings.saveRl')}
            </Button>
          </div>
        </CardContent>
      </Card>

      {/* SMTP sending config (UP-1): mirrors the rate-limit card; smtp_pass mask is not refilled and blank skips submission */}
      <Card>
        <CardHeader>
          <CardDescription>{t('admin.settings.smtpCardDesc')}</CardDescription>
          <CardTitle>{t('admin.settings.smtpCardTitle')}</CardTitle>
          <CardAction>
            <Badge variant={mailMode === 'smtp' ? 'secondary' : 'outline'}>
              {mailMode === 'smtp'
                ? t('admin.settings.badgeSmtpDirect')
                : mailMode === 'dev'
                  ? t('admin.settings.badgeDevChannel')
                  : t('admin.settings.badgeMailNone')}
            </Badge>
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-4">
          <p className="text-sm text-muted-foreground">
            {t('admin.settings.smtpHint')}
          </p>
          <div className="grid max-w-3xl gap-4 sm:grid-cols-2">
            <FormField label={t('admin.settings.lblSmtpHostField')} htmlFor="smtp-host">
              <Input
                id="smtp-host"
                placeholder={t('admin.settings.smtpHostPh')}
                value={smtpHost}
                onChange={(e) => setSmtpHost(e.target.value)}
              />
            </FormField>
            <FormField
              label={t('admin.settings.lblSmtpPortField')}
              htmlFor="smtp-port"
              error={smtpError?.startsWith(t('admin.settings.lblSmtpPort')) ? smtpError : undefined}
            >
              {/* Same treatment as the rate-limit card: text + inputMode (type=number silently empties garbage characters);
                * invalid ports rejected with inline error before save */}
              <Input
                id="smtp-port"
                type="text"
                inputMode="numeric"
                placeholder={t('admin.settings.smtpPortPh')}
                value={smtpPort}
                onChange={(e) => {
                  setSmtpPort(e.target.value);
                  if (smtpError?.startsWith(t('admin.settings.lblSmtpPort'))) setSmtpError(null);
                }}
                aria-invalid={
                  smtpError?.startsWith(t('admin.settings.lblSmtpPort')) ? true : undefined
                }
              />
            </FormField>
            <FormField label={t('admin.settings.lblSmtpUser')} htmlFor="smtp-user">
              <Input
                id="smtp-user"
                className="font-mono"
                placeholder={t('admin.settings.smtpEmailPh')}
                value={smtpUser}
                onChange={(e) => setSmtpUser(e.target.value)}
              />
            </FormField>
            <FormField label={t('admin.settings.lblSmtpPassField')} htmlFor="smtp-pass">
              <Input
                id="smtp-pass"
                type="password"
                placeholder="******"
                autoComplete="new-password"
                value={smtpPass}
                onChange={(e) => setSmtpPass(e.target.value)}
              />
            </FormField>
            <FormField label={t('admin.settings.lblSmtpFrom')} htmlFor="smtp-from">
              <Input
                id="smtp-from"
                type="email"
                placeholder={t('admin.settings.smtpEmailPh')}
                value={smtpFrom}
                onChange={(e) => setSmtpFrom(e.target.value)}
              />
            </FormField>
          </div>
          <div>
            <Button
              size="sm"
              variant="outline"
              disabled={smtpM.isPending || !hydrated}
              onClick={() => smtpM.mutate()}
            >
              {smtpM.isPending ? t('admin.settings.saving') : t('admin.settings.saveSmtp')}
            </Button>
          </div>
        </CardContent>
      </Card>

      {/* (5) Test email (P2-14: remove product references -- framework copy does not name example wiring) */}
      <Card>
        <CardHeader>
          <CardDescription>{t('admin.settings.testCardDesc')}</CardDescription>
          <CardTitle>{t('admin.settings.testCardTitle')}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4">
          {/* Same structure as SecuritySettingsPage PasswordField: FormField provides the visible
            * label, id is placed manually on InputGroupInput -- label htmlFor association is not broken by
            * the wrapper; here there is no error/description/required, so FormField triggers no
            * cloneElement injection and aria attributes are unaffected by the wrapper */}
          <FormField label={t('admin.settings.lblTestTo')} htmlFor="test-email-to">
            <InputGroup className="max-w-md">
              <InputGroupInput
                id="test-email-to"
                type="email"
                placeholder={t('admin.settings.testToPh')}
                value={testTo}
                onChange={(e) => setTestTo(e.target.value)}
              />
              <InputGroupAddon align="inline-end">
                <InputGroupButton
                  disabled={testEmailM.isPending || !testTo.trim()}
                  onClick={() => {
                    setTestMsg(null);
                    testEmailM.mutate();
                  }}
                >
                  {testEmailM.isPending ? t('admin.settings.sending') : t('admin.settings.send')}
                </InputGroupButton>
              </InputGroupAddon>
            </InputGroup>
          </FormField>
          {testMsg && (
            // role="status" overrides Alert's default role="alert" (alert.tsx spreads {...props}
            // afterwards): send results are status receipts, not alerts
            <Alert role="status" className="bg-muted">
              <AlertDescription>{testMsg}</AlertDescription>
            </Alert>
          )}
        </CardContent>
      </Card>

      {/* Webmaster verification (UP-2): paste the full meta tag or a name|content pair; backend normalizes storage.
        * Injection is done by site-side middleware; HTML fragments entered by users are never echoed back */}
      <Card>
        <CardHeader>
          <CardDescription>{t('admin.settings.verifyCardDesc')}</CardDescription>
          <CardTitle>{t('admin.settings.verifyCardTitle')}</CardTitle>
          <CardAction>
            <Badge variant={verifyMeta.trim() ? 'secondary' : 'outline'}>
              {verifyMeta.trim()
                ? t('admin.settings.badgeInjected')
                : t('admin.settings.badgeNotConfigured')}
            </Badge>
          </CardAction>
        </CardHeader>
        <CardContent className="space-y-4">
          <p className="text-sm text-muted-foreground">
            {t('admin.settings.verifyHint')}
          </p>
          <FormField
            label={t('admin.settings.lblVerifyMeta')}
            htmlFor="site-verification-meta"
          >
            <Textarea
              id="site-verification-meta"
              placeholder={t('admin.settings.verifyMetaPh')}
              value={verifyMeta}
              onChange={(e) => setVerifyMeta(e.target.value)}
            />
          </FormField>
          <div>
            <Button
              size="sm"
              variant="outline"
              disabled={verifyM.isPending || !hydrated}
              onClick={() => verifyM.mutate()}
            >
              {verifyM.isPending ? t('admin.settings.saving') : t('admin.settings.saveVerify')}
            </Button>
          </div>
        </CardContent>
      </Card>

      {/* Sign-in methods (UP-6): read-only status card; envelope without oauth field = backend not wired, hide the whole card */}
      {oauth && (
        <Card>
          <CardHeader>
            <CardDescription>{t('admin.settings.oauthCardDesc')}</CardDescription>
            <CardTitle>{t('admin.settings.oauthCardTitle')}</CardTitle>
            <CardAction>
              <Badge variant={oauth.length > 0 ? 'secondary' : 'outline'}>
                {oauth.length > 0
                  ? t('admin.settings.oauthBadgeOn', { count: oauth.length })
                  : t('admin.settings.badgeNotEnabled')}
              </Badge>
            </CardAction>
          </CardHeader>
          <CardContent className="space-y-4">
            <p className="text-sm text-muted-foreground">
              {t('admin.settings.oauthHint')}
            </p>
            {oauth.length === 0 ? (
              <p className="text-sm text-muted-foreground">
                {t('admin.settings.oauthEmpty')}
              </p>
            ) : (
              <ul className="space-y-2">
                {oauth.map((p) => (
                  <li
                    key={p.name}
                    className="flex flex-wrap items-center gap-2 text-sm"
                  >
                    <Badge variant="secondary">{p.name}</Badge>
                    <code className="font-mono text-xs break-all text-muted-foreground">
                      {p.callback_url}
                    </code>
                    {/* Same TooltipTrigger render recipe as MembersPage's transfer button:
                      * native title -> Tooltip, aria-label kept for screen readers */}
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            variant="ghost"
                            size="sm"
                            className="size-6 shrink-0 p-0 text-muted-foreground"
                            aria-label={t('admin.settings.oauthCopyAria', { name: p.name })}
                            onClick={() =>
                              copyCallbackUrl(p.name, p.callback_url)
                            }
                          />
                        }
                      >
                        <Copy size={12} aria-hidden="true" />
                      </TooltipTrigger>
                      <TooltipContent>
                        {t('admin.settings.oauthCopyAria', { name: p.name })}
                      </TooltipContent>
                    </Tooltip>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      )}

      {/* Generic card for product-registered keys (settings.RegisterKeys): keys driven by the backend registry,
        * descriptions provide help copy; sensitive keys (read back masked) use the same "blank = unchanged" semantics as smtp_pass.
        * The whole card is not rendered when there are no registered keys */}
      {extraKeys.length > 0 && (
        <Card>
          <CardHeader>
            <CardDescription>{t('admin.settings.lblExtra')}</CardDescription>
            <CardTitle>{t('admin.settings.extraCardTitle')}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            {extraKeys.map((k) => {
              const masked = eff?.[k] === MASKED;
              const described =
                settingsQ.data?.descriptions?.[k];
              return (
                <FormField
                  key={k}
                  label={k}
                  htmlFor={`extra-${k}`}
                  description={described}
                >
                  <Input
                    id={`extra-${k}`}
                    className="font-mono"
                    type={masked ? 'password' : 'text'}
                    placeholder={
                      masked
                        ? eff?.[k]
                          ? t('admin.settings.extraMaskedPh')
                          : t('admin.settings.badgeNotConfigured')
                        : ''
                    }
                    autoComplete={masked ? 'new-password' : 'off'}
                    value={extraVals[k] ?? ''}
                    onChange={(e) => {
                      setExtraVals((prev) => ({
                        ...prev,
                        [k]: e.target.value,
                      }));
                      setExtraDirty((prev) => ({ ...prev, [k]: true }));
                    }}
                  />
                </FormField>
              );
            })}
            <div>
              <Button
                size="sm"
                variant="outline"
                disabled={extraM.isPending || !extraHydrated || extraDirtyCount === 0}
                onClick={() => extraM.mutate()}
              >
                {extraM.isPending ? t('admin.settings.saving') : t('admin.settings.saveExtra')}
              </Button>
            </div>
          </CardContent>
        </Card>
      )}

      {/* Product custom cards: rendered after framework cards, with the product's own data source */}
      {children}

      <ReauthDialog
        open={reauth.open}
        retry={reauth.retryAction}
        challenge={reauth.challenge}
        onClose={reauth.close}
      />
    </div>
  );
}
