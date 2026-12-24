
import type { ReactNode } from 'react'
import type { QueryClient } from '@tanstack/react-query'
import { PloykitProvider } from '@ploykit/hooks'
import { ConfirmProvider } from './components/ConfirmDialog'
import { Toaster } from './components/toast'
import { UiLangProvider, setUiLang, type Lang } from './i18n'

/**
 * One-step composition of the framework's global providers: PloykitProvider > ConfirmProvider > Toaster.
 *
 * Products use this to replace the "hand-mount three providers one by one" boilerplate (the
 * historically hand-written AppProviders in example/web/src/routes.tsx is this composition).
 * Nesting order is dependency order: confirm and toast do not depend on auth/workspace context,
 * but mounting them at the outermost layer ensures any page (including pre-login pages) can call
 * useConfirm / toast.
 */
export function AppProviders({ children, queryClient, uiLang = 'en', workspacesEnabled = true }: {
  children: ReactNode
  /** Passthrough to PloykitProvider; when omitted it creates a default QueryClient internally. */
  queryClient?: QueryClient
  /** UI copy language, default 'en' (primary US market); zh is an explicit opt-in for hosts. */
  uiLang?: Lang
  /** Single-tenant sites (app.Site) pass false to skip the post-login fetch of /api/workspaces. */
  workspacesEnabled?: boolean
}) {
  // Sync the module-level t() (non-React call sites such as api-error) with the Provider.
  setUiLang(uiLang)
  return (
    <UiLangProvider lang={uiLang}>
      <PloykitProvider queryClient={queryClient} workspacesEnabled={workspacesEnabled}>
        <ConfirmProvider>
          {children}
          <Toaster />
        </ConfirmProvider>
      </PloykitProvider>
    </UiLangProvider>
  )
}
