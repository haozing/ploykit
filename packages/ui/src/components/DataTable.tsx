
import { Fragment, type ReactNode } from 'react'
import { cn } from '../lib/utils'
import { PageEmpty } from './Page'
import { Skeleton } from './ui/skeleton'
import { Button } from './ui/button'
import { useKitLabels } from '../labels/kit-labels'

export interface Column<T> {
  key: string
  header: ReactNode
  render?: (row: T) => ReactNode
  className?: string
}


export interface DataTablePagination {
  page: number
  pageSize: number
  total: number
  onPageChange: (page: number) => void
  /**
   * Page-size change callback. When provided, a page-size selector appears on the right side of the
   * pagination bar (options from pageSizeOptions, default [10, 20, 50, 100]).
   */
  onPageSizeChange?: (pageSize: number) => void
  /** Page-size candidates; rendered only when onPageSizeChange exists. */
  pageSizeOptions?: number[]
}

export interface DataTableProps<T> {
  columns: Column<T>[]
  rows: T[]
  /** Row key generator. The second argument is the row's index in rows, used to form a unique key when multiple rows share a business key (e.g. several versions of the same code). Fewer-parameter callbacks remain compatible. */
  rowKey: (row: T, index: number) => string
  loading?: boolean
  empty?: ReactNode
  /** Whole-row click callback. When passed, rows show a pointer cursor on hover. */
  onRowClick?: (row: T) => void
  /**
   * Expanded-row extension point: called per row; when it returns non-null, insert an expanded row
   * below that row (a single td with colSpan covering all columns). Expanded/collapsed state is
   * expressed by the caller using the row data (return null for collapsed rows to render nothing) --
   * this component holds no internal expanded state.
   */
  renderExpanded?: (row: T, index: number) => ReactNode

  pagination?: DataTablePagination
}

export function DataTable<T>({ columns, rows, rowKey, loading = false, empty, onRowClick, renderExpanded, pagination }: DataTableProps<T>) {
  const L = useKitLabels()
  
  const stalePage =
    !!pagination && !loading && rows.length === 0 && (pagination.total > 0 || pagination.page > 1)
  if (!loading && rows.length === 0 && !stalePage) {
    return <>{empty ?? <PageEmpty />}</>
  }
  const lastPage = pagination ? Math.max(1, Math.ceil(pagination.total / Math.max(1, pagination.pageSize))) : 1
  return (
    
    <div className="bg-card rounded-lg border overflow-hidden">
      {/* X1 (admin-ui volume): the container only keeps rounded-corner clipping; the table itself goes in
        * an inner horizontal scroll layer -- with a narrow viewport or long content (very long names/event
        * codes), overflow-hidden clips the right-hand columns (usually actions) into unreachable territory
        * with no scroll exit (common root cause of S1 across users/workspaces/orders/webhook-deliveries/
        * sso/overview). */}
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b bg-muted/50 text-left text-muted-foreground">
              {columns.map((col) => (
                <th key={col.key} className={cn('px-4 py-3 font-medium whitespace-nowrap', col.className)}>{col.header}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {loading ? (
              <tr className="border-b last:border-0">
                {columns.map((col) => (
                  <td key={col.key} className={cn('px-4 py-3', col.className)}>
                    <Skeleton className="h-4 w-full" />
                  </td>
                ))}
              </tr>
            ) : stalePage ? (
              <tr>
                <td colSpan={columns.length} className="px-4 py-8 text-center text-sm text-muted-foreground">
                  {L.emptyState}
                </td>
              </tr>
            ) : (
              rows.map((row, index) => {
                const expanded = renderExpanded ? renderExpanded(row, index) : null
                return (
                  <Fragment key={rowKey(row, index)}>
                    <tr
                      className={cn('border-b last:border-0 hover:bg-muted/30', onRowClick && 'cursor-pointer')}
                      onClick={onRowClick ? () => onRowClick(row) : undefined}
                    >
                      {columns.map((col) => (
                        <td key={col.key} className={cn('px-4 py-3', col.className)}>
                          {col.render ? col.render(row) : String((row as Record<string, unknown>)[col.key] ?? '')}
                        </td>
                      ))}
                    </tr>
                    {expanded !== null && (
                      <tr className="border-b last:border-0" data-slot="data-table-expanded-row">
                        <td colSpan={columns.length} className="px-4 py-3">
                          {expanded}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                )
              })
            )}
          </tbody>
        </table>
      </div>
      {pagination && (
        <div
          data-slot="data-table-pagination"
          aria-busy={loading || undefined}
          className="flex items-center justify-between border-t px-4 py-3 text-sm text-muted-foreground"
        >
          {/* B-users-8: do not show the fake total "total 0 - page 1/1" while loading -- dim it to a loading label */}
          {loading ? (
            <span>{L.paginationLoading}</span>
          ) : (
            <span>
              {L.paginationTotal(pagination.total, pagination.page, lastPage)}
            </span>
          )}
          <div className="flex gap-2">
            {pagination.onPageSizeChange && (
              <select
                data-slot="data-table-page-size"
                aria-label={L.pageSizeAria}
                value={pagination.pageSize}
                disabled={loading}
                onChange={(e) => pagination.onPageSizeChange?.(Number(e.target.value))}
                className="h-7 rounded-md border border-input bg-transparent px-1.5 text-sm text-foreground outline-none focus-visible:border-ring disabled:opacity-50 dark:bg-input/30"
              >
                {(pagination.pageSizeOptions ?? [10, 20, 50, 100]).map((n) => (
                  <option key={n} value={n}>
                    {L.pageSizeOption(n)}
                  </option>
                ))}
              </select>
            )}
            <Button
              size="sm"
              variant="outline"
              disabled={loading || pagination.page <= 1}
              onClick={() => pagination.onPageChange(pagination.page - 1)}
            >
              {L.previousPage}
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={loading || pagination.page >= lastPage}
              onClick={() => pagination.onPageChange(pagination.page + 1)}
            >
              {L.nextPage}
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}
