
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '@ploykit/client'
import type { components } from '@ploykit/client'
import { queryKeys, clearLocalSession } from '../provider/PloykitProvider'




export type SessionInfo = components['schemas']['SessionInfo'] & {
  
  current?: boolean
}

function normalize(data: unknown): SessionInfo[] {
  
  const list = Array.isArray(data) ? data : (data as { items?: SessionInfo[] })?.items
  return Array.isArray(list) ? list : []
}

export function useSessions() {
  const q = useQuery({
    queryKey: queryKeys.sessions,
    queryFn: async () => normalize(await api.get<unknown>('/auth/sessions')),
  })
  return { sessions: q.data ?? [], loading: q.isPending, error: q.error, refetch: q.refetch }
}


export function useRevokeSession() {
  const qc = useQueryClient()
  const m = useMutation({
    mutationFn: (id: string) => api.delete<void>(`/auth/sessions/${id}`),
    onSuccess: (_data, id) => {
      // Revoking the current session signs the caller out — do NOT trigger a
      // refetch of GET /auth/sessions with a dead cookie (guaranteed 401).
      const cached = qc.getQueryData<SessionInfo[]>(queryKeys.sessions)
      const wasCurrent = Array.isArray(cached) && cached.some((s) => s.id === id && s.current)
      if (wasCurrent) {
        clearLocalSession(qc)
        return
      }
      return qc.invalidateQueries({ queryKey: queryKeys.sessions })
    },
  })
  return {
    revoke: (id: string) => m.mutateAsync(id),
    loading: m.isPending,
    error: m.error,
  }
}


export function useRevokeAllSessions() {
  const qc = useQueryClient()
  const m = useMutation({
    mutationFn: () => api.delete<void>('/auth/sessions'),
    // DELETE /auth/sessions revokes every session INCLUDING the current one:
    // local sign-out only, never re-fetch the session list.
    onSuccess: () => clearLocalSession(qc),
  })
  return {
    revokeAll: () => m.mutateAsync(),
    loading: m.isPending,
    error: m.error,
  }
}
