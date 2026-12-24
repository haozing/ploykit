import { useQuery } from '@tanstack/react-query'
import { api, ApiError } from '@ploykit/client'
import type { PKUser } from '../provider/PloykitProvider'

/**
 * GET /auth/me anonymous normalization (since hooks 0.9.3): the server returns
 * 200 {authenticated:false} to anonymous visitors ("not signed in" is a normal
 * answer, not an error state -- a 401 is a hard error at the browser network
 * layer that fetch cannot suppress, and the app shell's per-visitor probe once
 * lit up the whole site red in a Best Practices audit; confirmed in shuijing
 * production on 2026-10-27). A 401 from an older server (or a version-skew
 * window) is also normalized to null. Shared by both consumers, useAuthState
 * and PloykitProvider.AuthLayer, so data under the same queryKey always has
 * the shape PKUser | null.
 */
export interface AnonymousMe {
  authenticated: false
}

function isAnonymousMe(v: unknown): v is AnonymousMe {
  return (
    typeof v === 'object' &&
    v !== null &&
    (v as { authenticated?: unknown }).authenticated === false
  )
}

export async function fetchMeNullable(): Promise<PKUser | null> {
  const res = await api.get<PKUser | AnonymousMe | null>('/auth/me').catch(
    (err: unknown) => {
      if (err instanceof ApiError && err.status === 401) return null
      throw err
    },
  )
  return isAnonymousMe(res) ? null : (res as PKUser | null)
}

/**
 * Provider-free auth state (renderx-walk #5 companion): reads /auth/me with
 * its own react-query key, no PloykitProvider required. For product-side
 * chrome OUTSIDE AppShell (SiteNav, marketing headers) that previously had
 * to hand-roll the same fetch the provider does. Inside AppShell keep
 * useAuth() (the context also carries workspaces/refresh/logout and stays
 * the single session source); this hook intentionally shares the queryKey
 * so the two views never diverge.
 */
export function useAuthState() {
  const q = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: fetchMeNullable,
  })
  return { user: q.data ?? null, loading: q.isPending, error: q.error }
}
