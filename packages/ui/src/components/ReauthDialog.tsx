import { useEffect, useState } from 'react'
import { ShieldCheck } from 'lucide-react'
import { useApi } from '@ploykit/hooks'
import { isApiError } from '@ploykit/client'
import { useT } from '../i18n'
import {
  Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter,
} from './ui/dialog'
import { Button } from './ui/button'
import { Input } from './ui/input'
import { Spinner } from './ui/spinner'
import { toast } from './toast'
import { apiErrorMessage } from '../lib/api-error'
import {
  reauthChallengeFromError,
  type ReauthChallenge,
} from '../hooks/useReauth'

/**
 * Second leg of the step-up (sudo mode) two-step protocol (ADR 0011): after a sensitive operation is
 * rejected with 403 E_REAUTH_REQUIRED, show this dialog to complete the proof, then automatically retry
 * the original request on success.
 *
 * The proof method is determined by the challenge's `details.factor`:
 * - `password` (default) -> POST /auth/confirm-password { password }
 * - `mfa` -> POST /auth/verify-mfa { code }; if the account has no TOTP bound yet, the dialog runs
 *   enroll -> enable directly inside (enable also stamps mfa_confirmed_at for the current session),
 *   and shows the one-time backup codes.
 *
 * If retrying the original request yields E_REAUTH_REQUIRED again (e.g. a password_and_mfa operation
 * whose two stamps both expired, the second remaining after the first is solved), the dialog stays and
 * switches to the new factor to continue.
 *
 * Usage: when a page catches isApiError(err, 'E_REAUTH_REQUIRED'), pass the "retry action" (usually
 * mutation.mutateAsync bound to the original params) as retry and open the dialog; pages can use
 * useReauth() to carry this state collectively.
 */
export interface ReauthDialogProps {
  open: boolean
  /** The challenged original action; re-run once confirmation succeeds. When null the dialog only confirms without retrying. */
  retry: (() => Promise<unknown>) | null
  onClose: () => void
  /** The 403 challenge's details (factor / max_age_seconds / ...); defaults to password when missing. */
  challenge?: ReauthChallenge | null
}

type MfaStage = 'idle' | 'loading' | 'verify' | 'enable' | 'backup' | 'error'

interface MfaEnrollment {
  secret: string
  otpauth_uri?: string
  issuer?: string
}

export function ReauthDialog({ open, retry, onClose, challenge }: ReauthDialogProps) {
  const api = useApi()
  const t = useT()
  const [localChallenge, setLocalChallenge] = useState<ReauthChallenge | null>(null)
  const [seq, setSeq] = useState(0)
  const [input, setInput] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [mfaStage, setMfaStage] = useState<MfaStage>('idle')
  const [enrollment, setEnrollment] = useState<MfaEnrollment | null>(null)
  const [backupCodes, setBackupCodes] = useState<string[] | null>(null)

  const active = localChallenge ?? challenge
  const factor = active?.factor ?? 'password'
  const propChallengeKey = challenge
    ? `${challenge.factor}|${challenge.targetOperation ?? ''}|${challenge.requiredAssurance ?? ''}`
    : ''

  // A fresh open (or a new challenge supplied by the caller) drops the locally
  // chained challenge from a previous two-step exchange. Keyed on the PROP
  // challenge only — a local chain (password → mfa) must survive this reset.
  useEffect(() => {
    setLocalChallenge(null)
  }, [open, propChallengeKey])

  useEffect(() => {
    if (!open) {
      setInput('')
      setError('')
      setBusy(false)
      setBackupCodes(null)
      setEnrollment(null)
      setMfaStage('idle')
      return
    }
    setInput('')
    setError('')
    setBackupCodes(null)
    setEnrollment(null)
    if (factor !== 'mfa') {
      setMfaStage('idle')
      return
    }
    let cancelled = false
    setMfaStage('loading')
    void (async () => {
      try {
        const status = await api.get<{ enabled?: boolean; pending?: boolean }>('/auth/mfa/status')
        if (cancelled) return
        if (status?.enabled) {
          setMfaStage('verify')
          return
        }
        const enr = await api.post<MfaEnrollment>('/auth/mfa/enroll')
        if (cancelled) return
        setEnrollment(enr)
        setMfaStage('enable')
      } catch (err) {
        if (cancelled) return
        if (isApiError(err, 'E_CONFLICT')) {
          // Race: another tab enabled MFA between the status check and enroll.
          setMfaStage('verify')
          return
        }
        setError(apiErrorMessage(err, t('ui.reauth.setupFailed')))
        setMfaStage('error')
      }
    })()
    return () => {
      cancelled = true
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, factor, propChallengeKey, seq])

  const runRetry = async () => {
    if (retry) {
      try {
        await retry()
      } catch (err) {
        const next = reauthChallengeFromError(err)
        if (next) {
          // Second leg of a multi-factor challenge: stay open and switch.
          setInput('')
          setError('')
          setBackupCodes(null)
          setEnrollment(null)
          setMfaStage(next.factor === 'mfa' ? 'loading' : 'idle')
          setLocalChallenge(next)
          setSeq((n) => n + 1)
          return
        }
        toast.error(apiErrorMessage(err, t('ui.reauth.failedToast')))
        onClose()
        return
      }
    }
    toast.success(t('ui.reauth.verifiedToast'))
    setInput('')
    onClose()
  }

  const prove = async (fn: () => Promise<unknown>) => {
    if (busy || !input.trim()) return
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (err) {
      if (isApiError(err, 'E_UNAUTHENTICATED')) {
        setError(t(factor === 'mfa' ? 'ui.reauth.wrongCode' : 'ui.reauth.wrongPassword'))
      } else {
        setError(apiErrorMessage(err, t('ui.reauth.failedToast')))
      }
      setBusy(false)
      return
    }
    try {
      await runRetry()
    } finally {
      setBusy(false)
    }
  }

  const confirmPassword = () =>
    prove(() => api.post('/auth/confirm-password', { password: input }))

  const verifyMfa = () =>
    prove(() => api.post('/auth/verify-mfa', { code: input.trim() }))

  const enableMfa = async () => {
    if (busy || !input.trim()) return
    setBusy(true)
    setError('')
    let codes: string[] = []
    try {
      const res = await api.post<{ backup_codes?: string[] }>('/auth/mfa/enable', {
        code: input.trim(),
      })
      codes = Array.isArray(res?.backup_codes) ? res.backup_codes : []
    } catch (err) {
      if (isApiError(err, 'E_UNAUTHENTICATED')) setError(t('ui.reauth.wrongCode'))
      else setError(apiErrorMessage(err, t('ui.reauth.setupFailed')))
      setBusy(false)
      return
    }
    if (codes.length > 0) {
      // Backup codes are returned exactly once — show them before retrying.
      setBackupCodes(codes)
      setMfaStage('backup')
      setInput('')
      setBusy(false)
      return
    }
    try {
      await runRetry()
    } finally {
      setBusy(false)
    }
  }

  const continueAfterBackup = async () => {
    if (busy) return
    setBusy(true)
    try {
      await runRetry()
    } finally {
      setBusy(false)
    }
  }

  const isMfa = factor === 'mfa'
  const title = !isMfa
    ? t('ui.reauth.title')
    : mfaStage === 'enable'
      ? t('ui.reauth.enableMfaTitle')
      : mfaStage === 'backup'
        ? t('ui.reauth.backupTitle')
        : t('ui.reauth.mfaTitle')
  const description = !isMfa
    ? t('ui.reauth.description')
    : mfaStage === 'enable'
      ? t('ui.reauth.enableMfaDescription')
      : mfaStage === 'backup'
        ? t('ui.reauth.backupDescription')
        : mfaStage === 'loading'
          ? t('ui.reauth.checkingMfa')
          : t('ui.reauth.mfaDescription')

  const errorLine = error ? <p className="text-sm text-destructive">{error}</p> : null

  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o && !busy) onClose() }}>
      <DialogContent className="max-w-sm">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <ShieldCheck className="size-4" />
            {title}
          </DialogTitle>
          <DialogDescription>
            {description}
          </DialogDescription>
        </DialogHeader>

        {!isMfa ? (
          <form
            className="space-y-1"
            onSubmit={(e) => { e.preventDefault(); void confirmPassword() }}
          >
            <Input
              type="password"
              autoFocus
              autoComplete="current-password"
              aria-label={t('ui.reauth.currentPassword')}
              placeholder={t('ui.reauth.currentPassword')}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              disabled={busy}
            />
            {errorLine}
            <DialogFooter className="mt-4">
              <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
                {t('ui.reauth.cancel')}
              </Button>
              <Button type="submit" disabled={!input || busy}>
                {busy ? t('ui.reauth.verifying') : t('ui.reauth.verifyAndContinue')}
              </Button>
            </DialogFooter>
          </form>
        ) : mfaStage === 'loading' || mfaStage === 'idle' ? (
          <div className="flex items-center justify-center gap-2 py-6 text-sm text-muted-foreground">
            <Spinner />
            {t('ui.reauth.checkingMfa')}
          </div>
        ) : mfaStage === 'backup' && backupCodes ? (
          <div className="space-y-3">
            <ul className="grid grid-cols-2 gap-1.5 rounded-md border bg-muted/30 p-2 font-mono text-xs">
              {backupCodes.map((code, i) => (
                <li key={i} className="select-all">{code}</li>
              ))}
            </ul>
            <DialogFooter>
              <Button type="button" onClick={() => void continueAfterBackup()} disabled={busy}>
                {busy ? t('ui.reauth.verifying') : t('ui.reauth.backupConfirm')}
              </Button>
            </DialogFooter>
          </div>
        ) : mfaStage === 'error' ? (
          <div className="space-y-3">
            {errorLine}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
                {t('ui.reauth.cancel')}
              </Button>
              <Button type="button" onClick={() => setSeq((n) => n + 1)} disabled={busy}>
                {t('ui.reauth.retry')}
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form
            className="space-y-3"
            onSubmit={(e) => {
              e.preventDefault()
              if (mfaStage === 'enable') void enableMfa()
              else void verifyMfa()
            }}
          >
            {mfaStage === 'enable' && enrollment && (
              <div className="space-y-1">
                <p className="text-xs font-medium text-muted-foreground">
                  {t('ui.reauth.mfaSecret')}
                </p>
                <Input
                  readOnly
                  aria-label={t('ui.reauth.mfaSecret')}
                  value={enrollment.secret}
                  className="font-mono text-sm"
                />
                {enrollment.otpauth_uri && (
                  <p className="break-all font-mono text-[10px] text-muted-foreground">
                    {enrollment.otpauth_uri}
                  </p>
                )}
              </div>
            )}
            <Input
              type="text"
              inputMode="numeric"
              autoFocus
              autoComplete="one-time-code"
              aria-label={t('ui.reauth.mfaCode')}
              placeholder={t('ui.reauth.mfaCodePlaceholder')}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              disabled={busy}
            />
            {errorLine}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
                {t('ui.reauth.cancel')}
              </Button>
              <Button type="submit" disabled={!input.trim() || busy}>
                {busy
                  ? t('ui.reauth.verifying')
                  : mfaStage === 'enable'
                    ? t('ui.reauth.enableMfa')
                    : t('ui.reauth.verifyMfa')}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
