
import type { ReactNode } from 'react'
import { cn } from '../lib/utils'
import {
  Card, CardHeader, CardTitle, CardDescription, CardAction, CardContent,
} from './ui/card'

export interface SettingsCardProps {
  title: ReactNode
  description?: ReactNode
  
  cta?: ReactNode
  
  danger?: boolean
  
  bodyClassName?: string
  children: ReactNode
}

export function SettingsCard({
  title, description, cta, danger, bodyClassName, children,
}: SettingsCardProps) {
  return (
    <Card className="my-4 w-full text-left" size="sm">
      <CardHeader>
        {/* G7.1: block card title raised to h2 (document outline level below PageHeader h1),
          * via card.tsx CardTitle's polymorphic as; styles/props unchanged. */}
        <h2 data-slot="card-title" className={cn('flex items-center gap-2 font-semibold leading-none tracking-tight', danger && 'text-destructive')}>{title}</h2>
        {description && (
          <CardDescription className={cn(danger && 'text-destructive/80')}>
            {description}
          </CardDescription>
        )}
        {cta && <CardAction>{cta}</CardAction>}
      </CardHeader>
      <CardContent className={cn('text-left', bodyClassName)}>{children}</CardContent>
    </Card>
  )
}
