import type { ReactNode } from 'react'
import { Button, buttonVariants } from '../components/ui/button'
import { Input } from '../components/ui/input'
import { FormField } from '../components/FormField'
import { PasswordField } from '../components/PasswordField'
import { FieldSeparator } from '../components/ui/field'
import { Spinner } from '../components/ui/spinner'
import { useT } from '../i18n'
import { TurnstileWidget } from './TurnstileWidget'
import type { SignInFlow } from './useSignInFlow'

/**
 * Shared UI pieces for the sign-in shapes.
 *
 * Deliberately no Tabs here: it is the only shape that needs Base UI composition primitives,
 * kept in SignInFormTabs and loaded on demand by SignInForm. Shared pieces stay in this file
 * so all three shapes (email-first / password-only / two-tab) reuse one copy and do not drift
 * apart.
 */

export interface OAuthProviderOption {
  id: string
  label: string
}

/**
 * Third-party sign-in block. Positioned **above** the form: industry convention treats one-click
 * sign-in as the preferred path (less typing, one less code round-trip), with the email form as
 * the alternative after "or".
 */
export function SignInOAuthBlock({ providers }: { providers: OAuthProviderOption[] }) {
  const t = useT()
  if (providers.length === 0) return null
  return (
    <div className="space-y-2" data-testid="oauth-providers">
      {providers.map((p) => (
        <a
          key={p.id}
          href={'/auth/oauth/' + p.id + '/start'}
          className={buttonVariants({ variant: 'outline', className: 'w-full' })}
        >
          {t('auth.signIn.oauthWithProvider', { provider: p.label })}
        </a>
      ))}
    </div>
  )
}

/** Enterprise IdP sign-in (collapsible). */
export function SignInFedLogin() {
  const t = useT()
  return (
    <details className="pt-1" data-testid="fed-login">
      <summary className="text-sm text-muted-foreground cursor-pointer select-none">{t('auth.signIn.fedTitle')}</summary>
      <form method="get" action="/auth/fed/start" className="mt-2 space-y-2">
        <Input type="text" name="workspace" placeholder={t('auth.signIn.fedWorkspacePlaceholder')} required />
        <Button type="submit" className="w-full">
          {t('auth.signIn.fedSubmit')}
        </Button>
      </form>
    </details>
  )
}

export function SignInLegal({ legal }: { legal: ReactNode }) {
  if (!legal) return null
  return <p className="pt-1 text-center text-xs text-muted-foreground">{legal}</p>
}

export function SignInFooterLinks({
  flow,
  resetPath,
  registerPath,
  onRegister,
}: {
  flow: SignInFlow
  resetPath?: string
  registerPath?: string
  /** [2026-11-13 modal shape] Register callback: passed = "Create account" becomes a button triggering
   *  this callback (no navigation -- switching forms inside the modal / opening a register modal is the
   *  consumer's call; the sign-in modal does not split); omitted = keep the current <a href={registerPath}>
   *  full-page navigation (standalone sign-in page unchanged). */
  onRegister?: () => void
}) {
  if (!resetPath && !registerPath) return null
  return (
    <div className="flex items-center justify-between text-sm">
      {resetPath && (
        <a href={resetPath} className="text-primary hover:underline">
          {flow.kit.signInForgotPassword}
        </a>
      )}
      {registerPath && onRegister ? (
        <button
          type="button"
          data-testid="register-link"
          className="text-primary hover:underline cursor-pointer"
          onClick={onRegister}
        >
          {flow.kit.signInCreateAccount}
        </button>
      ) : (
        registerPath && (
          <a href={registerPath} data-testid="register-link" className="text-primary hover:underline">
            {flow.kit.signInCreateAccount}
          </a>
        )
      )}
    </div>
  )
}

/**
 * Email + password form. Used for both `passwordOnly` (internal enterprise tools give password directly)
 * and the "sign in with password" switch in email-first -- one implementation, so behavior cannot fork.
 *
 * Turnstile is not attached by default (server BotGuard does not verify /auth/login); when the product
 * enables `turnstileOnPassword` (matching server Deps.LoginGuard), this renders the password form's own
 * widget instance, disables submission until the token is ready, and submits via postTurnstileProtected
 * with the X-Turnstile-Token header.
 */
export function SignInPasswordForm({ flow }: { flow: SignInFlow }) {
  const t = useT()
  return (
    <form onSubmit={flow.handlePasswordSubmit} className="space-y-4 pt-2">
      <FormField label={flow.kit.signInEmailLabel} htmlFor="login-pw-email">
        <Input
          id="login-pw-email" type="email" value={flow.email} required
          onChange={(e) => flow.changeEmail(e.target.value)} placeholder="you@example.com"
          autoComplete="email"
        />
      </FormField>
      <FormField label={flow.kit.signInPasswordLabel} htmlFor="login-pw-password">
        <PasswordField
          id="login-pw-password" value={flow.password} required
          onChange={(e) => flow.setPassword(e.target.value)} placeholder={t('auth.signIn.passwordPlaceholder')}
          autoComplete="current-password"
        />
      </FormField>
      {flow.pwTurnstileRequired && (
        <TurnstileWidget
          ref={flow.pwTurnstileRef}
          onToken={flow.setPwTurnstileToken}
          onExpire={flow.clearPwTurnstileToken}
          onError={(msg) => flow.setPwError(msg)}
        />
      )}
      {flow.pwError && <p role="alert" className="text-destructive text-sm">{flow.pwError}</p>}
      <Button
        type="submit"
        className="w-full"
        disabled={
          !flow.configReady ||
          flow.pwLoading ||
          !flow.email ||
          !flow.password ||
          // When password sign-in has Turnstile, submission is not allowed until the one-time token is ready.
          (flow.pwTurnstileRequired && !flow.pwTurnstileToken)
        }
      >
        {flow.pwLoading ? (
          <>
            <Spinner aria-hidden="true" />
            {flow.kit.signInSubmitPassword}
          </>
        ) : (
          flow.kit.signInSubmitPassword
        )}
      </Button>
    </form>
  )
}

/** Inline resend button on the code row (all three shapes share the same disabled condition and copy). */
export function SignInResendButton({ flow }: { flow: SignInFlow }) {
  return (
    <Button
      type="button" variant="outline" size="sm" onClick={() => void flow.handleSendCode()}
      disabled={
        !flow.configReady ||
        flow.sending ||
        flow.cooldown > 0 ||
        !flow.email ||
        // When Turnstile is enabled, resending is not allowed until the token (one-time consumed on send) is ready.
        (flow.turnstileRequired && !flow.turnstileToken)
      }
    >
      {flow.sending && <Spinner aria-hidden="true" />}
      {flow.sendButtonLabel}
    </Button>
  )
}

/** Verification code field (input + inline resend). */
export function SignInCodeField({ flow }: { flow: SignInFlow }) {
  const t = useT()
  return (
    <FormField label={flow.kit.signInCodeLabel} htmlFor="login-code">
      <div className="flex gap-2">
        <Input
          id="login-code" type="text" inputMode="numeric" pattern="[0-9]*" value={flow.code} required
          onChange={(e) => flow.setCode(e.target.value)} placeholder={t('auth.signIn.codePlaceholder')}
          maxLength={6} autoComplete="one-time-code" className="flex-1"
        />
        <SignInResendButton flow={flow} />
      </div>
    </FormField>
  )
}

/**
 * Two verification-code errors (send failure / submit failure).
 * role="alert" is a P3-29 requirement -- screen readers must announce immediately.
 */
export function SignInCodeErrors({ flow }: { flow: SignInFlow }) {
  return (
    <>
      {flow.sendError && <p role="alert" className="text-destructive text-sm">{flow.sendError}</p>}
      {flow.codeError && <p role="alert" className="text-destructive text-sm">{flow.codeError}</p>}
    </>
  )
}

/**
 * Email field. The id is supplied by the caller: when tabs and email-first both exist in the DOM
 * (doesn't happen, but just in case) they don't share an id; `login-email` is the historical
 * contract relied on by tests and autofill.
 */
export function SignInEmailField({ flow, id = 'login-email' }: { flow: SignInFlow; id?: string }) {
  return (
    <FormField label={flow.kit.signInEmailLabel} htmlFor={id}>
      <Input
        id={id}
        type="email" value={flow.email} required
        onChange={(e) => flow.changeEmail(e.target.value)} placeholder="you@example.com"
        autoComplete="email"
      />
    </FormField>
  )
}

/** "or" divider between forms. */
export function SignInOr({ children }: { children: ReactNode }) {
  return <FieldSeparator>{children}</FieldSeparator>
}
