/**
 * AdminSignInPage -- admin-only sign-in gate (#31): packages the "separate admin sign-in" recipe into
 * a page component configured by one line of props.
 *
 * Recipe (assembled entirely from existing SignInForm props; this component adds no sign-in logic):
 *   - passwordOnly: pure password shape, no verification-code tab (admin side does not send consumption codes);
 *   - no registerPath (pass an empty string to suppress SignInForm's '/register' default):
 *     the "Create account" entry disappears -- admin accounts are privilege-granted (is_platform_admin),
 *     not self-registered;
 *   - resetPath optional: omitted by default (admin password resets usually go through an out-of-band flow);
 *     the "Forgot password?" link renders only when passed;
 *   - sober copy: default "Admin Console / Authorized personnel only", no marketing chrome,
 *     no OAuth, no enterprise sign-in slot;
 *   - full-page hard navigation on success (#24 lesson, same established default as SignInModal):
 *     if the deep-link state.from is valid go back to it, otherwise land on adminPath (default '/admin').
 *     Products point AdminShell's loginPath at this route (e.g. '/admin/login') to complete the wiring.
 *
 * Identity system is not split: same user table, same session, is_platform_admin privilege gap unchanged --
 * only the facade and route are separate (the real security substance is 2FA and short sessions, see the
 * admin 2FA enforcement entry in docs/ROADMAP.md; this page is where the policy lands).
 */
import { SignInForm, loginRedirectTarget } from '../../auth/SignInForm'
import { hardNavigate } from '../../auth/hard-navigate'
import { useLocation } from '../../router'
import { useT } from '../../i18n'

export interface AdminSignInPageProps {
  /** Fallback destination after sign-in (when deep-link state.from is missing/invalid). Default '/admin'. */
  adminPath?: string

  /** "Forgot password?" link; not rendered by default (admin resets usually out-of-band); shown only when passed. */
  resetPath?: string

  /** Gate title. Defaults to dictionary admin.signIn.defaultTitle (en 'Admin Console'). */
  title?: string

  /** Gate subtitle. Defaults to dictionary admin.signIn.defaultDescription. */
  description?: string

  /**
   * Admin password sign-in human verification (off by default). Requires the product to guard POST /auth/login
   * on the server (identityhttp.Deps.LoginGuard, e.g. webx.Turnstile) -- both sides on together.
   * The admin gate is a privileged door and pure-password products should especially enable it: when accounts are
   * provisioned by admins there is no code flow to guard this door, so password spraying can only be blocked by
   * human verification and rate limiting.
   */
  turnstileOnPassword?: boolean
}

export function AdminSignInPage({
  adminPath = '/admin',
  resetPath,
  title,
  description,
  turnstileOnPassword = false,
}: AdminSignInPageProps) {
  const t = useT()
  // Redirect target uses the same guard as soft navigation: state.from from AdminShell's unauthenticated redirect
  // (e.g. '/admin/users') is used when valid; a direct visit lands on adminPath.
  const from = loginRedirectTarget(
    (useLocation().state as { from?: unknown } | null)?.from,
    adminPath,
  )

  return (
    <div className="flex min-h-svh w-full items-center justify-center bg-background p-6 md:p-10">
      <div className="w-full max-w-sm">
        <SignInForm
          passwordOnly
          registerPath=""
          resetPath={resetPath ?? ''}
          turnstileOnPassword={turnstileOnPassword}
          onSuccess={() => hardNavigate(from)}
          title={title ?? t('admin.signIn.defaultTitle')}
          description={description ?? t('admin.signIn.defaultDescription')}
        />
      </div>
    </div>
  )
}
