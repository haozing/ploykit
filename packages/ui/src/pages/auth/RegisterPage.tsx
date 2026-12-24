
import { useRef, useState } from 'react';
// zod/mini: the register page is the only public page in the site with a validation schema; full zod would drag the entire
// classic API surface (~39KB gzip) into every visitor's first bundle. mini carries only the core validator +
// explicit check composition, same rules at about one tenth the size; the error object shape matches
// (`_zod.traits` carries `$ZodError`), so useZodForm's resolver needs no change.
import * as z from 'zod/mini';
import { AuthShell } from '../../layouts/AuthShell';
import { FormField } from '../../components/FormField';
import { PasswordField } from '../../components/PasswordField';
import { Button } from '../../components/ui/button';
import { Input } from '../../components/ui/input';
import { FieldDescription, FieldSeparator } from '../../components/ui/field';
import { Spinner } from '../../components/ui/spinner';
import { Alert, AlertDescription } from '../../components/ui/alert';
import { TurnstileWidget, type TurnstileWidgetHandle } from '../../auth/TurnstileWidget';
import { useAuth } from '@ploykit/hooks';
import { useSiteConfig } from '@ploykit/hooks';
import { useZodForm } from '@ploykit/hooks';
import { apiErrorMessage } from '../../lib/api-error';
import { postTurnstileProtected, turnstileSiteKey } from '../../lib/turnstile';
import { passwordKinds, passwordSchema } from '../../lib/password-schema';
import { toast } from '../../components/toast';
import { useT, t as tt } from '../../i18n';
import type { PKUser } from '@ploykit/hooks';

// Password strength rules live in lib/password-schema: shared by the reset password page and the settings area's
// change-password page; keeping them here would drag the whole register page component into the settings chunk.
export { passwordSchema };

// Validation copy resolves the dictionary lazily via error map (i18n plan B): t is called at parse time; pure function tests
// (no Provider) get the en default. password field strength copy comes from lib/password-schema
// (shared lib, not in the g7 shard, kept as-is).
export const registerSchema = z.object({

  email: z.string().check(
    z.minLength(1, { error: () => tt('auth.register.emailRequired') }),
    z.maxLength(254, { error: () => tt('auth.register.emailTooLong') }),
    z.email({ error: () => tt('auth.register.emailInvalid') }),
  ),
  password: passwordSchema,

  display_name: z.optional(z.string().check(
    z.trim(),
    z.maxLength(100, { error: () => tt('auth.register.nameTooLong') }),
  )),
});

export type RegisterForm = z.infer<typeof registerSchema>;

export interface RegisterPageProps {
  
  onSuccess?: () => void;
  
  loginPath?: string;
  title?: string;
  description?: string;
}

export function RegisterPage({
  onSuccess,
  loginPath = '/login',
  title,
  description,
}: RegisterPageProps) {
  const { refresh } = useAuth();
  const t = useT(); // i18n (plan B): default title comes from the dictionary; the title prop takes precedence
  const pageTitle = title ?? t('auth.register.title');

  const { data: siteCfg, isPending: configPending, isError: configError, refetch: refetchConfig } = useSiteConfig();
  const configReady = configPending !== true && configError !== true;
  const configFailed = configError === true;
  const inviteOnly = siteCfg?.allow_signup === '0';
  // Turnstile: enabled only when /config returns a non-empty site key (products without it render the whole widget
  // null, and form behavior is exactly as before this batch). Token one-time; reset for a new challenge after
  // failed submission.
  const turnstileRequired = turnstileSiteKey(siteCfg) !== null;
  const [turnstileToken, setTurnstileToken] = useState<string | null>(null);
  const turnstileRef = useRef<TurnstileWidgetHandle>(null);
  const [submitting, setSubmitting] = useState(false);
  const [serverError, setServerError] = useState<string | null>(null);

  const form = useZodForm<RegisterForm>({
    schema: registerSchema,
    defaultValues: { email: '', password: '', display_name: '' },
  });

  const handleSubmit = form.handleSubmit(async (values) => {
    if (!configReady) return;
    setServerError(null);
    setSubmitting(true);
    try {
      const body: { email: string; password: string; display_name?: string } = {
        email: values.email,
        password: values.password,
      }
      if (values.display_name?.trim()) body.display_name = values.display_name.trim()
      await postTurnstileProtected<{ user: PKUser; expires_at: string }>(
        '/auth/register',
        body,
        turnstileToken,
      )
      await refresh();
      toast.success(t('auth.register.successToast'));
      if (onSuccess) onSuccess();
      else window.location.href = '/app';
    } catch (e) {
      const msg = apiErrorMessage(e, t('auth.register.failed'));
      setServerError(msg);
      toast.error(msg);
      // One-time token: never reuse on any failure (including 400 E_TURNSTILE); reset the challenge.
      if (turnstileRequired) {
        setTurnstileToken(null);
        turnstileRef.current?.reset();
      }
    } finally {
      setSubmitting(false);
    }
  });

  const pw = form.watch('password') ?? '';
  const kinds = passwordKinds(pw);

  return (
    <>
      {inviteOnly && (
        <div className="fixed inset-x-0 top-0 z-50 border-b border-primary/25 bg-primary/10 px-4 py-2 text-center text-sm text-primary">
          {t('auth.register.inviteOnly')}
        </div>
      )}
      <AuthShell footer={<span>{t('auth.register.legalNote')}</span>}>
        <form onSubmit={handleSubmit} className="flex flex-col gap-6">
          <div className="flex flex-col items-center gap-1 text-center">
            <h1 className="text-2xl font-bold">{pageTitle}</h1>
            {description && (
              <p className="text-sm text-balance text-muted-foreground">
                {description}
              </p>
            )}
          </div>

          <FormField
            label={t('auth.register.emailLabel')}
            error={form.formState.errors.email?.message}
            htmlFor="reg-email"
          >
            <Input
              id="reg-email"
              type="email"
              placeholder="you@example.com"
              autoComplete="email"
              {...form.register('email')}
            />
          </FormField>

          <FormField
            label={t('auth.register.passwordLabel')}
            error={form.formState.errors.password?.message}
            htmlFor="reg-password"
          >
            <PasswordField
              id="reg-password"
              placeholder={t('auth.register.passwordPlaceholder')}
              autoComplete="new-password"
              {...form.register('password')}
            />
            {pw.length > 0 && (
              <FieldDescription>
                {t('auth.register.kinds', {
                  upper: /[A-Z]/.test(pw) ? '✓' : '—',
                  lower: /[a-z]/.test(pw) ? '✓' : '—',
                  digit: /[0-9]/.test(pw) ? '✓' : '—',
                  symbol: /[^0-9a-zA-Z]/.test(pw) ? '✓' : '—',
                  kinds,
                })}
              </FieldDescription>
            )}
          </FormField>

          <FormField
            label={t('auth.register.nameLabel')}
            error={form.formState.errors.display_name?.message}
            htmlFor="reg-name"
          >
            <Input
              id="reg-name"
              type="text"
              maxLength={100}
              placeholder={t('auth.register.namePlaceholder')}
              {...form.register('display_name')}
            />
          </FormField>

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

          {serverError && (
            <p role="alert" className="text-sm text-destructive">
              {serverError}
            </p>
          )}

          <TurnstileWidget
            ref={turnstileRef}
            onToken={setTurnstileToken}
            onExpire={() => setTurnstileToken(null)}
            onError={(msg) => setServerError(msg)}
          />

          <Button type="submit" disabled={!configReady || submitting || (turnstileRequired && !turnstileToken)}>
            {submitting ? (
              <>
                <Spinner aria-hidden="true" />
                {t('auth.register.submitting')}
              </>
            ) : (
              t('auth.register.submit')
            )}
          </Button>

          <FieldSeparator>{t('auth.register.hasAccount')}</FieldSeparator>
          <Button
            type="button"
            variant="outline"
            onClick={() => {
              window.location.href = loginPath;
            }}
          >
            {t('auth.register.signIn')}
          </Button>
        </form>
      </AuthShell>
    </>
  );
}
