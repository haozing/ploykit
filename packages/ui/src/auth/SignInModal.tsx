/**
 * SignInModal -- sign-in modal (#30): Dialog shell + embedded SignInForm.
 *
 * Warning: on success it performs a full-page hard navigation by default (lesson from #24):
 * in-page sign-in once left stale CSRF state around; the client self-heal (single-flight +
 * reload fallback) is a fuse, not a license -- the established default for modal sign-in is
 * `window.location.assign(redirectTarget)` on success, never reusing in-page soft navigation.
 * Only when the consumer explicitly passes `onSuccess` do we honor its soft handling (in that
 * case CSRF self-healing is covered by the @ploykit/hooks client layer).
 *
 * Interaction: X close / Esc / backdrop click all call onOpenChange(false); focus trapping and
 * stacking come from the kit Dialog (@base-ui/react) primitives.
 */
import type { ReactNode } from 'react'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '../components/ui/dialog'
import { SignInForm, loginRedirectTarget, type OAuthProviderOption } from './SignInForm'
import { hardNavigate } from './hard-navigate'
import { useLocation } from '../router'
import { useT } from '../i18n'

export interface SignInModalProps {

  resetPath?: string

  registerPath?: string

  /**
   * Register callback ([2026-11-13 modal shape]: in modal scenarios, clicking "Create account"
   * must not navigate the whole page away -- the sign-in modal closes and consumer state is
   * lost). Passed = the footer link becomes a button triggering this callback (the register
   * form / second modal is the consumer's call); omitted = keep the current <a href> full-page
   * navigation.
   */
  onRegister?: () => void

  oauthProviders?: OAuthProviderOption[]

  /**
   * Custom third-party sign-in area (same semantics as SignInForm.renderOAuth): when non-empty,
   * replaces the whole default OAuth button region and divider. For branded sign-in entries
   * (official marks + English copy).
   */
  renderOAuth?: ReactNode

  enableFedLogin?: boolean

  /** Pure password shape (same semantics as SignInForm). */
  passwordOnly?: boolean

  /** Password sign-in with human verification (same semantics as SignInForm.turnstileOnPassword, off by default). */
  turnstileOnPassword?: boolean

  /**
   * Success callback. **Omitted = default full-page hard navigation** to the redirect target
   * (location.state.from, same guard as loginRedirectTarget, default /app); passed = fully
   * takes over success semantics and the component performs no navigation.
   */
  onSuccess?: () => void

  /** Modal title (default "Sign in"; also used as DialogTitle for screen-reader orientation). */
  title?: string

  /** Modal subtitle. */
  description?: string

  /** Legal notice line (same semantics as SignInForm.legalNote: passing it replaces the automatic legal line). */
  legalNote?: ReactNode

  /** Terms of Service link (the automatic legal line renders when both this and privacyUrl are set). */
  termsUrl?: string

  /** Privacy Policy link (the automatic legal line renders when both this and termsUrl are set). */
  privacyUrl?: string

  /** Form shape (same semantics as SignInForm.flow): 'tabs' | 'email-first'. */
  flow?: 'tabs' | 'email-first'

  open: boolean

  onOpenChange: (open: boolean) => void

  /** DialogContent width tier (default 'sm', the historical modal look). */
  size?: 'sm' | 'md' | 'lg' | 'xl'
}

export function SignInModal({
  resetPath,
  registerPath,
  onRegister,
  oauthProviders = [],
  renderOAuth,
  enableFedLogin = false,
  passwordOnly = false,
  turnstileOnPassword = false,
  onSuccess,
  title,
  description,
  legalNote,
  termsUrl,
  privacyUrl,
  flow = 'email-first',
  open,
  onOpenChange,
  size = 'sm',
}: SignInModalProps) {
  const t = useT() // i18n (plan B): default title comes from the dictionary; the title prop takes precedence
  const modalTitle = title ?? t('auth.signIn.title')
  // Full-page hard navigation target: same guard as soft navigation (same-site relative paths only).
  // Note: read location.state independently here -- cannot reuse the form's internal soft-navigation succeed.
  const from = loginRedirectTarget(
    (useLocation().state as { from?: unknown } | null)?.from,
  )

  // onSuccess not passed: success -> full-page hard navigation (#24); onOpenChange(false) needs no
  // callback -- the page is about to unmount entirely. If passed: success semantics belong wholly to the consumer, and the component performs zero navigation.
  const handleSuccess = onSuccess ?? (() => { hardNavigate(from) })

  // translate="no" (defense from audit §3.5-2): browser translation extensions inject nodes
  // into the modal DOM and once caused removeChild exceptions during the Send code phase.
  // Mounting on the DialogContent root exempts the whole subtree (title/form/error copy)
  // from machine translation (a standard HTML attribute; built-in Chrome/Edge and mainstream extensions respect it and skip injection).
  // Warning: this comment must stay outside JSX -- written inside <Dialog> children it would
  // be treated as JSXText and rendered verbatim onto the page (2026-12-18 homepage nav leak regression).
  return (
    <Dialog
      open={open}
      // Normalize to (open: boolean) => void: the base-ui primitive passes eventDetails as a second arg
      onOpenChange={(o) => onOpenChange(o)}
    >
      <DialogContent size={size} translate="no">
        <DialogHeader>
          <DialogTitle>{modalTitle}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        <SignInForm
          resetPath={resetPath}
          registerPath={registerPath}
          onRegister={onRegister}
          oauthProviders={oauthProviders}
          renderOAuth={renderOAuth}
          enableFedLogin={enableFedLogin}
          passwordOnly={passwordOnly}
          turnstileOnPassword={turnstileOnPassword}
          onSuccess={handleSuccess}
          title={modalTitle}
          description={description}
          legalNote={legalNote}
          termsUrl={termsUrl}
          privacyUrl={privacyUrl}
          flow={flow}
          showHeading={false}
        />
      </DialogContent>
    </Dialog>
  )
}
