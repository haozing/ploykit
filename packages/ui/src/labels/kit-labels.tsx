import { createContext, useContext, useMemo, type ReactNode } from 'react'

/**
 * Kit-level copy overrides (KitLabelsProvider) -- mechanism-level injection without introducing an i18n framework.
 *
 * The interface is deliberately kept **flat** (every key is a string or function leaf): so one shallow
 * spread `{ ...DEFAULT_KIT_LABELS, ...labels }` is a complete deep merge; function-valued keys
 * (workspaceCreatedToast / paginationTotal) are replaced wholesale, never concatenated.
 * All keys are optional -- pass some keys and the rest fall back to built-in English defaults (plan B
 * default language is en; zh products override keys back to Chinese via the labels prop / KitLabelsProvider).
 *
 * Resolution order (high -> low):
 *   component-level `labels` prop -> nearest KitLabelsProvider value -> DEFAULT_KIT_LABELS.
 * With nested Providers, the inner one overrides on top of the outer resolved values (unoverridden keys inherit the outer).
 */
export interface KitLabels {
  // ---- WorkspaceSwitcher ----
  /** Trigger button aria-label (default "Switch workspace"). */
  workspaceSwitcherAria?: string
  /** Trigger placeholder text when there is no current workspace (default "Select workspace"). */
  workspacePickerPlaceholder?: string
  /** Dropdown menu group heading (default "Workspaces"). */
  workspaceGroupLabel?: string
  /** "New workspace" menu item (default "New workspace"). */
  createWorkspace?: string
  /** Create panel input placeholder (default "Workspace name"). */
  workspaceNamePlaceholder?: string
  /** Create panel input aria-label (default "New workspace name"). */
  newWorkspaceNameAria?: string
  /** Create button in-progress copy (default "Creating..."). */
  creating?: string
  /** Create button copy (default "Create"). */
  create?: string
  /** Cancel button copy (default "Cancel"). */
  cancel?: string
  /** Fallback error copy when create fails (default "Failed to create workspace. Please try again later"). */
  createErrorFallback?: string
  /** Create success toast; function-valued key, argument is the workspace name (default `Workspace "${name}" created`). */
  workspaceCreatedToast?: (name: string) => string
  /** Quota-full guidance copy - prefix before the link (default "You've reached the workspace limit. Go to "). */
  quotaGuidancePrefix?: string
  /** Quota-full guidance - link text (default "Settings -> Billing"). */
  quotaGuidanceLinkText?: string
  /** Quota-full guidance copy - suffix after the link (default " to view plans and quotas"). */
  quotaGuidanceSuffix?: string
  /** Billing page href for the quota-full guidance (default /settings/workspace/billing; the component's billingHref prop takes precedence). */
  quotaBillingHref?: string

  // ---- DataTable ----
  /** Pagination total line; function-valued key (default `${total} items - page ${page} of ${pages}`). */
  paginationTotal?: (total: number, page: number, pages: number) => string
  /** Pagination bar loading copy (default "Loading..."). */
  paginationLoading?: string
  /** Previous page button (default "Previous page"). */
  previousPage?: string
  /** Next page button (default "Next page"). */
  nextPage?: string
  /** Stale page hint copy after paging (default "No data on this page. Go back to the previous page"). */
  emptyState?: string
  /** Rows-per-page selector aria-label (default "Rows per page"). */
  pageSizeAria?: string
  /** Rows-per-page options; function-valued key (default `${n} per page`). */
  pageSizeOption?: (n: number) => string

  // ---- SearchSelect (searchable single-select dropdown) ----
  /** Trigger empty-value placeholder (default "Select..."). */
  searchSelectPlaceholder?: string
  /** Search box placeholder inside the popup (default "Search..."). */
  searchSelectSearchPlaceholder?: string
  /** No matches copy (default "No matches"). */
  searchSelectEmpty?: string
  /** Clear selection button aria-label (default "Clear selection"). */
  searchSelectClear?: string

  // ---- DatePicker ----
  /** Empty-value placeholder (default "Pick a date"). */
  datePickerPlaceholder?: string
  /** Clear button aria-label (default "Clear date"). */
  datePickerClear?: string

  // ---- SecretModal ----
  /** Close button after ticking confirmation (default "I saved it"). */
  confirmSaved?: string
  /** Close button while unticked (default "Confirm you saved it first", disabled state). */
  confirmPending?: string

  // ---- UserMenu / SidebarUserMenu (absorbing the old UserMenuLabels, same fields and meaning) ----
  /** Account settings menu item (default "Account settings"). */
  accountSettings?: string
  /** Sign out menu item (default "Sign out"). */
  logout?: string
  /** Trigger button aria-label (default "User menu"). */
  userMenuAria?: string
  /** Toast when logout throws (default "Failed to sign out. Please try again on the sign-in page later"). */
  logoutFailedToast?: string

  // ---- Page (three-state kit: PageLoading / PageEmpty / PageError) ----
  /** PageLoading default copy (default "Loading..."; orkome adoption report #3 -- bilingual products
   *  using the kit three-state kit directly once leaked Chinese). */
  pageLoading?: string
  /** PageEmpty default copy (default "No data yet"). */
  pageEmpty?: string
  /** PageError retry button copy (default "Retry"). */
  pageRetry?: string

  // ---- SignInForm / SignInModal (sign-in form / sign-in modal) ----
  /** Email field label (default "Email"). */
  signInEmailLabel?: string
  /** Verification code field label (default "Verification code"). */
  signInCodeLabel?: string
  /** Password field label (default "Password"). */
  signInPasswordLabel?: string
  /** Send code button initial copy (default "Send"; "Sending..." / "Resend" states are built into the component). */
  sendCode?: string
  /** Cooldown button copy; function-valued key (default `Resend (${seconds}s)`). */
  resendWithCooldown?: (seconds: number) => string
  /** Verification-code sign-in tab (default "Verification code"). */
  signInCodeTab?: string
  /** Password sign-in tab (default "Password"). */
  signInPasswordTab?: string
  /** Verification-code mode submit button (default "Sign in"). */
  signInSubmitCode?: string
  /** Password mode submit button (default "Sign in"). */
  signInSubmitPassword?: string
  /** Forgot password link (default "Forgot password?"). */
  signInForgotPassword?: string
  /** Create account link (default "Create account"). */
  signInCreateAccount?: string
  /** Automatic legal line rendered when termsUrl + privacyUrl are both set; function-valued key returning ReactNode
   *  (default "By signing in, you agree to the Terms of Service and Privacy Policy" link line).
   *  SignInForm's legalNote prop takes precedence over this key. */
  signInLegalNote?: (termsUrl: string, privacyUrl: string) => ReactNode
}

/** Built-in default copy (literal English for plan B's default language en). Deliberately not wired to the i18n dictionary --
 *  this module is the "product override mechanism" and stays pure; zh products use the labels prop / KitLabelsProvider
 *  to override the keys they need back to Chinese (or any language). */
export const DEFAULT_KIT_LABELS = {
  workspaceSwitcherAria: 'Switch workspace',
  workspacePickerPlaceholder: 'Select workspace',
  workspaceGroupLabel: 'Workspaces',
  createWorkspace: 'New workspace',
  workspaceNamePlaceholder: 'Workspace name',
  newWorkspaceNameAria: 'New workspace name',
  creating: 'Creating…',
  create: 'Create',
  cancel: 'Cancel',
  createErrorFallback: 'Failed to create workspace. Please try again later',
  workspaceCreatedToast: (name: string) => `Workspace "${name}" created`,
  quotaGuidancePrefix: "You've reached the workspace limit. Go to ",
  quotaGuidanceLinkText: 'Settings → Billing',
  quotaGuidanceSuffix: ' to view plans and quotas',
  quotaBillingHref: '/settings/workspace/billing',

  paginationTotal: (total: number, page: number, pages: number) => `${total} items · page ${page} of ${pages}`,
  paginationLoading: 'Loading…',
  previousPage: 'Previous page',
  nextPage: 'Next page',
  emptyState: 'No data on this page. Go back to the previous page',
  pageSizeAria: 'Rows per page',
  pageSizeOption: (n: number) => `${n} per page`,

  searchSelectPlaceholder: 'Select…',
  searchSelectSearchPlaceholder: 'Search…',
  searchSelectEmpty: 'No matches',
  searchSelectClear: 'Clear selection',

  datePickerPlaceholder: 'Pick a date',
  datePickerClear: 'Clear date',

  confirmSaved: 'I saved it',
  confirmPending: 'Confirm you saved it first',

  accountSettings: 'Account settings',
  logout: 'Sign out',
  userMenuAria: 'User menu',
  logoutFailedToast: 'Failed to sign out. Please try again on the sign-in page later',

  pageLoading: 'Loading…',
  pageEmpty: 'No data yet',
  pageRetry: 'Retry',

  signInEmailLabel: 'Email',
  signInCodeLabel: 'Verification code',
  signInPasswordLabel: 'Password',
  sendCode: 'Send',
  resendWithCooldown: (seconds: number) => `Resend (${seconds}s)`,
  signInCodeTab: 'Verification code',
  signInPasswordTab: 'Password',
  signInSubmitCode: 'Sign in',
  signInSubmitPassword: 'Sign in',
  signInForgotPassword: 'Forgot password?',
  signInCreateAccount: 'Create account',
  signInLegalNote: (termsUrl: string, privacyUrl: string) => (
    <>
      By signing in, you agree to the{' '}
      <a href={termsUrl} target="_blank" rel="noopener noreferrer" className="text-primary hover:underline">Terms of Service</a>
      {' '}and{' '}
      <a href={privacyUrl} target="_blank" rel="noopener noreferrer" className="text-primary hover:underline">Privacy Policy</a>
    </>
  ),
} satisfies Required<KitLabels>

const KitLabelsContext = createContext<Required<KitLabels> | null>(null)

/** Per-key override: skips undefined (explicitly passing undefined does not clear the lower layer, equivalent to the old `??` fallback).
 *  Flat interface + wholesale replacement of function-valued keys -> no deep merge needed. Shared by the Provider and
 *  UserMenu prop>provider merging so both share the same semantics. */
export function applyKitLabelOverrides(base: Required<KitLabels>, labels: KitLabels | undefined): Required<KitLabels> {
  if (!labels) return base
  const out = { ...base }
  for (const key of Object.keys(labels) as (keyof KitLabels)[]) {
    const value = labels[key]
    if (value !== undefined) (out as Record<string, unknown>)[key] = value
  }
  return out
}

/**
 * Kit-level copy Provider: one labels object overrides every integrated component
 * (WorkspaceSwitcher / DataTable / SecretModal / UserMenu / SidebarUserMenu /
 * Page three-state kit). Component-level `labels` props (e.g. UserMenu's UserMenuLabels) still take precedence
 * over this Provider.
 *
 * `labels` may pass only some keys; the rest fall back to defaults. With nested Providers the inner one overrides on top of
 * the outer's already-resolved values (unoverridden keys inherit the outer, rather than resetting to defaults).
 */
export function KitLabelsProvider({ labels, children }: {
  labels?: KitLabels
  children: ReactNode
}) {
  const parent = useContext(KitLabelsContext)
  const value = useMemo(
    () => applyKitLabelOverrides(parent ?? DEFAULT_KIT_LABELS, labels),
    [parent, labels],
  )
  return <KitLabelsContext.Provider value={value}>{children}</KitLabelsContext.Provider>
}

/** Read the fully resolved kit copy: returns the built-in defaults when no Provider is mounted (Provider-safe). */
export function useKitLabels(): Required<KitLabels> {
  return useContext(KitLabelsContext) ?? DEFAULT_KIT_LABELS
}
