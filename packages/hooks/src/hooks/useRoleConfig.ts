
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useApi } from './useApi'
import { useWorkspace } from './useWorkspace'
import { queryKeys } from '../provider/PloykitProvider'
import type { components } from '@ploykit/client'

export type PKRoleConfig = components['schemas']['RoleConfig']

export interface RoleConfigList {
  items: PKRoleConfig[]
  catalog: string[]
}

// Stable empty set reference: avoids creating a new array on every render when there is no data, which would retrigger effects that depend on roles
// and cause an infinite useEffect loop rebuilding drafts (the page-level setDrafts cycle).
const EMPTY_ITEMS: PKRoleConfig[] = []
const EMPTY_CATALOG: string[] = []

/**
 * Workspace role permission matrix (write side of workspace_role; an override replaces the defaults).
 * Changes require roles:manage + step-up: pages catch E_REAUTH_REQUIRED and close the loop
 * via ReauthDialog (confirm password -> retry) -- see the two-step protocol in ADR 0011.
 */
export function useRoleConfig() {
  const { current } = useWorkspace()
  const api = useApi()
  const qc = useQueryClient()
  const wsId = current?.id ?? ''

  const rolesQ = useQuery({
    queryKey: queryKeys.roleConfig(wsId),
    queryFn: () => api.get<RoleConfigList>(`/api/workspaces/${wsId}/roles`),
    enabled: !!wsId,
  })

  const invalidate = () => qc.invalidateQueries({ queryKey: queryKeys.roleConfig(wsId) })

  const setPerms = useMutation({
    mutationFn: (v: { role: string; perms: string[] }) =>
      api.put<PKRoleConfig>(`/api/workspaces/${wsId}/roles/${v.role}`, { perms: v.perms }),
    onSuccess: invalidate,
  })

  const resetPerms = useMutation({
    mutationFn: (role: string) => api.delete<void>(`/api/workspaces/${wsId}/roles/${role}`),
    onSuccess: invalidate,
  })

  return {
    wsId,
    roles: rolesQ.data?.items ?? EMPTY_ITEMS,
    catalog: rolesQ.data?.catalog ?? EMPTY_CATALOG,
    loading: !!wsId && rolesQ.isPending,
    error: rolesQ.error,
    setPerms,
    resetPerms,
  }
}
