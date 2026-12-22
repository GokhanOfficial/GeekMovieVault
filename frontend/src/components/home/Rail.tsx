import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight, Loader2 } from 'lucide-react'
import { useT } from '../../i18n'
import { cn } from '../../lib/utils'

interface RailProps {
  title: string
  subtitle?: ReactNode
  /** Sits at the end of the heading line. */
  action?: ReactNode
  /** The order is the content (a top ten), so the list says so. */
  ordered?: boolean
  /** More items can be fetched past the last one. */
  hasMore?: boolean
  loading?: boolean
  /** Called when less than one screenful is left to scroll. */
  onNearEnd?: () => void
  className?: string
  children: ReactNode
}

/**
 * A shelf you push sideways.
 *
 * Scrolling is the browser's own (touch, trackpad, shift-wheel, keyboard); the
 * arrows only call `scrollBy`. The scroller spans the full width and carries the
 * gutter as padding, so cards start on the page's edge and bleed off both sides
 * once moving. `scroll-padding` repeats the gutter: snapping ignores padding,
 * and without it the first card snaps flush against the window.
 * `relative` keeps visually-hidden text (absolute) inside the scroller's clip.
 */
export default function Rail({
  title,
  subtitle,
  action,
  ordered = false,
  hasMore = false,
  loading = false,
  onNearEnd,
  className,
  children,
}: RailProps) {
  const t = useT()
  const scroller = useRef<HTMLElement | null>(null)
  const [edges, setEdges] = useState({ start: true, end: false })
  const List = ordered ? 'ol' : 'ul'

  const measure = useCallback(() => {
    const el = scroller.current
    if (!el) return
    const start = el.scrollLeft <= 4
    const end = el.scrollLeft + el.clientWidth >= el.scrollWidth - 4
    setEdges((prev) => (prev.start === start && prev.end === end ? prev : { start, end }))
  }, [])

  useEffect(() => {
    measure()
    const el = scroller.current
    if (!el) return
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [measure, children])

  /** `ahead` is how far the row is about to travel. */
  const prefetch = (ahead = 0) => {
    const el = scroller.current
    if (!el || !hasMore || loading || !onNearEnd) return
    const left = el.scrollWidth - el.clientWidth - el.scrollLeft - ahead
    if (left < el.clientWidth) onNearEnd()
  }

  const move = (direction: -1 | 1) => {
    const el = scroller.current
    if (!el) return
    const distance = Math.round(el.clientWidth * 0.82)
    if (direction === 1) prefetch(distance)
    // No `behavior`: the element's CSS decides, so reduced motion is honoured.
    el.scrollBy?.({ left: direction * distance })
  }

  const canNext = !edges.end || hasMore

  return (
    <section className={cn('group/rail', className)} aria-label={title}>
      <div className="gutter mb-4 flex items-baseline gap-x-4">
        <h2 className="section-title">{title}</h2>
        {subtitle && <p className="hidden truncate text-sm text-muted-foreground md:block">{subtitle}</p>}
        {action && <div className="ml-auto shrink-0">{action}</div>}
      </div>

      <div className="relative">
        <List
          ref={scroller as React.RefObject<never>}
          onScroll={() => {
            measure()
            prefetch()
          }}
          className="gutter no-scrollbar relative -my-1 flex snap-x snap-proximity gap-4 overflow-x-auto overscroll-x-contain scroll-smooth py-1 [scroll-padding-inline:var(--gutter)] md:gap-5"
        >
          {children}
        </List>
        <Arrow side="left" label={t('home.rail.previous', { title })} disabled={edges.start} onClick={() => move(-1)} />
        <Arrow
          side="right"
          label={t('home.rail.next', { title })}
          disabled={!canNext}
          loading={loading && edges.end}
          onClick={() => move(1)}
        />
      </div>
    </section>
  )
}

interface ArrowProps {
  side: 'left' | 'right'
  label: string
  disabled: boolean
  loading?: boolean
  onClick: () => void
}

/**
 * Lives in the gutter and shows up with the pointer or the keyboard. Touch has
 * the row itself, so there it is not rendered at all. `aria-disabled` rather
 * than `disabled`: reaching the end must not throw keyboard focus away.
 */
function Arrow({ side, label, disabled, loading, onClick }: ArrowProps) {
  const Icon = side === 'left' ? ChevronLeft : ChevronRight
  return (
    <button
      type="button"
      onClick={disabled ? undefined : onClick}
      aria-disabled={disabled}
      aria-label={label}
      className={cn(
        'group/arrow absolute bottom-14 top-0 z-10 flex w-[max(var(--gutter),3.5rem)] items-center justify-center opacity-0 transition-opacity duration-200 focus-visible:outline-none [@media(hover:none)]:hidden',
        side === 'left' ? 'left-0' : 'right-0',
        disabled ? 'pointer-events-none focus-visible:opacity-40' : 'focus-visible:opacity-100 group-hover/rail:opacity-100',
      )}
    >
      <span className="flex h-12 w-12 items-center justify-center rounded-full bg-background/85 text-foreground shadow-[0_0_0_1px_hsl(var(--foreground)/0.15)] transition-colors group-hover/arrow:bg-foreground group-hover/arrow:text-background group-focus-visible/arrow:outline group-focus-visible/arrow:outline-2 group-focus-visible/arrow:outline-offset-2 group-focus-visible/arrow:outline-primary">
        {loading ? (
          <Loader2 className="h-5 w-5 animate-spin" aria-hidden="true" />
        ) : (
          <Icon className="h-6 w-6" aria-hidden="true" />
        )}
      </span>
    </button>
  )
}

/** One slot of a rail. */
export function RailItem({ className, children }: { className?: string; children: ReactNode }) {
  return <li className={cn('shrink-0 snap-start', className)}>{children}</li>
}

/** Slot widths, shared by the rows and their skeletons. */
export const SLOT = {
  poster: 'w-[34vw] max-w-[9.5rem] md:w-[10.5rem] md:max-w-none xl:w-[11.25rem] 2xl:w-[12.25rem]',
  large: 'w-[46vw] max-w-[12.5rem] md:w-[14rem] md:max-w-none xl:w-[15.5rem] 2xl:w-[17rem]',
  still: 'w-[70vw] max-w-[18rem] md:w-[19rem] md:max-w-none xl:w-[20.5rem] 2xl:w-[22rem]',
  feature: 'w-[82vw] max-w-[24rem] md:w-[27rem] md:max-w-none xl:w-[31rem] 2xl:w-[35rem]',
} as const
