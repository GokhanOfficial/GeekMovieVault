import { cn } from '../../lib/utils'

/** A projector throwing its beam: two reels are implied, only the light is drawn. */
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" className={cn('h-8 w-8', className)} aria-hidden="true">
      <circle cx="9" cy="16" r="7" className="fill-primary" />
      <circle cx="9" cy="16" r="2.6" className="fill-background" />
      <path d="M18 12.5 31 6v20l-13-6.5z" className="fill-primary" opacity=".55" />
    </svg>
  )
}

export default function Brand({ className }: { className?: string }) {
  return (
    <span className={cn('inline-flex items-center gap-2.5', className)}>
      <BrandMark />
      <span className="font-display text-[1.75rem] font-extrabold leading-none">Movie Archive</span>
    </span>
  )
}
