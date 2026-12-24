import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'
import { currentLang, t } from '../i18n'


export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}



export type StatusTone = 'positive' | 'critical' | 'warning' | 'neutral' | 'brand'


export const STATUS_TONE_CLASS: Record<StatusTone, string> = {
  positive: 'bg-(--success)/10 text-(--success) border-(--success)/30',
  critical: 'bg-(--destructive)/10 text-(--destructive) border-(--destructive)/30',
  warning: 'bg-(--warning)/15 text-(--warning) border-(--warning)/40',
  neutral: 'bg-muted text-muted-foreground border-border',
  brand: 'bg-primary/10 text-primary border-primary/20',
}


export function statusTone(status: string): StatusTone {
  const s = status.toLowerCase()
  if (['active','paid','delivered','completed','success','running','entitled','done'].includes(s)) return 'positive'
  if (['failed','dead','error','disabled','canceled','expired','removed'].includes(s)) return 'critical'
  if (['pending','warned','suspended','retrying'].includes(s)) return 'warning'
  if (['owner','admin','pro','recommended'].includes(s)) return 'brand'
  return 'neutral'
}




// The three label maps (g8 shard lib.status.* / lib.role.* / lib.dim.*) are getters --
// lazy lookup on access: every property read translates using module-level t()'s current language (en by
// default; switching to zh takes effect immediately, independent of module load order). The public shape is unchanged (index access
// on Record<string, string>), unknown keys still return undefined for callers to handle.
export const STATUS_LABEL: Record<string, string> = {
  get pending() { return t('lib.status.pending') },
  get accepted() { return t('lib.status.accepted') },
  get declined() { return t('lib.status.declined') },
  get revoked() { return t('lib.status.revoked') },
  get expired() { return t('lib.status.expired') },
  get redeemed() { return t('lib.status.redeemed') },
  get paid() { return t('lib.status.paid') },
  get canceled() { return t('lib.status.canceled') },
  get active() { return t('lib.status.active') },
  get inactive() { return t('lib.status.inactive') },
  get enabled() { return t('lib.status.enabled') },
  get disabled() { return t('lib.status.disabled') },
  get delivered() { return t('lib.status.delivered') },
  get failed() { return t('lib.status.failed') },
  get retrying() { return t('lib.status.retrying') },
  get completed() { return t('lib.status.completed') },
  get done() { return t('lib.status.done') },
  get running() { return t('lib.status.running') },
  get success() { return t('lib.status.success') },
  get error() { return t('lib.status.error') },

  get dead() { return t('lib.status.dead') },
  get warned() { return t('lib.status.warned') },
  get suspended() { return t('lib.status.suspended') },
  get removed() { return t('lib.status.removed') },
  get entitled() { return t('lib.status.entitled') },
  get refunded() { return t('lib.status.refunded') },
}


export function statusLabel(status: string): string {
  const key = status.toLowerCase()
  // Object.hasOwn guard: prototype keys ("constructor", "__proto__", ...)
  // must fall back to the raw status instead of returning a function/object
  // that React then refuses to render.
  return Object.hasOwn(STATUS_LABEL, key) ? STATUS_LABEL[key]! : status
}



/** Role -> label (the single authoritative owner/admin/member mapping; pages must not copy their own; translated by current language). */
export const ROLE_LABEL: Record<string, string> = {
  get owner() { return t('lib.role.owner') },
  get admin() { return t('lib.role.admin') },
  get member() { return t('lib.role.member') },
}


/** Meter dimension key -> label (callers fall back to showing the raw key for unknown keys; translated by current language). */
export const DIM_LABEL: Record<string, string> = {
  get tasks_monthly() { return t('lib.dim.tasksMonthly') },
  get workspaces() { return t('lib.dim.workspaces') },
  get seats() { return t('lib.dim.seats') },
  get webhooks() { return t('lib.dim.webhooks') },
}


export function dimLabel(key: string): string {
  return Object.hasOwn(DIM_LABEL, key) ? DIM_LABEL[key]! : key
}

/** Safe role label lookup (prototype keys fall back to the raw role). */
export function roleLabel(role: string): string {
  return Object.hasOwn(ROLE_LABEL, role) ? ROLE_LABEL[role]! : role
}




// Date formatting picks the locale from the current language (en default -> en-US; zh products -> zh-CN).
function dateLocale(): string {
  return currentLang() === 'zh' ? 'zh-CN' : 'en-US'
}

function parseIso(iso: string): Date | null {
  // Date-only strings are UTC midnight per ECMAScript; formatting them in a
  // negative-offset local timezone would shift the calendar day backwards.
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(iso)
  const d = m
    ? new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
    : new Date(iso)
  return Number.isNaN(d.getTime()) ? null : d
}

export function formatDate(iso: string): string {
  const d = parseIso(iso)
  if (!d) return ''
  return d.toLocaleDateString(dateLocale(), { year: 'numeric', month: '2-digit', day: '2-digit' })
}


export function formatDateTime(iso: string): string {
  const d = parseIso(iso)
  if (!d) return ''
  return d.toLocaleString(dateLocale(), {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false,
  })
}




export function browserTzLabel(): string {
  for (const nameType of ['shortOffset', 'short'] as const) {
    try {
      
      const opts = { timeZoneName: nameType } as Intl.DateTimeFormatOptions
      const parts = new Intl.DateTimeFormat(dateLocale(), opts).formatToParts(new Date())
      const label = parts.find((p) => p.type === 'timeZoneName')?.value
      if (label) return label
    } catch {
      // Try the next tier as fallback
    }
  }
  return t('lib.tz.local')
}


export function formatDateTimeTz(iso: string): string {
  return `${formatDateTime(iso)} (${browserTzLabel()})`
}

export function shortID(id: string, len = 8): string {
  return id.slice(0, len)
}
