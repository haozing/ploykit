import { Button } from '../components/ui/button'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '../components/ui/tabs'
import { Spinner } from '../components/ui/spinner'
import { SignInCodeErrors, SignInCodeField, SignInEmailField, SignInPasswordForm } from './sign-in-parts'
import { TurnstileWidget } from './TurnstileWidget'
import type { SignInFlow } from './useSignInFlow'

/**
 * Two-tab sign-in shape (code / password equally weighted).
 *
 * **Separate module for code splitting**: the Base UI Tabs primitive + composition
 * mechanism is ~6.6KB gzip, and products using only email-first or password-only should
 * not pay for it. SignInForm dynamically imports this file only when `flow === 'tabs'`,
 * so products that don't use tabs have no tabs in their chunk at all.
 *
 * When tabs is still used: internal tools / returning-user scenarios where passwords are
 * the norm and users know they have one. Storefront sign-in for new visitors should prefer
 * `email-first` -- one less choice, a single input on the first screen (mainstream shape).
 */
export default function SignInFormTabs({ flow }: { flow: SignInFlow }) {
  return (
    <Tabs defaultValue="code">
      <TabsList className="w-full">
        <TabsTrigger value="code">{flow.kit.signInCodeTab}</TabsTrigger>
        <TabsTrigger value="password">{flow.kit.signInPasswordTab}</TabsTrigger>
      </TabsList>

      <TabsContent value="code">
        <form onSubmit={flow.handleCodeSubmit} className="space-y-4 pt-2">
          <SignInEmailField flow={flow} />
          <SignInCodeField flow={flow} />
          {/* Turnstile guards only code sending (the send/resend button on the code tab). The
            * password tab is unguarded by default; when the product enables
            * turnstileOnPassword (matching server Deps.LoginGuard), SignInPasswordForm
            * renders the password form's own widget instance. */}
          <TurnstileWidget
            ref={flow.turnstileRef}
            onToken={flow.setTurnstileToken}
            onExpire={flow.clearTurnstileToken}
            onError={(msg) => flow.setSendError(msg)}
          />
          <SignInCodeErrors flow={flow} />
          <Button type="submit" className="w-full" disabled={!flow.configReady || !flow.codeSent || flow.loading || !flow.email || !flow.code}>
            {flow.loading ? (
              <>
                <Spinner aria-hidden="true" />
                {flow.kit.signInSubmitCode}
              </>
            ) : (
              flow.kit.signInSubmitCode
            )}
          </Button>
        </form>
      </TabsContent>

      <TabsContent value="password">
        <SignInPasswordForm flow={flow} />
      </TabsContent>
    </Tabs>
  )
}
