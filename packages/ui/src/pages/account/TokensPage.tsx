
import { useState } from 'react'
import { PageHeader, PageEmpty, PageError } from '../../components/Page'
import { FormField } from '../../components/FormField'
import { Button } from '../../components/ui/button'
import { Input } from '../../components/ui/input'
import { Badge } from '../../components/ui/badge'
import { DataTable, type Column } from '../../components/DataTable'
import { SecretModal } from '../../components/SecretModal'
import { useConfirm } from '../../components/ConfirmDialog'
import { ReauthDialog } from '../../components/ReauthDialog'
import {
  Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from '../../components/ui/dialog'
import { toast } from '../../components/toast'
import { useTokens, useCreateToken, useRevokeToken, type PAT } from '@ploykit/hooks'
import { apiErrorMessage } from '../../lib/api-error'
import { useReauth } from '../../hooks/useReauth'
import { formatDateTime } from '../../lib/utils'
import { useT } from '../../i18n'


const NAME_MAX_BYTES = 64
// Server multiplies ttl_hours by time.Hour into an int64 Duration; cap far
// below the ~2.56M-hour overflow threshold (10 years).
const TTL_MAX_HOURS = 24 * 365 * 10
const utf8Bytes = (s: string) => new TextEncoder().encode(s).length

export function TokensPage() {
  const { tokens, loading, error, refetch } = useTokens()
  const { create } = useCreateToken()
  const { revoke } = useRevokeToken()
  const confirm = useConfirm()
  const t = useT() // i18n (plan B): page copy comes from the dictionary (g7 shard account.tokens.*)
  // Note: the PAT-row parameter is named tk -- avoids shadowing the translation function t.

  const [createOpen, setCreateOpen] = useState(false)
  const [name, setName] = useState('')
  const [nameError, setNameError] = useState<string | null>(null)
  const [ttlHours, setTtlHours] = useState('')
  const [ttlError, setTtlError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [secret, setSecret] = useState<string | null>(null)
  const reauth = useReauth()


  function parseTtl(raw: string): { ok: true; hours?: number } | { ok: false; error: string } {
    const s = raw.trim()
    if (s === '') return { ok: true }
    const n = Number(s)
    if (!Number.isFinite(n) || !Number.isInteger(n) || n <= 0) {
      return { ok: false, error: t('account.tokens.ttlInvalid') }
    }
    if (n > TTL_MAX_HOURS) {
      return { ok: false, error: t('account.tokens.ttlTooLarge', { max: TTL_MAX_HOURS }) }
    }
    return { ok: true, hours: n }
  }

  const handleCreate = async () => {
    const trimmed = name.trim()
    if (!trimmed) return

    if (utf8Bytes(trimmed) > NAME_MAX_BYTES) {
      setNameError(t('account.tokens.nameTooLong', { bytes: utf8Bytes(trimmed) }))
      return
    }
    const ttl = parseTtl(ttlHours)
    if (!ttl.ok) {
      setTtlError(ttl.error)
      return
    }
    setNameError(null)
    setTtlError(null)
    setCreating(true)
    try {
      const res = await create(trimmed, ttl.hours)
      setCreateOpen(false)
      setName('')
      setTtlHours('')
      setSecret(res.token)
      toast.success(t('account.tokens.createOk'))
    } catch (e) {
      if (reauth.requestReauth(e, async () => {
        const res = await create(trimmed, ttl.hours)
        setCreateOpen(false)
        setName('')
        setTtlHours('')
        setSecret(res.token)
        toast.success(t('account.tokens.createOk'))
      })) {
        // Close the form so only the verification dialog is visible; the form
        // values live in the retry closure and are submitted on success.
        setCreateOpen(false)
        return
      }
      toast.error(apiErrorMessage(e, t('account.tokens.createFailed')))
    } finally {
      setCreating(false)
    }
  }

  const handleRevoke = async (tk: PAT) => {
    const ok = await confirm({
      title: t('account.tokens.revokeTitle'),
      description: t('account.tokens.revokeDesc', { name: tk.name, prefix: tk.prefix }),
      confirmText: t('account.security.revoke'),
      danger: true,
    })
    if (!ok) return
    try {
      await revoke(tk.id)
      toast.success(t('account.tokens.revokeOk'))
    } catch (e) {
      toast.error(apiErrorMessage(e, t('account.tokens.revokeFailed')))
    }
  }

  const columns: Column<PAT>[] = [
    {



      key: 'name', header: t('account.tokens.colName'),
      render: (tk) => (
        <span className="font-medium block max-w-[16rem] truncate" title={tk.name}>
          {tk.name}
        </span>
      ),
    },
    { key: 'prefix', header: t('account.tokens.colPrefix'), render: (tk) => <code className="font-mono text-xs">{tk.prefix}…</code> },
    {
      key: 'last_used_at', header: t('account.tokens.colLastUsed'),
      render: (tk) => (tk.last_used_at ? formatDateTime(tk.last_used_at) : <span className="text-muted-foreground">{t('account.tokens.neverUsed')}</span>),
    },
    {
      key: 'expires_at', header: t('account.tokens.colExpires'),
      render: (tk) =>
        tk.expires_at ? (
          formatDateTime(tk.expires_at)
        ) : (
          <Badge variant="outline">{t('account.tokens.noExpiry')}</Badge>
        ),
    },
    { key: 'created_at', header: t('account.tokens.colCreated'), render: (tk) => formatDateTime(tk.created_at) },
    {
      key: 'actions', header: '', className: 'text-right',
      render: (tk) => (

        <Button
          variant="ghost" size="sm" className="text-destructive"
          aria-label={t('account.tokens.revokeAria', { name: tk.name })}
          onClick={() => handleRevoke(tk)}
        >
          {t('account.security.revoke')}
        </Button>
      ),
    },
  ]

  return (
    <div>
      <PageHeader
        title={t('account.tokens.title')}
        actions={<Button onClick={() => setCreateOpen(true)}>{t('account.tokens.create')}</Button>}
      />

      {error && !loading ? (
        <PageError
          message={apiErrorMessage(error, t('account.tokens.loadFailed'))}
          onRetry={() => void refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          rows={tokens}
          rowKey={(tk) => tk.id}
          loading={loading}
          empty={
            <PageEmpty
              label={t('account.tokens.empty')}
              hint={t('account.tokens.emptyHint')}
            />
          }
        />
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('account.tokens.dialogTitle')}</DialogTitle>
            <DialogDescription>
              {t('account.tokens.dialogDesc')}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <FormField label={t('account.tokens.colName')} htmlFor="pat-name" error={nameError ?? undefined}>
              {/* B3: maxLength counts UTF-16 only (64 CJK chars = 192 bytes slips through),
                * acts as a coarse ASCII precondition; the real byte cap is checked in handleCreate. */}
              <Input
                id="pat-name" value={name} onChange={(e) => {
                  setName(e.target.value)
                  if (nameError) setNameError(null)
                }}
                placeholder={t('account.tokens.namePlaceholder')} maxLength={64} autoFocus
                aria-invalid={nameError ? true : undefined}
              />
            </FormField>
            <FormField label={t('account.tokens.ttlLabel')} htmlFor="pat-ttl" error={ttlError ?? undefined}>
              {/* P2-1: no type="number" -- illegal characters (e.g. letters) would not enter the controlled value and would
                * silently create a never-expiring credential as if left blank; text + inputMode keeps the numeric keypad
                * and lets parseTtl actually reject invalid input. */}
              <Input
                id="pat-ttl" type="text" inputMode="numeric" value={ttlHours}
                onChange={(e) => {
                  setTtlHours(e.target.value)
                  if (ttlError) setTtlError(null)
                }}
                placeholder={t('account.tokens.ttlPlaceholder')}
                aria-invalid={ttlError ? true : undefined}
              />
            </FormField>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>{t('account.tokens.cancel')}</Button>
            <Button onClick={handleCreate} disabled={creating || !name.trim()}>
              {creating ? t('account.tokens.creating') : t('account.tokens.createBtn')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <SecretModal
        open={secret !== null}
        onOpenChange={(o) => !o && setSecret(null)}
        secretName={t('account.tokens.secretName')}
        secretValue={secret ?? ''}
      />

      <ReauthDialog
        open={reauth.open}
        retry={reauth.retryAction}
        challenge={reauth.challenge}
        onClose={reauth.close}
      />
    </div>
  )
}
