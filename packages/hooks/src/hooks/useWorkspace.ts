
import { useCallback, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api } from '@ploykit/client'
import type { components } from '@ploykit/client'
import {
  useAuthCtx, useWorkspaceCtx, queryKeys,
} from '../provider/PloykitProvider'

/** Base Workspace schema returned by create/accept (no role/role_perms). */
export type WorkspaceResponse = components['schemas']['Workspace']
export type PKWorkspace = components['schemas']['PKWorkspace']

export function useWorkspace() {
  return useWorkspaceCtx()
}

export function useWorkspaceSwitch() {
  const { workspaces } = useAuthCtx()
  const { current, switchTo } = useWorkspaceCtx()
  const qc = useQueryClient()
  const [creating, setCreating] = useState(false)
  
  const [error, setError] = useState<unknown>(null)

  const create = useCallback(async (name: string, slug: string): Promise<WorkspaceResponse | null> => {
    setCreating(true); setError(null)
    try {
      const ws = await api.post<WorkspaceResponse>('/api/workspaces', { name, slug })
      await qc.invalidateQueries({ queryKey: queryKeys.workspaceList })
      switchTo(ws.id)
      return ws
    } catch (e) {
      
      setError(e); return null
    } finally {
      setCreating(false)
    }
  }, [qc, switchTo])

  return { current, list: workspaces, switchTo, create, creating, error }
}
