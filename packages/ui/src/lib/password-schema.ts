import * as z from 'zod/mini'
import { t } from '../i18n'

/**
 * Single source of truth for password strength rules.
 *
 * Why a separate module instead of living in RegisterPage: this schema has three consumers
 * (register page, reset password page, account security page change password), and the account
 * security page belongs to the **settings area**, with no page-level relation to the register
 * page. Importing the schema from RegisterPage would drag the entire register page component
 * (form, AuthShell, button stack) into the settings area's chunk -- paying a whole page's size
 * for one pure validation rule. Once extracted, the only thing the three consumers share is
 * the rule itself.
 *
 * Rules align with server identity/domain/rules.go PasswordOK: min/max length both count UTF-8
 * bytes (10..128; Go's len(string) is bytes), and at least three of upper/lower/digit/symbol
 * must be present.
 *
 * Validation messages go through i18n (g8 shard lib.password.*): error is passed as a function
 * (zod error map) rather than a string -- the message is evaluated at safeParse time and follows
 * module-level t()'s current language (en by default; zh products mounting UiLangProvider need no
 * schema rebuild).
 */

export function passwordKinds(pw: string): number {
  let kinds = 0
  if (/[0-9]/.test(pw)) kinds++
  if (/[a-z]/.test(pw)) kinds++
  if (/[A-Z]/.test(pw)) kinds++
  if (/[^0-9a-zA-Z]/.test(pw)) kinds++
  return kinds
}

export const passwordSchema = z.string().check(
  z.refine(
    (pw) => new TextEncoder().encode(pw).length >= 10,
    { error: () => t('lib.password.min') },
  ),
  z.refine(
    (pw) => new TextEncoder().encode(pw).length <= 128,
    { error: () => t('lib.password.maxBytes') },
  ),
  z.refine(
    (pw) => passwordKinds(pw) >= 3,
    { error: () => t('lib.password.kinds') },
  ),
)
