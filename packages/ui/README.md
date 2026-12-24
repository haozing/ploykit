# @ploykit/ui

React front-end shell: default pages + components. Logic and state live in [hooks](../hooks) and [client](../client); this package is their rendering layer.

| Package | Contents |
|---|---|
| `@ploykit/ui` | component shell, default pages, global composition components (this package) |
| `@ploykit/hooks` | `PloykitProvider` + headless hooks (auth/workspace/billing) |
| `@ploykit/client` | typed API client + CSRF (the base under hooks) |

Dependency direction: ui → hooks → client. Peer deps: `react` 19 / `react-dom` 19 / `@tanstack/react-query` 5 / `@tanstack/react-router` 1.x / `tailwindcss` 4 (`tw-animate-css` is installed with this package's dependencies, consumers need not install it separately). Output is ESM (extensionless relative imports, resolved by a bundler such as vite/esbuild).

## Styling setup (required reading for standalone consumers)

Add **one line** to your CSS entry:

```css
@import "tailwindcss";
@import "@ploykit/ui/tailwind.css";
```

`@ploykit/ui/tailwind.css` already covers two things; do not duplicate them yourself:

1. **`tw-animate-css`** -- enter/exit animations for every overlay (Select / Popover / Sheet / Dialog / Combobox / Tooltip). Without it, Base UI never receives `animationend`, and **closed overlays stay in the DOM forever and swallow clicks**, with no error (risk-engine field report 2026-10-21).
2. **`@source` source registration** -- Tailwind v4 auto-scanning skips node_modules; this line brings framework component class names into the output.

You still need to provide the full shadcn semantic tokens in your consumer CSS (`--background`/`--primary`/... plus `@theme inline` mappings) and ploykit's extended `--success` / `--warning`; see the Token contract section of `docs/dev-environment.md`.

## Quick start

```tsx
import { AppProviders } from '@ploykit/ui'
import { useAuth, useLogin, useApi } from '@ploykit/hooks'
import { LoginPage } from '@ploykit/ui'

// App root: one layer wraps everything (PloykitProvider > ConfirmProvider > Toaster three-layer composition)
<AppProviders>
  <App />
</AppProviders>

// Pass through when you already have a QueryClient (otherwise a default QueryClient is created internally)
<AppProviders queryClient={queryClient}>...</AppProviders>

// Data hooks always come from @ploykit/hooks
const { user, loading } = useAuth()
const api = useApi()

// Default pages come from @ploykit/ui
<Route path="/login" element={<LoginPage />} />
```

Equivalent manual three-layer mounting (for when you need to insert a custom Provider layer):

```tsx
import { PloykitProvider } from '@ploykit/hooks'
import { ConfirmProvider, Toaster } from '@ploykit/ui'

<PloykitProvider queryClient={queryClient}>
  <ConfirmProvider>
    <App />
    <Toaster />
  </ConfirmProvider>
</PloykitProvider>
```

To reuse a global QueryClient instance, create `new QueryClient()` yourself and pass it via `queryClient` to `PloykitProvider`. Default QueryClient behavior: `staleTime` 30s, no retry on 4xx, no refetch on window focus.

## On-demand imports and route lazy loading

The root entry `@ploykit/ui` is a convenience barrel that puts all pages/layouts/components into one dependency graph. **When a product splits chunks per route, pages should use subpath imports**; otherwise the page chunk drags the whole barrel (and entry-only modules) back in, forming an `entry -> page` (dynamic) and `page -> entry` (static) cycle, and TanStack lazy routes stay pending forever.

```tsx
// Entry / layout: take only the modules you need
import { AppProviders } from '@ploykit/ui/AppProviders'
import { AppShell } from '@ploykit/ui/layouts/AppShell'
import { Button } from '@ploykit/ui/components/ui/button'

// Route pages: subpath + lazyRouteComponent
import { lazyRouteComponent } from '@tanstack/react-router'

const LoginPage = lazyRouteComponent(
  () => import('@ploykit/ui/pages/LoginPage'),
  'LoginPage',
)
const UsersPage = lazyRouteComponent(
  () => import('@ploykit/ui/pages/admin/UsersPage'),
  'UsersPage',
)
```

Available public subpaths:

| Prefix | Contents |
|---|---|
| `@ploykit/ui/pages/*` | default pages (including `pages/admin/*`, `pages/account/*`, `pages/auth/*`, `pages/workspace/*`) |
| `@ploykit/ui/layouts/*` | `AppShell` / `AuthShell` / `SettingsShell` |
| `@ploykit/ui/components/*` | business components; `components/ui/*` are shadcn base components |
| `@ploykit/ui/auth/*` | sign-in form/modal/Turnstile etc. (per-file exports) |
| `@ploykit/ui/lib/*` | `cn` / `api-error` / `turnstile` and other utilities |
| `@ploykit/ui/labels/*`, `@ploykit/ui/i18n` | copy and language |
| `@ploykit/ui/router` | router adapter layer |
| `@ploykit/ui/AppProviders` | global Provider composition |

Chunk grouping strategy (React/lucide/shared modules) is provided uniformly by [`@ploykit/vite`](../vite); do not hand-write `id.includes('react')` in consumers.

## Router adapter layer `@ploykit/ui/router`

Router primitives inside `@ploykit/ui` are imported uniformly from the adapter layer (never directly from `@tanstack/react-router`). Products can also reuse it via the public subpath, avoiding re-learning TanStack's semantic differences in every project:

```tsx
import { Link, useNavigate, useParams, useLocation, useSearchParamsCompat } from '@ploykit/ui/router'
```

| react-router | Native TanStack | `@ploykit/ui/router` |
|---|---|---|
| `useParams()` | `useParams({ strict: false })` (no-arg call is TS2554) | `useParams()` → `Record<string, string \| undefined>` |
| `<Navigate state={x} />` | `state` is typed `ParsedHistoryState` (often needs an `as never` assertion) | no `Navigate` component; use `useNavigate({ to, state })`; `state: unknown`, pass a plain object |
| `useLocation().search` is a `'?a=1'` string | `location.search` is an object (concatenating yields `[object Object]`) | `useLocation()` normalized: `search` is a string with `?`, `hash` has no `#` |
| `navigate('/x')` returns synchronously | returns a `Promise` | the adapter still returns a `Promise` (write `void navigate('/x')` when the result is unused) |
| `useSearchParams()` | no such API (different search-state model) | `useSearchParamsCompat()`: full `[URLSearchParams, setSearchParams]` tuple, with functional updates and `{ replace }` |

### Serialization contract

When the host app calls `createRouter` itself, it **must** pass `rawStringifySearch` / `rawParseSearch` (both exported by `@ploykit/ui/router` and `@ploykit/runtime/router-tanstack`):

```tsx
import { createRouter } from '@tanstack/react-router'
import { rawStringifySearch, rawParseSearch } from '@ploykit/ui/router'

const router = createRouter({
  routeTree,
  stringifySearch: rawStringifySearch,
  parseSearch: rawParseSearch,
})
```

By default TanStack JSON-encodes pure numeric strings again (`?page=2` → `?page=%222%22`); only with this pair of raw-string serializers can `useSearchParamsCompat` read and write react-router-shaped URLs. `RouterTestHarness` includes this pair by default.

### Test mounting

`RouterTestHarness` mounts a real router context with in-memory history (any path renders `children`):

```tsx
import { RouterTestHarness } from '@ploykit/ui/router'

render(
  <RouterTestHarness initialEntries={['/app?page=2']}>
    <ComponentUnderTest />
  </RouterTestHarness>,
)
await act(async () => {}) // First render is async: flush with act / waitFor before asserting
await waitFor(() => expect(screen.getByText('...')).toBeInTheDocument())
```

## Global Provider list

| Provider | Imported from | Responsibility |
|---|---|---|
| `PloykitProvider` | `@ploykit/hooks` | auth session (`/auth/me`) + current workspace context + react-query `QueryClientProvider` |
| `ConfirmProvider` | `@ploykit/ui` | provides the Promise-based confirmation dialog `useConfirm()` |
| `Toaster` | `@ploykit/ui` | sonner notification rendering (top-right by default, richColors; `toast.error` duration 8s) |

Symptoms when missing:

- Missing `PloykitProvider`: `useAuth` / `useWorkspace` / `useApi` etc. throw `must be used within PloykitProvider` immediately.
- Missing `ConfirmProvider`: `useConfirm()` throws `useConfirm must be used within ConfirmProvider` immediately (fail-fast; older versions silently returned `false`, causing "clicked and nothing happened with no error", now removed).
- Missing `Toaster`: no error, but all `toast()` calls show no visible feedback.

The three Providers do not depend on one another; the nesting order in `AppProviders` is only convention. Mounting them at the outermost layer is recommended so pre-login pages can also use `useConfirm` / `toast`.

## kit copy overrides (KitLabelsProvider)

Kit components ship with built-in default copy. When a product targets non-English users, there is no need to pass props component by component -- mount one `KitLabelsProvider` at the app root (or the signed-in subtree), and one labels object overrides every integrated component (`WorkspaceSwitcher` / `DataTable` / `SecretModal` / `UserMenu` / `SidebarUserMenu`):

```tsx
import { KitLabelsProvider } from '@ploykit/ui'

<KitLabelsProvider
  labels={{
    logout: 'Sign out',
    accountSettings: 'Account settings',
    previousPage: 'Previous',
    nextPage: 'Next',
    // Function-valued keys are for copy with interpolation, replaced wholesale:
    workspaceCreatedToast: (name) => `Workspace "${name}" created`,
    paginationTotal: (total, page, pages) => `${total} rows · page ${page}/${pages}`,
  }}
>
  <App />
</KitLabelsProvider>
```

**Resolution order (high → low)**: component-level `labels` prop (e.g. `UserMenu`'s `UserMenuLabels`, kept for backwards compatibility) → nearest `KitLabelsProvider` value → built-in defaults. With nested Providers, the inner one overrides on top of the outer resolved values; unoverridden keys inherit the outer.

Merge semantics: flat interface (string / function leaves), per-key shallow override is a complete merge; passing `undefined` means no override (does not clear the lower layer); function-valued keys (`workspaceCreatedToast` / `paginationTotal`) are replaced wholesale, never concatenated. Partial override is enough -- untouched keys fall back to defaults automatically; without a Provider, behavior is identical to historical versions (zero change).

### All keys (`KitLabels`)

| Key | Type | Default | Used in |
|---|---|---|---|
| `workspaceSwitcherAria` | string | `Switch workspace` | WorkspaceSwitcher trigger button aria-label |
| `workspacePickerPlaceholder` | string | `Select workspace` | placeholder when there is no current workspace |
| `workspaceGroupLabel` | string | `Workspaces` | dropdown menu group heading |
| `createWorkspace` | string | `New workspace` | "New workspace" menu item |
| `workspaceNamePlaceholder` | string | `Workspace name` | create panel input placeholder |
| `newWorkspaceNameAria` | string | `New workspace name` | create panel input aria-label |
| `creating` | string | `Creating…` | create button in progress |
| `create` | string | `Create` | create button |
| `cancel` | string | `Cancel` | cancel button |
| `createErrorFallback` | string | `Failed to create workspace. Please try again later` | create failure fallback error |
| `workspaceCreatedToast` | `(name) => string` | `` name => `Workspace "${name}" created` `` | create success toast |
| `quotaGuidancePrefix` | string | `You've reached the workspace limit. Go to ` | quota guidance · link prefix |
| `quotaGuidanceLinkText` | string | `Settings → Billing` | quota guidance · link text |
| `quotaGuidanceSuffix` | string | ` to view plans and quotas` | quota guidance · link suffix |
| `quotaBillingHref` | string | `/settings/workspace/billing` | quota guidance link target (component `billingHref` prop takes precedence) |
| `paginationTotal` | `(total, page, pages) => string` | `` (t,p,pg) => `${t} items · page ${p} of ${pg}` `` | DataTable pagination total line |
| `paginationLoading` | string | `Loading…` | pagination bar loading |
| `previousPage` | string | `Previous page` | DataTable previous page button |
| `nextPage` | string | `Next page` | DataTable next page button |
| `emptyState` | string | `No data on this page. Go back to the previous page` | DataTable empty-page hint after paging |
| `confirmSaved` | string | `I saved it` | SecretModal close button after confirming |
| `confirmPending` | string | `Confirm you saved it first` | SecretModal button while unconfirmed (disabled) |
| `accountSettings` | string | `Account settings` | UserMenu / SidebarUserMenu menu item |
| `logout` | string | `Sign out` | UserMenu / SidebarUserMenu menu item |
| `userMenuAria` | string | `User menu` | trigger button aria-label |
| `logoutFailedToast` | string | `Failed to sign out. Please try again on the sign-in page later` | toast when logout throws |

## Headless hooks (`@ploykit/hooks`)

| Export | Contract |
|---|---|
| `useAuth()` | `{ user, workspaces, loading, error, refresh, logout }` |
| `useLogin()` | `{ sendCode(email), submit(email, code), loading, error }`; `submit` returns `{ ok, error? }` |
| `useWorkspace()` | `{ current, switchTo(id), clear }`; current workspace ID syncs into URL `?ws=` and localStorage |
| `useWorkspaceSwitch()` | `{ current, list, switchTo, create(name, slug), creating, error }`; `create` returns `null` on failure |
| `useBilling()` | `{ subscription, plans, checkout(planCode, interval, channel), checkoutError, loading, refresh }` |
| `useUsagePreview()` | `{ preview, loading }` |
| `PlanGate` | `<PlanGate plan="pro" denied={...}>{children}</PlanGate>`; tier comparison by `plans.sort_no`, `busy` prop customizes the loading state |
| `useApi()` | `{ get, post, put, patch, delete }`; automatically carries credentials and the current workspace ID |
| `ApiError` | API error class with `status` (can use `instanceof` to detect 4xx) |
| `queryKeys` | react-query query key constant map (`queryKeys.me`, `queryKeys.billingSubscription(wsId)` etc.) |

For other hooks (`useSessions` / `useTokens` / `useMembers` / `useAudit` / `useSEO` / `useZodForm` / `useWsStatus` etc.), see `packages/hooks/src/index.ts`.

## Components

### User panel item permission filtering

`AppShell`'s `userMenuItems` (and `items` on `UserMenu` / `SidebarUserMenu` when used directly) support the same two optional permission fields as sidebar `NavItem`; filtering results are consistent between the header avatar menu and the sidebar footer user card:

| Field | Basis | Rule |
|---|---|---|
| `perm?: 'admin' | 'owner'` | `useWorkspace().current.role` | minimum workspace role; hidden when the current role does not satisfy it (platform admins bypass role-level filtering) |
| `permKey?: string` | `useWorkspace().current.role_perms` | effective permission set known and lacking the key → hidden; unknown (old payload without `role_perms` / no `PloykitProvider`) → **shown** (backwards compatible) |

Items with neither declared are always shown; when both are declared both must be satisfied.

```tsx
<AppShell
  userMenuItems={[
    // Members without billing:read permission do not see this entry (no more redirect to a 403 page)
    { label: 'Billing', to: '/settings/workspace/billing', permKey: 'billing:read' },
    { label: 'Members', to: '/settings/workspace/members', perm: 'owner' },
    { label: 'Notification preferences', to: '/account/notifications' }, // no gate: always shown
  ]}
/>
```

Sidebar navigation and the user panel share the same predicates in `lib/useWorkspaceRoleSafe` (`roleSatisfies` / `permKeyVisible` / `permissionVisible`), so the two cannot drift.

### AppShell sidebarMiddle slot

Custom content slot between `nav` (flat items) and `navGroups` (groups):

```tsx
<AppShell
  nav={nav}
  navGroups={navGroups}
  sidebarMiddle={<ProjectNav />}  // rendered only when passed; wrap your own SidebarGroup
/>
```

- Placement: after flat nav and before navGroups -- suited to **interaction-dense custom lists** (e.g. project navigation with inline actions) that the plain path/label/icon nav protocol cannot carry.
- Collapsing semantics are the consumer's responsibility (same rule as `sidebarFooter`): when the sidebar collapses to icon mode the slot content does not automatically shrink to icons; respond to `group-data-[collapsible=icon]` yourself.
- Does not affect settings mode: under `/settings/*` the sidebar still switches wholesale to `settingsContent`; the slot renders only in the product navigation branch.

### WorkspaceSwitcher data injection seam

By default (no props) `WorkspaceSwitcher` uses `useWorkspaceSwitch()` (requires `PloykitProvider`) and behaves identically to historical versions. Products without a Provider can feed their own state via the `data` prop:

```tsx
<WorkspaceSwitcher
  data={{
    current: myCurrent,                       // { id, name, slug?, plan_code? } | null
    list: myList,                             // array of the same shape
    switchTo: (id) => router.push(`?ws=${id}`),
    create: async (name, { slug }) => { /* slug is the kit-generated slugifyWorkspaceName(name); use it directly or ignore it and generate your own */ },
    // creating?: boolean; error?: unknown — both optional
  }}
  menuFooter={<MyMenuExtras />}               // menu footer rendered after the "New workspace" block
  billingHref="/acme/billing"                 // billing guidance link target (default /settings/workspace/billing)
/>
```

- **Field-level merge**: each field of `data` independently overrides the corresponding hook field; omitted fields fall back to the hook (or safe empty values). Products that already mount a Provider can inject only `current`/`list` while keeping the built-in create flow.
- **Pure-injection consumers** (no Provider) must supply `switchTo` / `create` -- the hook has no context in such apps, and the component degrades Provider-safe (no throw, renders empty values).
- Two tracks for `error`: injected `error` is `unknown` -- **passing the raw ApiError is recommended** (goes through `apiErrorMessage` translation, and 402/E_QUOTA_EXCEEDED automatically lights up the billing guidance branch); `string` stays compatible (shown as-is as localized copy, but **cannot** participate in quota detection -- pass ApiError for quota errors). The hook's `error` uses the same pipeline.
- **slug generation**: the second argument of `create` carries the kit-generated slug; when building your own slug use the exported `slugifyWorkspaceName(name)` to align semantics and avoid drifting copies.
- `billingHref` priority: component prop → `KitLabelsProvider`'s `quotaBillingHref` → built-in default `/settings/workspace/billing`.

### DataTable

```tsx
import { DataTable, type Column } from '@ploykit/ui'

interface User { id: string; name: string; code: string }

const columns: Column<User>[] = [
  { key: 'name', header: 'Name', render: (u) => <b>{u.name}</b> },
  {
    key: 'actions',
    header: <span className="sr-only">Actions</span>, // don't pass '' -- an empty-string th collapses
    className: 'whitespace-nowrap',                // convention: keep the action column from wrapping
    render: (u) => <Button size="xs" variant="outline">Edit</Button>,
  },
]

<DataTable
  columns={columns}
  rows={rows}
  rowKey={(row) => row.id}          // For multiple rows sharing a business key (e.g. several versions of the same code), include the index: (row, i) => `${row.code}:${i}`
  onRowClick={(row) => openDetail(row)} // Whole-row click; rows show pointer cursor on hover
  renderExpanded={(row) => row.open ? <Detail row={row} /> : null} // Non-null inserts a colSpan full-width expanded row after that row; expanded state is expressed by the row data
  loading={isLoading}
  pagination={{ page, pageSize, total, onPageChange: setPage }}
/>
```

- `Column<T>` = `{ key, header: ReactNode, render?(row), className? }`; when `render` is omitted, `row[key]` is stringified.
- `rowKey: (row, index) => string` (second argument optional).
- The pagination bar has built-in "Previous/Next"; when a page is empty after paging it shows "No data on this page. Go back to the previous page" instead of the empty state.
- When `loading`, the table body renders skeleton rows; `empty` can customize the empty state (default `<PageEmpty />`).

### Dialog / Sheet size tiers

`DialogContent` has a `size` tier (default `sm`, i.e. the original 384px width; existing code is unaffected):

| size | max-width |
|---|---|
| `"sm"` (default) | `sm:max-w-sm` |
| `"md"` | `sm:max-w-lg` |
| `"lg"` | `sm:max-w-2xl` |
| `"xl"` | `sm:max-w-4xl` |

`SheetContent` has a new `size?: "sm" | "md" | "lg"` (default `sm` = the original `sm:max-w-sm`); `side` is still `"top" | "right" | "bottom" | "left"` (right by default), and the right/bottom presets include `overflow-y-auto`. Both also have `showCloseButton?: boolean` (default `true`). The full Sheet composition set is exported from the barrel: `Sheet` (controlled Root), `SheetTrigger`, `SheetClose`, `SheetHeader`, `SheetFooter`, `SheetTitle`, `SheetDescription`.

```tsx
<Dialog open={open} onOpenChange={setOpen}>
  <DialogContent size="lg">...</DialogContent>
</Dialog>
```

### Select usage notes

```tsx
import { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } from '@ploykit/ui'

<Select value={v} onValueChange={(value) => setV(value)}>  {/* value: string, no longer string | null */}
```

- `onValueChange` contract is `(value: string) => void`: clearing/deselecting yields the empty string `''`, never `string | null`.
- `SelectTrigger` has its own `size?: "sm" | "default"` (height tier: `sm` = h-7, `default` = h-8). Note this differs in name and meaning from Button's `size` enum (`default` / `xs` / `sm` / `lg` / `icon`...).
- The remaining pieces (`SelectContent` / `SelectItem` / `SelectGroup` / `SelectLabel` / `SelectSeparator` etc.) are direct `@base-ui/react` Select exports.

### SecretModal (one-time secret dialog)

```tsx
<SecretModal
  open={open}
  onOpenChange={setOpen}
  secretName="My Token"
  secretValue={token}
  title="New secret created"  // optional; defaults to `${secretName} created successfully`
/>
```

Security contract: until the user ticks "I saved the secret somewhere safe", `onOpenChange` **will not receive `false`** -- ESC, backdrop click and the close button are all blocked; callers need no fallback. Built-in copy button (2s success/failure feedback); each open resets the checkbox and copy state. The `title` prop overrides the default title for non-creation scenarios such as "Reset Key".

### ImpactConfirmation (destructive action confirmation)

```tsx
<ImpactConfirmation
  open={open}
  onOpenChange={setOpen}
  onConfirm={doDelete}
  title="Delete schedule"
  impacts={[
    'Will delete 3 schedules',
    <>Associated <b>12</b> execution records will be kept</>,  // impacts: ReactNode[], may contain rich text
  ]}
  confirmText="Confirm delete"
  danger
/>
```

- The confirm button is disabled until "I understand and accept the impacts above" is ticked; after confirmation, `onConfirm` is called first, then the dialog closes.
- The impacts list has built-in `max-h-48 overflow-y-auto`, scrolling internally when there are many items so the dialog is not pushed out of the viewport.

### Textarea

Multiline field with the same tokens as `Input` (`rounded-lg border-input` etc.), imported directly from the barrel.

### Other common exports

- **Layouts**: `AppShell` / `SettingsShell` / `AuthShell` / `AdminShell` + the full Sidebar set.
- **Pages**: `LoginPage` (props: `resetPath` / `registerPath` / `oauthProviders` / `enableFedLogin` / `onSuccess` / `title` / `description`; **passing an empty string** for `resetPath` / `registerPath` **hides the corresponding link** -- prevents dead-link 404s when the product does not mount the /forgot-password or /register route), `RegisterPage`, `ForgotPasswordPage`, `ResetPasswordPage`, `VerifyEmailPage`, `InviteAcceptPage`, plus the default workspace/account/admin pages.
- **Feedback and state**: `StatusBadge`, `PageHeader` / `PageLoading` / `PageEmpty` / `PageError`, `ErrorBoundary`, `ReauthDialog` (step-up sudo mode dialog).
- **Utilities**: `cn`, `formatDate` / `formatDateTime` / `shortID`, `statusTone` / `statusLabel`, `apiErrorMessage`, `FormField`, `CronInput`.
- Base UI pieces (Button / Input / Card / Tabs / AlertDialog / DropdownMenu / Popover / Switch / Checkbox / Progress / Avatar / Breadcrumb / Empty / Field / Label / Tooltip / Skeleton / Separator...) are all exported from the barrel; subpaths also work (`import { Button } from '@ploykit/ui/components/ui/button'`; importing from the barrel is recommended).

## Tailwind v4 integration

All class names on this package's components use semantic tokens (`bg-card`, `text-muted-foreground`...), so Tailwind must scan this package's source to generate the corresponding rules. Tailwind v4 auto content detection skips node_modules, so pick one of two approaches depending on how you consume it:

- **Monorepo consumers** (workspace symlink): you can keep your own `@source "<relative path>/packages/ui/src";`, or switch to the import below (recommended -- relative paths silently break once a product is split into its own repo; one product once shipped a login page without styles for weeks unnoticed).
- **Standalone (npm) consumers**: add one line to your CSS entry (e.g. `src/index.css`):

```css
@import "@ploykit/ui/tailwind.css";
```

`@ploykit/ui/tailwind.css` contains only one `@source "./src";`. `@source` is resolved relative to the stylesheet file itself, so whether the package lives in a monorepo workspace or node_modules it points at the package's `src/`, with no need for consumers to care about the install path.

Token definitions (`--card` / `--popover` and other CSS variables plus `@theme` mappings) are still supplied by consumers in their own CSS per shadcn convention (see `example/web/src/index.css`).

**Semantic color mappings are required to generate utility classes**: Tailwind v4 emits the corresponding utility only when a `--color-*` mapping appears in `@theme inline`. Beyond the standard shadcn set, this package uses three **extended tokens** -- `--success`, `--warning`, `--destructive` (the latter's `--color-destructive` mapping is part of the standard set; the first two must be added yourself):

```css
@theme inline {
  /* ...standard shadcn mappings... */
  --color-success: var(--success);   /* when success semantics are needed */
  --color-warning: var(--warning);   /* required for Alert variant="warning" */
}
```

Without `--color-warning`, `<Alert variant="warning">` renders as a colorless card (the class is in the DOM, the rule is not generated) -- exactly the issue found during downstream adoption on 2026-10-19.

> **vite8 / rolldown note**: one consumer reported `@import "@ploykit/ui/tailwind.css"` being resolved to `dist/index.js/tailwind.css` (ENOENT) in vite8's CSS pipeline. We could not reproduce it under vite 8.1.6 / 8.3.4 x npm/pnpm layouts in this repo; if you hit it, the equivalent workaround is to bypass the subpath and write `@source "<relative path to node_modules>/@ploykit/ui/src";` (the two are equivalent).
>
> **Build alias note** (orkome 2026-10-20 addition): if you alias the `@ploykit/ui` **prefix to the entry file** (e.g. alias to `dist/index.js`) for package manager/vitest resolution, `@import "@ploykit/ui/tailwind.css"` is resolved to `dist/index.js/tailwind.css` (ENOENT) as well -- aliases take effect before exports, regardless of the exports shape. The right approach is to **alias to the package directory, not the entry file** (`@ploykit/ui` → `<path>/@ploykit/ui`), or equivalently bypass the subpath and write `@source`.

## Three levels of customization

1. **Reskin**: override styles in CSS/Tailwind (all components use design tokens: `bg-popover`, `text-muted-foreground` etc.).
2. **Reshell**: copy default pages such as `LoginPage.tsx` into the product's `src/pages/`, edit the JSX, and keep hook calls unchanged (import hooks from `@ploykit/hooks`).
3. **Logic only**: just `import { useLogin } from '@ploykit/hooks'` and draw the entire UI yourself.
