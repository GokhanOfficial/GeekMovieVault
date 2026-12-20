import { cn } from '../../lib/utils'

/** The big condensed words that switch a page's scope (Discover, Library). */
export function wordTab(active: boolean, className?: string): string {
  return cn(
    'relative inline-flex min-h-11 shrink-0 items-baseline gap-2 whitespace-nowrap pb-2 pt-1.5 font-display text-[1.75rem] font-bold leading-none transition-colors md:text-[2.125rem]',
    'after:absolute after:inset-x-0 after:bottom-0 after:h-[3px] after:rounded-full',
    active ? 'text-foreground after:bg-primary' : 'text-foreground/60 hover:text-foreground',
    className,
  )
}
