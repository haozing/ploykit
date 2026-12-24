import * as React from 'react'
import { useRef } from 'react'
import { Combobox } from '@base-ui/react/combobox'
import { CheckIcon, ChevronDownIcon, SearchIcon, XIcon } from 'lucide-react'
import { cn } from '../lib/utils'
import { useKitLabels } from '../labels/kit-labels'

/**
 * SearchSelect: searchable single-select dropdown (one of the three supplementary controls).
 *
 * Contract (stable for consumers):
 * - options are `{ value, label }`, value supports string | number; the trigger button shows the label.
 * - Controlled value allows null / undefined (unselected); onChange gives the raw value when selected and
 *   null when cleared (the clearable X) -- consumers need no empty-object checks.
 * - When searchable, a search box appears at the top of the popup and filters by option text (Base UI
 *   Combobox built-in filtering). For rich-text labels (ReactNode), also provide textValue as the
 *   string source for search/input display, otherwise it falls back to String(value).
 * - This component only does synchronous client-side filtering; debounce and race cancellation for
 *   server-side search are the consumer's responsibility.
 * - Copy comes from kit-labels (searchSelect* keys); component-level props take precedence over the Provider.
 *
 * Implementation discipline: Base UI Combobox primitive (keyboard navigation / ARIA combobox semantics /
 * built-in filtering); styles use only semantic token classes (covered by the semantic-tokens contract test).
 */
export interface SearchSelectOption<TValue extends string | number = string> {
  value: TValue
  label: React.ReactNode
  /** Plain text used for type-to-filter and input stringification when label is
   *  not a string (e.g. JSX). Falls back to String(value). */
  textValue?: string
  /** This option is disabled (still shown, for scenarios like "no permission / deactivated"). */
  disabled?: boolean
}

export interface SearchSelectProps<TValue extends string | number = string> {
  options: SearchSelectOption<TValue>[]
  value: TValue | null | undefined
  onChange: (value: TValue | null) => void
  placeholder?: string
  disabled?: boolean
  /** When selected, show a clear button on the right of the trigger button; clicking calls onChange(null). */
  clearable?: boolean
  /** Render a search input at the top of the popup (filter by label). */
  searchable?: boolean
  /** Outer container class (width/layout supplied by the consumer). */
  className?: string
  /** Trigger button class (overrides trigger visuals). */
  triggerClassName?: string
  /** Trigger button aria-label (required when no visible label is rendered, for screen readers). */
  triggerAriaLabel?: string
  /** Empty-state copy override (defaults to kit-labels' searchSelectEmpty). */
  emptyText?: string
  /** Search box placeholder override (defaults to kit-labels' searchSelectSearchPlaceholder). */
  searchPlaceholder?: string
  /** Trigger button height tier: 'default' = h-8, 'sm' = h-7 (toolbar/compact filter bar). */
  size?: 'sm' | 'default'
  /** Passthrough to the trigger button (form association / label htmlFor). */
  id?: string
  name?: string
}

export function SearchSelect<TValue extends string | number = string>({
  options,
  value,
  onChange,
  placeholder,
  disabled = false,
  clearable = false,
  searchable = false,
  className,
  triggerClassName,
  triggerAriaLabel,
  emptyText,
  searchPlaceholder,
  size = 'default',
  id,
  name,
}: SearchSelectProps<TValue>) {
  const L = useKitLabels()
  // The options array is often rebuilt inline by consumers (map output); cannot compare by reference:
  // match the selected item by business value so highlight/display still works across references.
  const found = options.find((o) => o.value === value) ?? null
  // Keep the last known option for the controlled value so async/paged option
  // lists that no longer contain the selected row still display its label and
  // keep the clear button / hidden input value intact.
  const selectedRef = useRef<SearchSelectOption<TValue> | null>(null)
  if (found) selectedRef.current = found
  else if (value === null || value === undefined) selectedRef.current = null
  const selected = found ?? (selectedRef.current && selectedRef.current.value === value ? selectedRef.current : null)
  const optionText = (o: SearchSelectOption<TValue>): string =>
    o.textValue ?? (typeof o.label === 'string' || typeof o.label === 'number' ? String(o.label) : String(o.value))

  return (
    <Combobox.Root<SearchSelectOption<TValue>>
      items={options}
      value={selected}
      onValueChange={(next) => {
        const nextValue = next ? next.value : null
        if (nextValue === value) return
        onChange(nextValue)
      }}
      itemToStringLabel={optionText}
      isItemEqualToValue={(item, v) => item?.value === v?.value}
      disabled={disabled}
      name={name}
      // The popup is anchored to the trigger button's width; long options scroll inside the popup itself
      modal={false}
    >
      <div data-slot="search-select" className={cn('relative w-full', className)}>
        <Combobox.Trigger
          id={id}
          aria-label={triggerAriaLabel}
          data-slot="search-select-trigger"
          data-size={size}
          data-placeholder={selected ? undefined : ''}
          className={cn(
            'flex w-full items-center justify-between gap-1.5 rounded-lg border border-input bg-transparent py-2 pr-2 pl-2.5 text-sm whitespace-nowrap transition-colors outline-none select-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 data-placeholder:text-muted-foreground data-[size=default]:h-8 data-[size=sm]:h-7 dark:bg-input/30 dark:hover:bg-input/50 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*="size-"])]:size-4',
            clearable && selected !== null && 'pr-9',
            triggerClassName,
          )}
        >
          {/* Base UI contract: the Value's children take precedence over placeholder, so when both are given the
            * placeholder has no effect -- empty-state copy falls back inside children. */}
          <Combobox.Value>
            {(v: SearchSelectOption<TValue> | null | undefined) => (
              <span className="line-clamp-1 flex-1 text-left">
                {v?.label ?? (placeholder ?? L.searchSelectPlaceholder)}
              </span>
            )}
          </Combobox.Value>
          <Combobox.Icon className="shrink-0 text-muted-foreground">
            <ChevronDownIcon className="size-4" />
          </Combobox.Icon>
        </Combobox.Trigger>

        {/* The clear control must be a sibling of Trigger: Clear renders a <button>, and nesting it inside Trigger
          * (also a button) is invalid HTML. Absolutely positioned over the inner right edge of the trigger. */}
        {clearable && selected !== null && (
          <Combobox.Clear
            aria-label={L.searchSelectClear}
            data-slot="search-select-clear"
            className="absolute top-1/2 right-7 z-10 flex size-4 -translate-y-1/2 items-center justify-center rounded-sm text-muted-foreground hover:text-foreground disabled:pointer-events-none disabled:opacity-50"
          >
            <XIcon className="size-3.5" />
          </Combobox.Clear>
        )}

        <Combobox.Portal>
          <Combobox.Positioner side="bottom" sideOffset={4} align="start" className="isolate z-50">
            <Combobox.Popup
              data-slot="search-select-content"
              className="relative isolate z-50 flex max-h-(--available-height) w-(--anchor-width) min-w-40 max-w-(--available-width) origin-(--transform-origin) flex-col overflow-hidden rounded-lg bg-popover text-popover-foreground shadow-md ring-1 ring-foreground/10 duration-100 data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95"
            >
              {searchable && (
                <div className="relative border-b p-1.5">
                  <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground" />
                  <Combobox.Input
                    data-slot="search-select-input"
                    placeholder={searchPlaceholder ?? L.searchSelectSearchPlaceholder}
                    className="h-7 w-full rounded-md border-0 bg-transparent pl-6 text-sm outline-none placeholder:text-muted-foreground"
                  />
                </div>
              )}
              <Combobox.Empty>
                <div className="px-3 py-6 text-center text-sm text-muted-foreground">
                  {emptyText ?? L.searchSelectEmpty}
                </div>
              </Combobox.Empty>
              <Combobox.List
                data-slot="search-select-list"
                className="overflow-y-auto overscroll-contain p-1 empty:p-0"
              >
                {(item: SearchSelectOption<TValue>) => (
                  <Combobox.Item
                    key={String(item.value)}
                    value={item}
                    disabled={item.disabled}
                    className="relative flex w-full cursor-default items-center gap-1.5 rounded-md py-1 pr-8 pl-1.5 text-sm outline-hidden select-none data-highlighted:bg-accent data-highlighted:text-accent-foreground data-disabled:pointer-events-none data-disabled:opacity-50"
                  >
                    <span className="flex-1 truncate">{item.label}</span>
                    <Combobox.ItemIndicator
                      render={
                        <span className="pointer-events-none absolute right-2 flex size-4 items-center justify-center" />
                      }
                    >
                      <CheckIcon className="pointer-events-none" />
                    </Combobox.ItemIndicator>
                  </Combobox.Item>
                )}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </div>
    </Combobox.Root>
  )
}
