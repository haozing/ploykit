
import { type ReactNode } from 'react'
import { Inbox, TriangleAlert } from 'lucide-react'
import { cn } from '../lib/utils'
import { Button } from './ui/button'
import { Spinner } from './ui/spinner'
import { useKitLabels } from '../labels/kit-labels'
import {
  Empty, EmptyHeader, EmptyMedia, EmptyTitle, EmptyDescription, EmptyContent,
} from './ui/empty'



export function PageHeader({ title, description, actions, leading, titleClassName }: {
  title: string; description?: string; actions?: ReactNode
  /** Slot at the start of the title row (e.g. back arrow / badge), rendered before h1 and vertically centered with the title. */
  leading?: ReactNode
  /** Classes appended to h1 (orkome adoption report #4: migration seam for existing consumer behavior
   *  such as truncating long names, dimming archived state). Built-in min-w-0 ensures truncate works inside a flex row. */
  titleClassName?: string
}) {
  return (
    <div className="mb-6 flex flex-wrap items-start justify-between gap-4">
      {/* leading and h1 share the title row (items-center alignment); without leading the structure degrades to the original single-column layout. */}
      <div className="min-w-0">
        <div className="flex items-center gap-3">
          {leading}
          <h1 className={cn('min-w-0 truncate text-2xl font-bold text-foreground', titleClassName)} title={title}>{title}</h1>
        </div>
        {description && <p className="mt-1 max-w-2xl text-sm text-muted-foreground">{description}</p>}
      </div>
      {actions && <div className="flex shrink-0 gap-2">{actions}</div>}
    </div>
  )
}

export function PageLoading({ label }: { label?: string }) {
  const L = useKitLabels()
  const text = label ?? L.pageLoading
  return (
    <div className="flex items-center justify-center py-12" role="status" aria-live="polite">
      <Spinner className="size-6 text-primary" />
      <span className="ml-3 text-sm text-muted-foreground">{text}</span>
    </div>
  )
}

export function PageEmpty({ label, hint }: { label?: string; hint?: string }) {
  const L = useKitLabels()
  const text = label ?? L.pageEmpty
  return (
    <Empty className="py-8">
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <Inbox aria-hidden="true" />
        </EmptyMedia>
        <EmptyTitle>{text}</EmptyTitle>
        {hint && <EmptyDescription>{hint}</EmptyDescription>}
      </EmptyHeader>
    </Empty>
  )
}

export function PageError({ message, onRetry, retryLabel }: { message: string; onRetry?: () => void; retryLabel?: string }) {
  const L = useKitLabels()
  return (
    <Empty className="py-8" role="alert">
      <EmptyHeader>
        <EmptyMedia variant="icon" className="bg-destructive/10 text-destructive">
          <TriangleAlert aria-hidden="true" />
        </EmptyMedia>
        <EmptyTitle className="text-destructive">{message}</EmptyTitle>
        {onRetry && (
          <EmptyContent>
            <Button variant="outline" onClick={onRetry}>{retryLabel ?? L.pageRetry}</Button>
          </EmptyContent>
        )}
      </EmptyHeader>
    </Empty>
  )
}
