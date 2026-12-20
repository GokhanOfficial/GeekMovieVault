import type { ReactNode } from 'react'
import { cn } from '../../lib/utils'

interface EmptyStateProps {
  title: string
  description?: ReactNode
  action?: ReactNode
  /** `alert` announces a failure; everything else is a quiet invitation. */
  role?: 'alert' | 'status'
  as?: 'h1' | 'h2'
  className?: string
}

/** Nothing here yet, or something failed: says which, and what to do next. */
export function EmptyState({ title, description, action, role, as: Heading = 'h2', className }: EmptyStateProps) {
  return (
    <div role={role} className={cn('flex min-h-[45vh] flex-col items-start justify-center gap-4 py-12', className)}>
      <Heading className="display-title max-w-[18ch] text-5xl">{title}</Heading>
      {description && <div className="max-w-[60ch] text-muted-foreground">{description}</div>}
      {action && <div className="mt-2 flex flex-wrap gap-3">{action}</div>}
    </div>
  )
}
