
import { useState } from 'react'
import { z } from 'zod/mini'
import { PageHeader, PageError, PageEmpty } from '../../components/Page'
import { SettingsCard } from '../../components/SettingsCard'
import { FormField } from '../../components/FormField'
import { PasswordField } from '../../components/PasswordField'
import { Button } from '../../components/ui/button'
import { Spinner } from '../../components/ui/spinner'
import { Badge } from '../../components/ui/badge'
import { DataTable, type Column } from '../../components/DataTable'
import { ImpactConfirmation } from '../../components/SecretModal'
import { useConfirm } from '../../components/ConfirmDialog'
import { toast } from '../../components/toast'
import { useApi } from '@ploykit/hooks'
import { useAuth } from '@ploykit/hooks'
import { useZodForm } from '@ploykit/hooks'
import { useSessions, useRevokeSession, useRevokeAllSessions, type SessionInfo } from '@ploykit/hooks'
import { passwordSchema } from '../../lib/password-schema'
import { apiErrorMessage } from '../../lib/api-error'
import { formatDateTime, shortID, STATUS_TONE_CLASS } from '../../lib/utils'
import { useT, t as tt } from '../../i18n'

// Validation copy resolves the dictionary lazily via error map (i18n plan B): t is called at parse time; pure function tests
// (no Provider) get the en default. new_password strength copy comes from lib/password-schema
// (shared lib, not in the g7 shard, kept as-is).
export const changePwSchema = z
  .object({
    old_password: z.string().check(z.minLength(1, { error: () => tt('account.security.currentPwRequired') })),
    new_password: passwordSchema,
  })
  // B4 (ui-audit-10pages §4.2, S3): client-side new==old interception -- submitting the same value passes the backend and
  // "succeeds" at password change while silently revoking all sessions (the server has no new==old check,
  // half the fix belongs to identity U1). Cross-field validation must use an object-level check (field-level cannot see old);
  // same semantics as classic superRefine: the object shape passes first, then check runs; when old is empty it
  // does not stack a misleading error.
  .check(
    z.refine((v) => v.old_password === '' || v.new_password !== v.old_password, {
      error: () => tt('account.security.newPwSame'),
      path: ['new_password'],
    }),
  )
type ChangePwForm = z.infer<typeof changePwSchema>

function truncate(s: string, max = 32): string {
  return s.length > max ? s.slice(0, max) + '…' : s
}

export function SecuritySettingsPage() {
  const api = useApi()
  const { refresh, logout } = useAuth()
  const confirm = useConfirm()
  const t = useT() // i18n (plan B): page copy comes from the dictionary (g7 shard account.security.*)
  const { sessions, loading, error, refetch } = useSessions()
  const { revoke } = useRevokeSession()
  const { revokeAll } = useRevokeAllSessions()

  const [saving, setSaving] = useState(false)
  const [revokingAll, setRevokingAll] = useState(false)
  const [confirmAllOpen, setConfirmAllOpen] = useState(false)

  const form = useZodForm<ChangePwForm>({
    schema: changePwSchema,
    defaultValues: { old_password: '', new_password: '' },
  })

  const handleChangePw = form.handleSubmit(async (values) => {
    setSaving(true)
    try {
      await api.post('/auth/change-password', {
        old_password: values.old_password,
        new_password: values.new_password,
      })
      toast.success(t('account.security.changeOk'))
      form.reset()
      await refresh() 
    } catch (e) {
      
      
      
      toast.error(apiErrorMessage(e, t('account.security.changeFailed')))
    } finally {
      setSaving(false)
    }
  })

  const handleRevoke = async (s: SessionInfo) => {
    const ok = await confirm({
      title: t('account.security.revokeTitle'),
      description: s.current ? t('account.security.revokeCurrentDesc') : truncate(s.user_agent),
      confirmText: t('account.security.revoke'),
      danger: true,
    })
    if (!ok) return
    try {
      await revoke(s.id)
      if (s.current) {
        
        
        
        toast.success(t('account.security.revokeCurrentOk'))
        // The hook already cleared local session state; a server logout may
        // 401 because the session was just revoked — never block the redirect.
        try {
          await logout()
        } catch {
          /* local state is already cleared */
        }
        window.location.href = '/login'
        return
      }
      toast.success(t('account.security.revokeOk'))
    } catch (e) {
      toast.error(apiErrorMessage(e, t('account.security.revokeFailed')))
    }
  }

  const handleRevokeAll = async () => {
    setRevokingAll(true)
    try {
      await revokeAll()
      toast.success(t('account.security.revokeAllOk'))
      window.location.href = '/login'
    } catch (e) {
      toast.error(apiErrorMessage(e, t('account.security.revokeFailed')))
      setRevokingAll(false)
    }
  }

  const columns: Column<SessionInfo>[] = [
    {
      key: 'user_agent', header: t('account.security.colDevice'),
      
      
      
      render: (s) => (
        <span title={s.user_agent} className="text-muted-foreground inline-block max-w-64 truncate">{truncate(s.user_agent)}</span>
      ),
    },
    {
      key: 'ip_hash', header: t('account.security.colIp'),
      render: (s) => <span title={s.ip_hash} className="font-mono text-xs">{shortID(s.ip_hash, 10)}</span>,
    },
    { key: 'last_seen_at', header: t('account.security.colLastSeen'), render: (s) => formatDateTime(s.last_seen_at) },
    { key: 'expires_at', header: t('account.security.colExpires'), render: (s) => formatDateTime(s.expires_at) },
    {
      key: 'current', header: t('account.security.colCurrent'),
      
      render: (s) =>
        s.current === undefined ? (
          <span className="text-muted-foreground">—</span>
        ) : s.current ? (
          <Badge variant="secondary" className={STATUS_TONE_CLASS.positive}>{t('account.security.currentDevice')}</Badge>
        ) : (
          <span className="text-muted-foreground">—</span>
        ),
    },
    {
      key: 'actions', header: '', className: 'text-right',
      render: (s) => (
        <Button variant="ghost" size="sm" className="text-destructive" onClick={() => handleRevoke(s)}>
          {t('account.security.revoke')}
        </Button>
      ),
    },
  ]

  return (
    <div>
      <PageHeader title={t('account.security.title')} />

      <SettingsCard
        title={t('account.security.changePw')}
        cta={
          <Button type="submit" form="security-pw-form" disabled={saving}>
            {saving ? (
              <>
                <Spinner aria-hidden="true" />
                {t('account.security.submitting')}
              </>
            ) : (
              t('account.security.changePw')
            )}
          </Button>
        }
      >
        <form id="security-pw-form" onSubmit={handleChangePw} className="max-w-xl space-y-4">
          <FormField label={t('account.security.currentPw')} error={form.formState.errors.old_password?.message} htmlFor="sec-old">
            <PasswordField id="sec-old" autoComplete="current-password" {...form.register('old_password')} />
          </FormField>
          <FormField
            label={t('account.security.newPw')}
            error={form.formState.errors.new_password?.message}
            htmlFor="sec-new"
            description={t('account.security.newPwHint')}
          >
            <PasswordField id="sec-new" autoComplete="new-password" {...form.register('new_password')} />
          </FormField>
        </form>
      </SettingsCard>

      <SettingsCard
        title={t('account.security.sessions')}
        cta={
          <Button variant="destructive" size="sm" disabled={revokingAll} onClick={() => setConfirmAllOpen(true)}>
            {t('account.security.revokeAll')}
          </Button>
        }
      >
        {error ? (
          <PageError message={apiErrorMessage(error, t('account.security.loadFailed'))} onRetry={() => refetch()} />
        ) : (
          <DataTable
            columns={columns}
            rows={sessions}
            rowKey={(s) => s.id}
            loading={loading}
            empty={<PageEmpty label={t('account.security.empty')} />}
          />
        )}
      </SettingsCard>

      <ImpactConfirmation
        open={confirmAllOpen}
        onOpenChange={setConfirmAllOpen}
        onConfirm={handleRevokeAll}
        pending={revokingAll}
        title={t('account.security.revokeAllTitle')}
        confirmText={t('account.security.revokeAll')}
        danger
        impacts={[
          t('account.security.impactSignOut'),
          t('account.security.impactCookie'),
          t('account.security.impactPat'),
        ]}
      />
    </div>
  )
}
