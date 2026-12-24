
import { useRef, useState, type FormEvent } from 'react'
import { AuthShell } from '../../layouts/AuthShell'
import { FormField } from '../../components/FormField'
import { Button } from '../../components/ui/button'
import { Input } from '../../components/ui/input'
import { Alert, AlertDescription } from '../../components/ui/alert'
import { Spinner } from '../../components/ui/spinner'
import { TurnstileWidget, type TurnstileWidgetHandle } from '../../auth/TurnstileWidget'
import { useSiteConfig } from '@ploykit/hooks'
import { apiErrorMessage } from '../../lib/api-error'
import { postTurnstileProtected, turnstileSiteKey } from '../../lib/turnstile'
import { useT } from '../../i18n'

export interface ForgotPasswordPageProps {

  title?: string

  sentHint?: string

  backPath?: string
}

export function ForgotPasswordPage({
  title,
  sentHint,
  backPath = '/login',
}: ForgotPasswordPageProps) {
  const t = useT() // i18n (plan B): default title/hint come from the dictionary; title/sentHint props take precedence
  const pageTitle = title ?? t('auth.forgot.title')
  const sentHintText = sentHint ?? t('auth.forgot.sentHint')
  const { data: siteCfg, isPending: configPending, isError: configError, refetch: refetchConfig } = useSiteConfig()
  const configReady = configPending !== true && configError !== true
  const configFailed = configError === true
  // Turnstile: /auth/forgot-password is the email-cost endpoint; when /config returns a non-empty
  // site key, mount the widget and require a token (products without it see zero difference, behavior unchanged).
  // No longer using usePasswordReset().requestReset here -- it does not support custom request headers;
  // instead go through lib/turnstile's postTurnstileProtected (same apiFetch plumbing).
  const turnstileRequired = turnstileSiteKey(siteCfg) !== null
  const [turnstileToken, setTurnstileToken] = useState<string | null>(null)
  const turnstileRef = useRef<TurnstileWidgetHandle>(null)
  const [email, setEmail] = useState('')
  const [loading, setLoading] = useState(false)
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (!configReady || !email) return
    setError(null)
    setLoading(true)
    try {
      await postTurnstileProtected('/auth/forgot-password', { email }, turnstileToken)
      setSent(true)
    } catch (err) {
      setError(apiErrorMessage(err, t('auth.forgot.sendFailed')))
      // One-time token: after failure (including 400 E_TURNSTILE) reset the challenge, never reuse the old value.
      if (turnstileRequired) {
        setTurnstileToken(null)
        turnstileRef.current?.reset()
      }
    } finally {
      setLoading(false)
    }
  }

  return (
    <AuthShell>
      <form onSubmit={handleSubmit} className="space-y-4">
        <div className="space-y-1 text-center">
          <h1 className="text-2xl font-bold tracking-tight">{pageTitle}</h1>
        </div>

        {sent ? (
          <Alert data-testid="sent-hint">
            <AlertDescription>{sentHintText}</AlertDescription>
          </Alert>
        ) : (
          <>
            {configFailed && (
              <Alert variant="destructive" role="alert">
                <AlertDescription>
                  {t('auth.signIn.configFailed')}{' '}
                  <button type="button" className="underline underline-offset-2" onClick={() => void refetchConfig()}>
                    {t('auth.signIn.retry')}
                  </button>
                </AlertDescription>
              </Alert>
            )}
            <FormField label={t('auth.forgot.emailLabel')} error={error ?? undefined} htmlFor="forgot-email">
              <Input
                id="forgot-email"
                type="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="you@example.com"
                required
              />
            </FormField>

            <TurnstileWidget
              ref={turnstileRef}
              onToken={setTurnstileToken}
              onExpire={() => setTurnstileToken(null)}
              onError={(msg) => setError(msg)}
            />

            <Button
              type="submit"
              className="w-full"
              disabled={!configReady || loading || !email || (turnstileRequired && !turnstileToken)}
            >
              {loading ? (
                <>
                  <Spinner aria-hidden="true" />
                  {t('auth.forgot.sending')}
                </>
              ) : (
                t('auth.forgot.submit')
              )}
            </Button>
          </>
        )}

        <a
          href={backPath}
          className="block text-center text-sm text-primary underline-offset-4 hover:underline"
        >
          {t('auth.forgot.backToLogin')}
        </a>
      </form>
    </AuthShell>
  )
}
