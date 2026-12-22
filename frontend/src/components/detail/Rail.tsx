import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { cn } from '../../lib/utils'
import { useT } from '../../i18n'

interface RailProps {
  title: string
  children: ReactNode
  className?: string
}

/**
 * A titled row that runs off the right edge of the room. It starts on the page
 * gutter and bleeds past it, so a cut-off item says there is more.
 */
export default function Rail({ title, children, className }: RailProps) {
  const t = useT()
  const titleId = useId()
  const scrollerRef = useRef<HTMLUListElement>(null)
  const [edges, setEdges] = useState({ start: true, end: true })

  const measure = useCallback(() => {
    const el = scrollerRef.current
    if (!el) return
    const start = el.scrollLeft <= 4
    const end = el.scrollLeft + el.clientWidth >= el.scrollWidth - 4
    setEdges((prev) => (prev.start === start && prev.end === end ? prev : { start, end }))
  }, [])

  useEffect(() => {
    measure()
    window.addEventListener('resize', measure)
    return () => window.removeEventListener('resize', measure)
  }, [measure, children])

  const page = (direction: 1 | -1) => {
    const el = scrollerRef.current
    el?.scrollBy?.({ left: direction * el.clientWidth * 0.8, behavior: 'smooth' })
  }

  const arrow =
    'flex h-11 w-11 items-center justify-center rounded-full bg-foreground/[0.07] transition-colors hover:bg-foreground/15 disabled:pointer-events-none disabled:opacity-30'

  return (
    <section aria-labelledby={titleId} className={className}>
      <div className="gutter mb-5 flex min-h-11 items-center justify-between gap-4">
        <h2 id={titleId} className="section-title">
          {title}
        </h2>
        {!(edges.start && edges.end) && (
          <div className="hidden gap-2 md:flex">
            <button type="button" className={arrow} onClick={() => page(-1)} disabled={edges.start} aria-label={t('detail.rail.scrollBack', { title })}>
              <ChevronLeft className="h-5 w-5" aria-hidden="true" />
            </button>
            <button type="button" className={arrow} onClick={() => page(1)} disabled={edges.end} aria-label={t('detail.rail.scrollForward', { title })}>
              <ChevronRight className="h-5 w-5" aria-hidden="true" />
            </button>
          </div>
        )}
      </div>
      {/* A row of portraits holds nothing focusable, so the scroller itself has
          to take focus or the keyboard cannot reach the far end. */}
      <ul
        ref={scrollerRef}
        onScroll={measure}
        // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
        tabIndex={0}
        aria-labelledby={titleId}
        className={cn('no-scrollbar gutter flex scroll-px-[var(--gutter)] gap-4 overflow-x-auto overscroll-x-contain pb-1 md:gap-5')}
      >
        {children}
      </ul>
    </section>
  )
}
