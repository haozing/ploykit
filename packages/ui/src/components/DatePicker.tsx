import { XIcon } from 'lucide-react'
import { cn } from '../lib/utils'
import { useKitLabels } from '../labels/kit-labels'

/**
 * DatePicker: single date picker control (one of the three supplementary controls).
 *
 * Contract:
 * - value is the local calendar day as a `Date` (time ignored); onChange gives a local Date at
 *   00:00:00 of the selected day, or null when cleared.
 * - Value formatting always treats Y-M-D in the local timezone (no toISOString) -- avoiding the
 *   classic timezone bug where `toISOString().slice(0,10)` under UTC+8 turns Aug 1 into Jul 31.
 * - min / max constrain the selectable range (also by local calendar day).
 *
 * Implementation discipline: themed wrapper over the native `<input type="date">`, no calendar
 * dependency (component-selection's "if the standard library can do it, don't add a third party"
 * principle); the browser's native date picker brings accessibility and localization. Revisit with
 * its own project if a custom calendar panel is needed.
 */
export interface DatePickerProps {
  value?: Date | null
  onChange?: (date: Date | null) => void
  /** Placeholder text shown when empty (defaults to kit-labels' datePickerPlaceholder). */
  placeholder?: string
  className?: string
  disabled?: boolean
  /** When a value exists, show a clear button; clicking calls onChange(null). */
  clearable?: boolean
  /** Lower bound of the selectable range (inclusive, by day). */
  min?: Date
  /** Upper bound of the selectable range (inclusive, by day). */
  max?: Date
  /** Height tier: 'default' = h-8, 'sm' = h-7 (toolbar/compact filter bar). */
  size?: 'sm' | 'default'
  /** Passthrough to the native input (form association / label htmlFor). */
  id?: string
  name?: string
  'aria-label'?: string
  'aria-invalid'?: boolean
  'aria-describedby'?: string
}

function toLocalYMD(d: Date): string {
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

function parseLocalYMD(v: string): Date | null {
  if (!v) return null
  const d = new Date(`${v}T00:00:00`)
  return Number.isNaN(d.getTime()) ? null : d
}

export function DatePicker({
  value,
  onChange,
  placeholder,
  className,
  disabled = false,
  clearable = false,
  min,
  max,
  size = 'default',
  id,
  name,
  'aria-label': ariaLabel,
  'aria-invalid': ariaInvalid,
  'aria-describedby': ariaDescribedBy,
}: DatePickerProps) {
  const L = useKitLabels()
  const hasValue = value instanceof Date && !Number.isNaN(value.getTime())
  const ymd = hasValue ? toLocalYMD(value) : ''

  return (
    <div
      data-slot="date-picker"
      className={cn('relative inline-flex w-full', className)}
    >
      <input
        id={id}
        name={name}
        type="date"
        disabled={disabled}
        value={ymd}
        min={min ? toLocalYMD(min) : undefined}
        max={max ? toLocalYMD(max) : undefined}
        aria-label={ariaLabel}
        aria-invalid={ariaInvalid || undefined}
        aria-describedby={ariaDescribedBy}
        onChange={(e) => onChange?.(parseLocalYMD(e.target.value))}
        data-slot="date-picker-input"
        data-size={size}
        className={cn(
          'w-full min-w-0 rounded-lg border border-input bg-transparent px-2.5 py-1 text-sm transition-colors outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed disabled:bg-input/50 disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 dark:bg-input/30 data-[size=default]:h-8 data-[size=sm]:h-7 data-[size=sm]:rounded-[min(var(--radius-md),10px)]',
          // Empty value: hide the browser's built-in placeholder (yyyy/mm/dd) and use the themed placeholder copy below
          !ymd && 'text-transparent',
          clearable && hasValue && 'pr-8',
        )}
      />
      {!ymd && (
        <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-sm text-muted-foreground">
          {placeholder ?? L.datePickerPlaceholder}
        </span>
      )}
      {clearable && hasValue && (
        <button
          type="button"
          aria-label={L.datePickerClear}
          disabled={disabled}
          onClick={() => onChange?.(null)}
          className="absolute top-1/2 right-7 flex size-4 -translate-y-1/2 items-center justify-center rounded-sm text-muted-foreground hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
        >
          <XIcon className="size-3.5" />
        </button>
      )}
    </div>
  )
}
