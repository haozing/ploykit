/**
 * SignInForm -- shell-less sign-in form (#30). Three shapes:
 *
 * - `email-first` (default, recommended for storefronts): first screen has only the email
 *   field + one primary button; the code field appears after a successful send (progressive
 *   disclosure). Password is reached via "Sign in with password" below, off the first-screen
 *   weight. Mainstream shape (Google/Linear/Vercel), because it collapses the first-screen
 *   choice from "code or password" to a single input.
 * - `passwordOnly` (internal enterprise tools): email + password directly, no verification code.
 * - `tabs` (legacy shape, code and password equally weighted): **loaded on demand** -- the
 *   whole Base UI Tabs primitive is ~4.9KB gzip (measured), and shapes that do not use it do
 *   not pay for it.
 *
 * All logic lives in useSignInFlow (state / send cooldown / both submissions / redirect guard);
 * this file is layout only. The shell (AuthShell / Dialog) is up to the consumer: LoginPage
 * wraps it in AuthShell, SignInModal wraps it in Dialog. Post-success navigation semantics are
 * determined by onSuccess -- when omitted it defaults to `window.location.href = from`; modal
 * scenarios use SignInModal (hard navigation by default).
 *
 * **Constraint**: `flow='tabs'` is incompatible with `render: 'static'`. The tabs submodule is
 * a dynamic import; renderx renders synchronously in a QuickJS sandbox and never pumps
 * promises, so the lazy branch renders as a Suspense placeholder `<!--$!-->` (a non-empty
 * document, caught at build time by assertion A2'). Pre-rendered sign-in pages should use
 * email-first (the default) or passwordOnly.
 */
import { Suspense, lazy, useState, type ReactNode } from 'react'
import { Button } from '../components/ui/button'
import { Spinner } from '../components/ui/spinner'
import { useT } from '../i18n'
import { TurnstileWidget } from './TurnstileWidget'
import {
  SignInCodeErrors,
  SignInCodeField,
  SignInEmailField,
  SignInFedLogin,
  SignInFooterLinks,
  SignInLegal,
  SignInOAuthBlock,
  SignInOr,
  SignInPasswordForm,
  type OAuthProviderOption,
} from './sign-in-parts'
import { useSignInFlow, type SignInFlow } from './useSignInFlow'

// Downloaded only when flow === 'tabs'. Products that don't use tabs have no implementation of it in their chunk.
const SignInFormTabs = lazy(() => import('./SignInFormTabs'))

export type { OAuthProviderOption } from './sign-in-parts'
export { loginRedirectTarget, SEND_COOLDOWN_S } from './useSignInFlow'

export interface SignInFormProps {
  resetPath?: string
  registerPath?: string
  oauthProviders?: OAuthProviderOption[]
  enableFedLogin?: boolean

  /**
   * Register callback ([2026-11-13 modal shape]: in modal scenarios, clicking "Create account"
   * must not navigate the whole page away -- the sign-in modal would close and editor canvas
   * state would be lost). Passed = the footer link becomes a button triggering this callback
   * (the register form / second modal is the consumer's call); omitted = keep the current
   * <a href> full-page navigation (standalone sign-in/register pages unchanged).
   */
  onRegister?: () => void

  /**
   * Custom third-party sign-in area (ReactNode): when non-empty, **replaces the whole**
   * default SignInOAuthBlock (the "Sign in with X" buttons rendered from oauthProviders)
   * and the "or with email" divider below it -- brand-specific entries (official G/GitHub
   * marks, English copy, custom styles) are supplied by the consumer, including the divider.
   * Omitted = current behavior. shuijing raised this requirement twice (manual suppression
   * on the sign-in page 2026-10-16 + modal 2026-10-31); a second occurrence is the signal
   * for a framework seam.
   */
  renderOAuth?: ReactNode

  /** Pure password shape (internal enterprise tools): email + password directly, no verification code or tabs. */
  passwordOnly?: boolean

  /**
   * Attach a human-verification challenge to password sign-in (off by default). Requires the
   * product to guard POST /auth/login on the server (identityhttp.Deps.LoginGuard, e.g.
   * webx.Turnstile) -- both sides must be on together. Use case: products whose accounts are
   * provisioned by admins and where password sign-in is the only entrance (no code flow, so
   * BotGuard cannot guard this door). When /config does not deliver a site key, this switch
   * is a no-op.
   */
  turnstileOnPassword?: boolean

  onSuccess?: () => void

  /**
   * Fallback redirect target (used when location.state.from is missing or invalid). The
   * admin-only gate passes '/admin'; consumer page shells (LoginPage) normally leave it alone.
   */
  loginRedirectTarget?: string

  title?: string
  description?: string

  /**
   * Legal notice line (ReactNode): passing it **replaces the whole line** of the automatic
   * legal line (rendered when both termsUrl and privacyUrl are set: "By signing in you agree
   * to the Terms of Service and Privacy Policy").
   */
  legalNote?: ReactNode

  /** Terms of Service link; the automatic legal line renders only when both this and privacyUrl are set. */
  termsUrl?: string

  /** Privacy Policy link; the automatic legal line renders only when both this and termsUrl are set. */
  privacyUrl?: string

  /**
   * Form shape. Defaults to `'email-first'` (see file header).
   * `'tabs'` additionally loads a sub-chunk and cannot be used on `render: 'static'` pages.
   */
  flow?: 'tabs' | 'email-first'

  /** Internal slot: when SignInModal reuses this form, suppress the built-in title (DialogTitle owns it). */
  showHeading?: boolean
}

export function SignInForm({
  resetPath,
  registerPath,
  oauthProviders = [],
  enableFedLogin = false,
  onRegister,
  renderOAuth,
  passwordOnly = false,
  turnstileOnPassword = false,
  onSuccess,
  loginRedirectTarget: redirectFallback,
  title,
  description,
  legalNote,
  termsUrl,
  privacyUrl,
  flow = 'email-first',
  showHeading = true,
}: SignInFormProps) {
  const signIn = useSignInFlow({ onSuccess, loginRedirectTarget: redirectFallback, turnstileOnPassword })
  const kit = signIn.kit
  const t = useT() // i18n (plan B): default title etc. come from the dictionary; the title prop takes precedence
  const heading = title ?? t('auth.signIn.title')
  // passwordOnly pairs with the server's PasswordOnly switch, which does not
  // mount forgot-password/register routes — hide the default links unless the
  // caller explicitly supplies paths.
  const effectiveResetPath = resetPath ?? (passwordOnly ? undefined : '/forgot-password')
  const effectiveRegisterPath = registerPath ?? (passwordOnly ? undefined : '/register')
  // In email-first, "sign in with password" switches to the password form (reversible, off the first-screen weight).
  const [passwordMode, setPasswordMode] = useState(false)

  // Legal notice line: a supplied legalNote wins; otherwise the automatic line renders when termsUrl + privacyUrl are both set.
  const legal =
    legalNote ??
    (termsUrl && privacyUrl ? kit.signInLegalNote(termsUrl, privacyUrl) : null)

  // Email-first: before send, the form's entire submit action is sending the code (the primary button is the send button).
  const handleEmailFirstPreSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    void signIn.handleSendCode()
  }

  return (
    <div className="space-y-4">
      {showHeading && (
        <div className="text-center">
          <h1 className="text-2xl font-bold">{heading}</h1>
          {description && (
            <p className="mt-1 text-sm text-muted-foreground">{description}</p>
          )}
        </div>
      )}

      {signIn.configFailed && (
        <div role="alert" className="rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive">
          <span>{t('auth.signIn.configFailed')}</span>{' '}
          <button
            type="button"
            className="underline underline-offset-2"
            onClick={() => void signIn.refetchConfig()}
          >
            {t('auth.signIn.retry')}
          </button>
        </div>
      )}

      {/* Third-party sign-in sits above the form: one-click sign-in is the preferred path,
        * the email form is the fallback. A non-empty renderOAuth replaces the whole
        * default OAuth region (including the divider). */}
      {renderOAuth ?? (
        <>
          <SignInOAuthBlock providers={oauthProviders} />
          {oauthProviders.length > 0 && !passwordOnly && !passwordMode && (
            <SignInOr>{t('auth.signIn.orEmail')}</SignInOr>
          )}
        </>
      )}

      {passwordOnly ? (
        <SignInPasswordForm flow={signIn} />
      ) : flow === 'tabs' ? (
        <Suspense fallback={<SignInTabsFallback flow={signIn} />}>
          <SignInFormTabs flow={signIn} />
        </Suspense>
      ) : passwordMode ? (
        <>
          <SignInPasswordForm flow={signIn} />
          <button
            type="button"
            className="w-full text-center text-sm text-muted-foreground hover:text-foreground"
            onClick={() => setPasswordMode(false)}
          >
            {t('auth.signIn.useCode')}
          </button>
        </>
      ) : (
        <>
          <form
            onSubmit={signIn.codeSent ? signIn.handleCodeSubmit : handleEmailFirstPreSubmit}
            className="space-y-4"
          >
            <SignInEmailField flow={signIn} />
            {signIn.codeSent && <SignInCodeField flow={signIn} />}
            {/* Turnstile guards only code sending (the email-cost endpoint): code submission is
              * not guarded; password sign-in is not guarded by default, and when
              * turnstileOnPassword is on the password form renders its own widget instance.
              * Keep the widget mounted after the first send: the resend button needs a fresh token
              * once the cooldown ends. */}
            <TurnstileWidget
              ref={signIn.turnstileRef}
              onToken={signIn.setTurnstileToken}
              onExpire={signIn.clearTurnstileToken}
              onError={(msg) => signIn.setSendError(msg)}
            />
            <SignInCodeErrors flow={signIn} />
            <Button
              type="submit"
              className="w-full"
              disabled={
                !signIn.configReady ||
                (signIn.codeSent
                  ? signIn.loading || !signIn.email || !signIn.code
                  : signIn.sending ||
                    signIn.cooldown > 0 ||
                    !signIn.email ||
                    (signIn.turnstileRequired && !signIn.turnstileToken))
              }
            >
              {signIn.codeSent ? (
                signIn.loading ? (
                  <>
                    <Spinner aria-hidden="true" />
                    {kit.signInSubmitCode}
                  </>
                ) : (
                  kit.signInSubmitCode
                )
              ) : signIn.sending ? (
                <>
                  <Spinner aria-hidden="true" />
                  {signIn.sendButtonLabel}
                </>
              ) : (
                signIn.sendButtonLabel
              )}
            </Button>
          </form>
          <button
            type="button"
            className="w-full text-center text-sm text-muted-foreground hover:text-foreground"
            onClick={() => setPasswordMode(true)}
          >
            {t('auth.signIn.usePassword')}
          </button>
        </>
      )}

      {enableFedLogin && <SignInFedLogin />}
      <SignInLegal legal={legal} />
      <SignInFooterLinks flow={signIn} resetPath={effectiveResetPath} registerPath={effectiveRegisterPath} onRegister={onRegister} />
    </div>
  )
}

/**
 * Placeholder while the tabs sub-chunk downloads. Appears only on the client's first
 * frame for flow='tabs'; pre-rendered pages never reach it (tabs is incompatible with
 * render:'static', see file header).
 */
function SignInTabsFallback({ flow }: { flow: SignInFlow }) {
  return (
    <div className="space-y-4 pt-2" aria-busy="true">
      <div className="h-9 w-full rounded-lg bg-muted" />
      <SignInEmailField flow={flow} />
      <div className="h-9 w-full rounded-lg bg-muted" />
    </div>
  )
}
