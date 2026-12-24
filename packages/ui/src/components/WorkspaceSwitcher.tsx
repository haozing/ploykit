
import { useRef, useState, type ReactNode } from 'react'
import { Link } from '../router'
import { Check, ChevronsUpDown, Plus } from 'lucide-react'
import { isApiError } from '@ploykit/client'
import { cn } from '../lib/utils'
import { apiErrorMessage } from '../lib/api-error'
import { useWorkspaceSwitch } from '@ploykit/hooks'
import { toast } from './toast'
import { useKitLabels } from '../labels/kit-labels'
import { Button } from './ui/button'
import { Input } from './ui/input'
import {
  SidebarMenu, SidebarMenuButton, SidebarMenuItem,
} from './ui/sidebar'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem,
  DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger,
} from './ui/dropdown-menu'


const slugSuffix = (n = 4): string => {
  const alphabet = 'abcdefghijklmnopqrstuvwxyz0123456789'
  let out = ''
  for (let i = 0; i < n; i++) out += alphabet[Math.floor(Math.random() * alphabet.length)]
  return out
}


/** Workspace name -> slug: lowercase, illegal chars to -, <=40 chars, append a random suffix if <4 (orkome
 *  adoption report #5 export -- consumers injecting create can call it to stay aligned with the kit's built-in
 *  flow, avoiding each copying their own and drifting across versions). */
export function slugifyWorkspaceName(s: string): string {
  let slug = s
    .toLowerCase()
    .replace(/[^a-z0-9-]/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-+|-+$/g, '')
  if (slug.length > 40) slug = slug.slice(0, 40).replace(/-+$/g, '')
  if (slug.length < 4) slug = `${slug || 'ws'}-${slugSuffix()}`
  return slug
}

/** Internal alias for slugify (keeps call sites concise). */
const slugify = slugifyWorkspaceName

/** Shape of injected data rows (the consumer subset of PKWorkspace returned by useWorkspaceSwitch). */
export interface WorkspaceSwitcherData {
  current?: { id: string; name: string; slug?: string; plan_code?: string } | null
  list?: Array<{ id: string; name: string; slug?: string; plan_code?: string }>
  switchTo: (id: string) => void | Promise<void>
  /** Single-argument `(name)` is the existing contract (slug decisions belong to the consumer, who can align
   *  with the exported slugifyWorkspaceName); when declared as the optional two-argument `(name, kit)`, kit is passed
   *  at call time with the kit-generated slug, which consumers may adopt directly. */
  create: (name: string, kit?: { slug: string }) => void | Promise<void>
  creating?: boolean
  /** Create-failure object (orkome adoption report #2): passing the raw ApiError is recommended -- the kit uses
   *  apiErrorMessage for uniform translation, and E_QUOTA_EXCEEDED / 402 lights up the billing guidance branch.
   *  string stays compatible (historical contract: consumer-localized copy shown as-is), but string cannot
   *  participate in quota detection; pass ApiError for quota errors. */
  error?: unknown
}

export interface WorkspaceSwitcherProps {
  /** Data injection seam for progressive adoption: consumers that do not mount
   *  WorkspaceContext can feed their own state; shape mirrors useWorkspaceSwitch.
   *  Absent → the hook (context) is used, exactly as before. Field-level merge:
   *  a consumer may inject only `current`/`list` and keep the built-in create
   *  flow when it also mounts WorkspaceContext — consumers injecting data
   *  WITHOUT the provider should therefore supply `switchTo` / `create`
   *  themselves (the hook's functions require the provider and will throw). */
  data?: Partial<WorkspaceSwitcherData>
  /** Optional footer rendered after the built-in "create workspace" block
   *  inside the dropdown menu. */
  menuFooter?: ReactNode
  /** Target path for the billing guidance link (defaults to the framework settings page `/settings/workspace/billing`;
   *  override when the product has custom settings routes to avoid dead links). */
  billingHref?: string
  /** Called after a successful workspace switch (e.g. navigate back to the
   *  workspace home or clear product-side caches). */
  onSwitch?: (nextId: string) => void | Promise<void>
}

export function WorkspaceSwitcher({ data, menuFooter, billingHref, onSwitch }: WorkspaceSwitcherProps = {}) {
  const L = useKitLabels()
  // Billing guidance link: component prop -> Provider (quotaBillingHref) -> built-in default.
  const resolvedBillingHref = billingHref ?? L.quotaBillingHref
  // Provider-safe call (same try/catch as lib/useWorkspaceRoleSafe): hooks cannot be
  // called conditionally; without WorkspaceContext the hook degrades entirely to empty -- injected data takes over rendering
  // via field-level merging below. Pure-injection consumers (no Provider) should provide switchTo/create (see props docs).
  let hooked: ReturnType<typeof useWorkspaceSwitch> | null = null
  try {
    hooked = useWorkspaceSwitch()
  } catch {
    hooked = null
  }
  const injected = data
  // Explicit `null` in injected data means "no value" and must override the
  // hook track (only `undefined` falls through to the hook).
  const current = injected?.current !== undefined ? injected.current : (hooked?.current ?? null)
  const list = injected?.list !== undefined ? injected.list : (hooked?.list ?? [])
  const switchTo = injected?.switchTo ?? hooked?.switchTo
  const injectedCreate = injected?.create
  const error = injected?.error !== undefined ? injected.error : (hooked?.error ?? null)
  const [localCreating, setLocalCreating] = useState(false)
  const [localError, setLocalError] = useState<string | null>(null)
  const submittingRef = useRef(false)
  const creating = injectedCreate !== undefined
    ? (injected?.creating ?? localCreating)
    : (hooked?.creating ?? false)

  const [showCreate, setShowCreate] = useState(false)
  const [name, setName] = useState('')



  // The injected error contract is unknown: string is shown as-is (treated as localized copy); others
  // (ApiError recommended) go through apiErrorMessage translation, and isApiError detection lights up the quota guidance
  // branch -- same error pipeline as the hook track, the two tracks do not interfere.
  const createError = localError ?? (typeof error === 'string'
    ? error
    : error === null ? null : apiErrorMessage(error, L.createErrorFallback))
  const quotaExceeded = isApiError(error, 'E_QUOTA_EXCEEDED') || (isApiError(error) && error.status === 402)

  const handleSwitch = async (id: string) => {
    if (id === current?.id || !switchTo) return
    try {
      await switchTo(id)
      await onSwitch?.(id)
    } catch (err) {
      toast.error(apiErrorMessage(err, L.createErrorFallback))
    }
  }

  const handleCreate = async () => {
    const trimmed = name.trim()
    if (!trimmed || submittingRef.current || creating) return
    submittingRef.current = true
    setLocalError(null)
    if (injectedCreate !== undefined) {
      // Injected flow: name + kit-generated slug (same as slugifyWorkspaceName, consumers may
      // adopt or ignore). Resolve closes the panel; reject keeps the panel open and shows the error inside
      // the panel (no longer relying on menuFooter, which unmounts when the dropdown menu closes).
      setLocalCreating(true)
      try {
        await injectedCreate(trimmed, { slug: slugify(trimmed) })
        setName('')
        setShowCreate(false)
      } catch (e) {
        setLocalError(apiErrorMessage(e, L.createErrorFallback))
      } finally {
        submittingRef.current = false
        setLocalCreating(false)
      }
      return
    }
    const hookCreate = hooked?.create
    if (hookCreate === undefined) {
      submittingRef.current = false
      return
    }
    try {
      const ws = await hookCreate(trimmed, slugify(trimmed))
      if (ws) {
        toast.success(L.workspaceCreatedToast(ws.name))
        setName('')
        setShowCreate(false)
      }
    } finally {
      submittingRef.current = false
    }
  }

  return (
    <div className="relative">
      <SidebarMenu>
        <SidebarMenuItem>
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <SidebarMenuButton
                  size="lg"
                  className="data-open:bg-sidebar-accent data-open:text-sidebar-accent-foreground"
                />
              }
              aria-label={L.workspaceSwitcherAria}
            >
              <span className="flex aspect-square size-8 items-center justify-center rounded-lg bg-sidebar-primary text-sm font-bold text-sidebar-primary-foreground">
                {current?.name?.[0]?.toUpperCase() ?? '?'}
              </span>
              <span className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">{current?.name ?? L.workspacePickerPlaceholder}</span>
                <span className="truncate text-xs">
                  {current?.plan_code ?? '—'}
                </span>
              </span>
              <ChevronsUpDown className="ml-auto" />
            </DropdownMenuTrigger>
            <DropdownMenuContent className="w-(--anchor-width) min-w-56 rounded-lg" align="start" side="bottom" sideOffset={4}>
              <DropdownMenuGroup>
                <DropdownMenuLabel className="text-xs text-muted-foreground">{L.workspaceGroupLabel}</DropdownMenuLabel>
                {list.map((ws) => (
                  <DropdownMenuItem
                    key={ws.id}
                    className="gap-2 p-2"
                    onClick={() => void handleSwitch(ws.id)}
                  >
                    <span className="flex size-6 items-center justify-center rounded-md border bg-transparent text-[10px] font-bold">
                      {ws.name[0]?.toUpperCase()}
                    </span>
                    <span className="flex-1 truncate">{ws.name}</span>
                    {current?.id === ws.id && <Check className="size-4" />}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuItem className="gap-2 p-2" onClick={() => { setLocalError(null); setShowCreate(true) }}>
                <span className="flex size-6 items-center justify-center rounded-md border bg-transparent">
                  <Plus className="size-4" />
                </span>
                <span className="whitespace-nowrap font-medium text-muted-foreground">{L.createWorkspace}</span>
              </DropdownMenuItem>
              {menuFooter}
            </DropdownMenuContent>
          </DropdownMenu>
        </SidebarMenuItem>
      </SidebarMenu>

      {showCreate && (
        <div
          className={cn(
            'absolute left-0 top-full z-50 mt-2 w-64 rounded-lg border bg-popover p-2 shadow-lg',
          )}
        >
          <Input
            autoFocus
            value={name}
            onChange={(e) => setName(e.target.value)}
            
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !creating) void handleCreate()
              if (e.key === 'Escape') setShowCreate(false)
            }}
            placeholder={L.workspaceNamePlaceholder}
            aria-label={L.newWorkspaceNameAria}
            maxLength={64} 
          />
          <div className="mt-2 flex gap-1">
            <Button size="sm" className="flex-1" onClick={() => void handleCreate()} disabled={!name.trim() || creating}>
              {creating ? L.creating : L.create}
            </Button>
            <Button size="sm" variant="outline" className="flex-1" onClick={() => setShowCreate(false)}>
              {L.cancel}
            </Button>
          </div>
          {createError && (
            <div className="mt-2 space-y-1">
              <p role="alert" className="text-xs text-destructive">{createError}</p>
              {quotaExceeded && (
                
                <p className="text-xs text-muted-foreground">
                  {L.quotaGuidancePrefix}
                  <Link to={resolvedBillingHref} className="mx-1 text-primary underline-offset-2 hover:underline">
                    {L.quotaGuidanceLinkText}
                  </Link>
                  {L.quotaGuidanceSuffix}
                </p>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
