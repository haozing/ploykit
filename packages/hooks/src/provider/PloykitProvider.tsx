
import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import { api, ApiError, setWorkspaceIdProvider } from '@ploykit/client'
import { fetchMeNullable } from '../hooks/useAuthState'
import type {
  APIUser, APIWorkspace, APISubscription, APIOrder, APIPlan,
} from '@ploykit/client'



export const queryKeys = {
  auth: ['auth'] as const,
  me: ['auth', 'me'] as const,
  sessions: ['auth', 'sessions'] as const,
  tokens: ['auth', 'tokens'] as const,
  workspace: ['workspace'] as const,
  workspaceList: ['workspace', 'list'] as const,
  members: (wsId: string) => ['workspace', wsId, 'members'] as const,
  invitations: (wsId: string) => ['workspace', wsId, 'invitations'] as const,
  shareLinks: (wsId: string) => ['workspace', wsId, 'share-links'] as const,
  roleConfig: (wsId: string) => ['workspace', wsId, 'role-config'] as const,
  
  
  
  myInvitations: ['workspace', 'my-invitations'] as const,
  audit: (wsId: string, q: object) => ['audit', wsId, q] as const,
  usage: (wsId: string) => ['usage', wsId] as const,
  billing: ['billing'] as const,
  billingSubscription: (workspaceId: string) => ['billing', 'subscription', workspaceId] as const,
  billingPlans: ['billing', 'plans'] as const,
  notifications: ['notifications'] as const, // Tuple: supports prefix invalidation (was a bare string)
  notificationPrefs: ['notifications', 'preferences'] as const,
  webhooks: (wsId: string) => ['webhooks', wsId] as const,
  admin: ['admin'] as const,
}

function createDefaultQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 30_000,
        
        
        retry: (failureCount, error) => {
          if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false
          return failureCount < 1
        },
        refetchOnWindowFocus: false,
      },
    },
  })
}












const WS_URL_PARAM = 'ws'

// Tags each fetched workspace-list array with the user id it was fetched for
// (WeakMap keeps the cache value shape unchanged). A list fetched for the
// previous account can arrive after a switch; AuthLayer hides it until the
// list for the current account lands, so WorkspaceLayer never validates the
// new account's stored/URL selection against the old account's list.
const wsListOwners = new WeakMap<object, string>()

/**
 * Drop every user-scoped cache entry (and all mutation caches) while keeping
 * the public site config and the `auth/me` query itself. Used on logout,
 * implicit session expiry and account switches so one account's data can never
 * be rendered for the next one inside the default 30s staleTime window.
 */
function clearUserScopedQueries(qc: QueryClient): void {
  qc.removeQueries({
    predicate: (q) => {
      const k = q.queryKey
      if (k[0] === 'site-config') return false
      if (k[0] === 'auth' && k[1] === 'me') return false
      return true
    },
  })
  qc.getMutationCache().clear()
}

/**
 * Local half of a successful sign-out (or of revoking the current session):
 * flip `auth/me` to null without removing that query (so mounted observers do
 * not re-fetch `/auth/me` and resurrect the session) and drop every other
 * user-scoped query/mutation.
 */
export function clearLocalSession(qc: QueryClient): void {
  qc.setQueryData(queryKeys.me, null)
  clearUserScopedQueries(qc)
}


const wsStorageKey = (userId: string) => `pk.ws.${userId}`

function readWsIdFromUrl(): string | null {
  if (typeof window === 'undefined') return null
  try {
    return new URLSearchParams(window.location.search).get(WS_URL_PARAM) || null
  } catch {
    return null
  }
}

function writeWsIdToUrl(id: string): void {
  if (typeof window === 'undefined') return
  try {
    const url = new URL(window.location.href)
    url.searchParams.set(WS_URL_PARAM, id)
    
    
    window.history.replaceState(window.history.state, '', url.href)
  } catch {
    /* Graceful degradation in restricted environments: only skip writing the URL; the context itself is unaffected */
  }
}

function removeWsIdFromUrl(): void {
  if (typeof window === 'undefined') return
  try {
    const url = new URL(window.location.href)
    if (!url.searchParams.has(WS_URL_PARAM)) return
    url.searchParams.delete(WS_URL_PARAM)
    window.history.replaceState(window.history.state, '', url.href)
  } catch {
    /* Same as above: silently degrade */
  }
}

function readStoredWsId(userId: string): string | null {
  if (typeof window === 'undefined') return null
  try {
    return window.localStorage.getItem(wsStorageKey(userId)) || null
  } catch {
    return null
  }
}

function writeStoredWsId(userId: string, id: string): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(wsStorageKey(userId), id)
  } catch {
    /* localStorage unavailable (private mode/quota): degrade to memory + URL two layers */
  }
}

function removeStoredWsId(userId: string): void {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.removeItem(wsStorageKey(userId))
  } catch {
    /* Silently degrade */
  }
}






export type PKUser = APIUser
export type PKWorkspace = APIWorkspace
export type PKSubscription = APISubscription
export type PKOrder = APIOrder
export type PKPlan = APIPlan



export interface AuthContextValue {
  user: PKUser | null; workspaces: PKWorkspace[]; loading: boolean;
  
  error: unknown;
  refresh(): Promise<void>; logout(): Promise<void>;
}
export const AuthContext = createContext<AuthContextValue | null>(null)



export interface WorkspaceContextValue {
  current: PKWorkspace | null;
  switchTo(id: string): void; clear(): void;
}
export const WorkspaceContext = createContext<WorkspaceContextValue | null>(null)



export function useAuthCtx(): AuthContextValue {
  const ctx = useContext(AuthContext)
  if (!ctx) throw new Error('must be used within PloykitProvider')
  return ctx
}
export function useWorkspaceCtx(): WorkspaceContextValue {
  const ctx = useContext(WorkspaceContext)
  if (!ctx) throw new Error('must be used within PloykitProvider')
  return ctx
}



export function PloykitProvider({ children, queryClient, workspaceHeaderSource, workspacesEnabled = true }: {
  children: ReactNode

  queryClient?: QueryClient
  /** Ownership of the X-Workspace-Id request header's source of truth (orkome adoption report #1):
   *  'kit' (default) -- the Provider registers its own current workspace into @ploykit/client's
   *  global workspaceIdProvider; consumers must switch workspaces via the kit's switchTo, since
   *  maintaining their own switch state would let the kit's stale current override the consumer's
   *  truth (cross-contamination).
   *  'consumer' -- the Provider registers nothing; consumers call
   *  setWorkspaceIdProvider(their own getter) themselves, and switching semantics belong to the consumer. */
  workspaceHeaderSource?: 'kit' | 'consumer'
  /** Whether the product has a workspace domain. Single-tenant profiles
   *  (app.Site / content-only sites) pass false so a signed-in user does not
   *  fire a 404 GET /api/workspaces on every admin page. Default true keeps
   *  the SaaS product behavior unchanged. */
  workspacesEnabled?: boolean
}) {
  const [qc] = useState(() => queryClient ?? createDefaultQueryClient())



  useEffect(() => {
    qc.setQueryDefaults(queryKeys.admin, { staleTime: 0 })
  }, [qc])
  return (
    <QueryClientProvider client={qc}>
      <AuthLayer workspacesEnabled={workspacesEnabled}>
        <WorkspaceLayer workspaceHeaderSource={workspaceHeaderSource ?? 'kit'}>{children}</WorkspaceLayer>
      </AuthLayer>
    </QueryClientProvider>
  )
}



function AuthLayer({ children, workspacesEnabled = true }: { children: ReactNode; workspacesEnabled?: boolean }) {
  const qc = useQueryClient()
  
  
  const meQ = useQuery({
    queryKey: queryKeys.me,
    queryFn: fetchMeNullable,
  })

  // Auth-state gating (2026-10-25 upstream issue #2): fetch the workspace list only after the /auth/me probe confirms sign-in
  // Anonymous (queryFn swallows 401 into data=null, not an error state) and probe pending
  // (data=undefined) must both be blocked -- cookie sessions give the client no local token to judge by,
  // and anonymous visitors (public marketing pages / prerendered shells mount this Provider site-wide) previously fired
  // a /api/workspaces 401 on every load; the browser network layer's red error cannot be suppressed by JS, the only way out is "don't send".
  const authed = meQ.data != null
  const authedUserId = meQ.data?.id ?? ''
  const wsQ = useQuery({
    queryKey: queryKeys.workspaceList,
    enabled: authed && workspacesEnabled,
    queryFn: async () => {
      const owner = authedUserId
      const list = await api.get<PKWorkspace[]>('/api/workspaces').catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 401) return [] as PKWorkspace[]
        throw err
      })
      if (Array.isArray(list)) wsListOwners.set(list, owner)
      return list
    },
  })

  // Silent expiry / account-switch fallback: when the cookie expires (me flips to null) or the account switches in the same tab,
  // clear all user-scoped query caches so A's session/PAT/notification prefs/workspace data are not shown as fresh data
  // within the 30s staleTime window after B signs in. Keep only the public site config and
  // `auth/me` itself (keeping null semantics stable so observers do not refetch and restore a fake signed-in state).
  const prevUserId = useRef<string | null | undefined>(undefined)
  useEffect(() => {
    const curId = meQ.data?.id ?? null
    if (meQ.data === null) {
      clearUserScopedQueries(qc)
      prevUserId.current = null
      return
    }
    if (curId && prevUserId.current && prevUserId.current !== curId) {
      clearUserScopedQueries(qc)
    }
    if (curId) prevUserId.current = curId
  }, [meQ.data, qc])

  const user = meQ.data ?? null
  const rawWorkspaces = Array.isArray(wsQ.data) ? wsQ.data : []
  const owner = wsQ.data ? wsListOwners.get(wsQ.data) : undefined
  const workspaces =
    owner !== undefined && owner !== authedUserId ? [] : rawWorkspaces
  // When wsQ is disabled, v5 semantics keep status 'pending' (isPending always true) -- in anonymous
  // state loading must not be stuck at true forever (consumers render a full-page spinner on loading),
  // so only count wsQ toward loading when signed in.
  const loading = meQ.isPending || (authed && workspacesEnabled && wsQ.isPending)

  
  
  const refresh = useCallback(async () => {
    await Promise.all([
      qc.invalidateQueries({ queryKey: queryKeys.auth }),
      qc.invalidateQueries({ queryKey: queryKeys.workspace }),
    ])
  }, [qc])

  const logout = useCallback(async () => {
    const me = qc.getQueryData<PKUser | null>(queryKeys.me)
    if (me?.id) removeStoredWsId(me.id)
    removeWsIdFromUrl()
    let serverError: unknown = null
    try {
      await api.post('/auth/logout')
    } catch (err) {
      // Locally still treat it as signed out (do not trap the user in an expired session), but rethrow the failure to
      // the caller (that is what makes UserMenu/SidebarUserMenu's logoutFailedToast meaningful).
      serverError = err
    }
    // Keep the me key present and null (active observers will not refetch /auth/me when the query is removed
    // and restore a still-valid server session); clear all other user-scoped caches (including mutation cache).
    clearLocalSession(qc)
    if (serverError) throw serverError
  }, [qc])

  
  
  
  
  const value = useMemo<AuthContextValue>(() => ({
    user,
    workspaces,
    loading,
    error: meQ.error ?? (workspacesEnabled ? wsQ.error : null) ?? null,
    refresh,
    logout,
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }), [user, workspaces, loading, meQ.error, wsQ.error, refresh, logout])
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

function WorkspaceLayer({ children, workspaceHeaderSource }: {
  children: ReactNode
  workspaceHeaderSource: 'kit' | 'consumer'
}) {
  const { user, workspaces } = useAuthCtx()
  const [currentId, setCurrentId] = useState<string | null>(null)
  const userId = user?.id
  // `clear()` must leave current === null until the user explicitly switches
  // again; without this flag the auto-select effect below immediately re-picks
  // workspaces[0] on the very next commit.
  const clearedRef = useRef(false)
  const prevUserIdRef = useRef<string | undefined>(undefined)
  // Set while a user switch is in flight so the stale-current recycler does
  // not race with the reset and re-pick a workspace under the old selection.
  const justSwitchedRef = useRef(false)

  // Account switch / logout: drop the previous account's workspace selection
  // so the next account initializes from its own URL / storage / list. The
  // initial anonymous→signed-in transition is not a switch and keeps a
  // deliberate ?ws= deep link.
  useEffect(() => {
    const prev = prevUserIdRef.current
    if (prev === userId) return
    prevUserIdRef.current = userId
    clearedRef.current = false
    setCurrentId(null)
    if (prev !== undefined && prev !== userId) {
      justSwitchedRef.current = true
      // The ?ws= param belongs to the previous account's selection — never
      // let it initialize the next account.
      removeWsIdFromUrl()
    }
  }, [userId])

  useEffect(() => {
    if (!user || workspaces.length === 0 || currentId || clearedRef.current) return
    const uid = user.id
    const candidate = readWsIdFromUrl() ?? (uid ? readStoredWsId(uid) : null)
    justSwitchedRef.current = false
    if (candidate && workspaces.some((ws) => ws.id === candidate)) {
      setCurrentId(candidate)
      
      if (uid) writeStoredWsId(uid, candidate)
      return
    }
    if (candidate) {
      if (uid) removeStoredWsId(uid)
      removeWsIdFromUrl()
    }
    setCurrentId(workspaces[0].id)
  }, [user, workspaces, currentId])

  
  
  
  
  useEffect(() => {
    if (justSwitchedRef.current) return
    if (currentId && !workspaces.some((ws) => ws.id === currentId)) {
      setCurrentId(workspaces[0]?.id ?? null)
      if (userId) removeStoredWsId(userId)
      removeWsIdFromUrl()
    }
  }, [workspaces, currentId, userId])

  
  
  
  useEffect(() => {
    if (typeof window === 'undefined') return
    const onPopState = () => {
      const urlId = readWsIdFromUrl()
      if (!urlId) return
      setCurrentId((prev) => (prev === urlId ? prev : urlId))
      if (userId) writeStoredWsId(userId, urlId)
    }
    window.addEventListener('popstate', onPopState)
    return () => window.removeEventListener('popstate', onPopState)
  }, [userId])

  
  
  
  
  
  
  
  
  
  const current = workspaces.find((ws) => ws.id === currentId) ?? null

  // Global workspace header registration (orkome adoption report #1): register only when workspaceHeaderSource==='kit'
  // and write only when current.id changes (including first mount and clearing) -- no more unconditional
  // last-write-wins overwrite during render. useLayoutEffect ensures child effects / requests in the same commit
  // read the new id (timing semantics identical to the old implementation, locked by WorkspaceLayer.test.tsx).
  // 'consumer' mode registers nothing: consumers call setWorkspaceIdProvider themselves, switching truth
  // belongs to the consumer, and the kit's current no longer overwrites the consumer's registration.
  const headerId = workspaceHeaderSource === 'kit' ? current?.id ?? null : null
  const registeredHeaderId = useRef<string | null | undefined>(undefined)
  useLayoutEffect(() => {
    if (workspaceHeaderSource !== 'kit') {
      // Switching to consumer mode mid-session: withdraw our own registration and yield the global seam to the consumer.
      if (registeredHeaderId.current !== undefined) {
        registeredHeaderId.current = undefined
        setWorkspaceIdProvider(() => null)
      }
      return
    }
    if (registeredHeaderId.current === headerId) return
    registeredHeaderId.current = headerId
    setWorkspaceIdProvider(() => headerId)
  }, [headerId, workspaceHeaderSource])

  // On unmount clear our own registration, avoiding a stale getter pointing at an unmounted tree's state.
  useEffect(() => {
    return () => {
      if (registeredHeaderId.current !== undefined) {
        setWorkspaceIdProvider(() => null)
        registeredHeaderId.current = undefined
      }
    }
  }, [])

  
  
  const switchTo = useCallback((id: string) => {
    clearedRef.current = false
    setCurrentId(id)
    if (userId) writeStoredWsId(userId, id)
    writeWsIdToUrl(id)
  }, [userId])

  
  
  
  const clear = useCallback(() => {
    clearedRef.current = true
    setCurrentId(null)
    if (userId) removeStoredWsId(userId)
    removeWsIdFromUrl()
  }, [userId])

  
  const value = useMemo<WorkspaceContextValue>(() => ({
    current,
    switchTo,
    clear,
  }), [current, switchTo, clear])
  return <WorkspaceContext.Provider value={value}>{children}</WorkspaceContext.Provider>
}
