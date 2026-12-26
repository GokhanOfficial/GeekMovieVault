import { useEffect, useRef, useState, type ReactNode } from 'react'
import { cancelUnfinishedImage } from '../../lib/cancelImage'
import { tmdbSize } from '../../lib/image'
import { cn } from '../../lib/utils'

interface SourcesSheetProps {
  /** Id of the heading inside, which names the dialog. */
  labelledBy: string
  onClose: () => void
  /** The sheet is lit by what it is about to play, like the rest of the room. */
  artwork?: string
  children: ReactNode
}

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])'

/**
 * Where a source is chosen: a side sheet on a wide screen, a bottom sheet on a
 * phone. The page stays where it was underneath, so choosing an episode never
 * costs the viewer their place in the list.
 */
export default function SourcesSheet({ labelledBy, onClose, artwork, children }: SourcesSheetProps) {
  const panelRef = useRef<HTMLDivElement>(null)
  const onCloseRef = useRef(onClose)
  const [entered, setEntered] = useState(false)

  useEffect(() => {
    onCloseRef.current = onClose
  }, [onClose])

  useEffect(() => {
    const trigger = document.activeElement as HTMLElement | null
    panelRef.current?.focus({ preventScroll: true })
    const frame = requestAnimationFrame(() => setEntered(true))

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.stopPropagation()
        onCloseRef.current()
        return
      }
      if (event.key !== 'Tab' || !panelRef.current) return
      const items = [...panelRef.current.querySelectorAll<HTMLElement>(FOCUSABLE)]
      if (items.length === 0) return
      const first = items[0]
      const last = items[items.length - 1]
      const inside = panelRef.current.contains(document.activeElement)
      if (event.shiftKey && (document.activeElement === first || document.activeElement === panelRef.current || !inside)) {
        event.preventDefault()
        last.focus()
      } else if (!event.shiftKey && (document.activeElement === last || !inside)) {
        event.preventDefault()
        first.focus()
      }
    }
    document.addEventListener('keydown', onKeyDown)

    // Where a scrollbar takes width, its gutter is kept while the page is locked
    // so nothing jumps sideways.
    const root = document.documentElement
    const hasScrollbar = window.innerWidth > root.clientWidth
    const before = { overflow: root.style.overflow, gutter: root.style.scrollbarGutter }
    root.style.overflow = 'hidden'
    if (hasScrollbar) root.style.scrollbarGutter = 'stable'

    return () => {
      cancelAnimationFrame(frame)
      document.removeEventListener('keydown', onKeyDown)
      root.style.overflow = before.overflow
      root.style.scrollbarGutter = before.gutter
      if (trigger?.isConnected) trigger.focus({ preventScroll: true })
    }
  }, [])

  return (
    // Above ArtPlayer's own "wide" mode, which sits at z-index 9999.
    <div className="fixed inset-0 z-[10000]">
      <div
        aria-hidden="true"
        onClick={onClose}
        className={cn('absolute inset-0 bg-black/60 transition-opacity duration-200', entered ? 'opacity-100' : 'opacity-0')}
      />
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={labelledBy}
        tabIndex={-1}
        className={cn(
          'absolute inset-x-0 bottom-0 flex max-h-[85dvh] min-h-[50dvh] flex-col overflow-hidden rounded-t-2xl bg-popover shadow-panel outline-none transition-[transform,opacity] duration-200 ease-out',
          'md:inset-y-0 md:left-auto md:right-0 md:max-h-none md:w-[33rem] md:rounded-none',
          entered ? 'translate-x-0 translate-y-0 opacity-100' : 'translate-y-6 opacity-0 md:translate-x-6 md:translate-y-0',
        )}
      >
        {artwork && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-0 top-0 h-72 [mask-image:linear-gradient(to_bottom,black,transparent)]"
          >
            <img
              ref={cancelUnfinishedImage}
              src={tmdbSize(artwork, 'w300')}
              alt=""
              decoding="async"
              fetchPriority="low"
              className="h-full w-full scale-125 object-cover opacity-50 blur-3xl saturate-150"
            />
          </div>
        )}
        <div className="relative flex min-h-0 flex-1 flex-col">{children}</div>
      </div>
    </div>
  )
}
