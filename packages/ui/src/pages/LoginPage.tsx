/**
 * LoginPage -- AuthShell wrapper + SignInForm (a thin shell since #30).
 *
 * All sign-in flow logic (cooldown/submit/OAuth/redirect guard/copy) has been extracted to
 * auth/SignInForm: this page only handles AuthShell wrapping and prop passthrough, with every
 * existing prop semantic unchanged (including loginRedirectTarget defaulting to /app).
 * For a modal shape (full-page hard navigation on success, #24), use auth/SignInModal.
 */
import { AuthShell } from '../layouts/AuthShell'
import { SignInForm, loginRedirectTarget, type SignInFormProps } from '../auth/SignInForm'

export type { OAuthProviderOption } from '../auth/SignInForm'

export interface LoginPageProps extends SignInFormProps {}

export { loginRedirectTarget }

export function LoginPage(props: LoginPageProps) {
  return (
    <AuthShell>
      <SignInForm {...props} />
    </AuthShell>
  )
}
