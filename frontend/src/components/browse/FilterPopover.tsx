import { useCallback, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown } from 'lucide-react'
import { useBreakpoint } from '../../hooks/useBreakpoint'
import { cn } from '../../lib/utils'

const FOCUSABLE = 'button:not([disabled]), input:not([disabled]), select:not([disabled]), a[href]'

interface FilterPopoverProps {
  /** Visible trigger text. */
  label: ReactNode
  /** Full accessible name of the trigger; must contain the visible text. */
  triggerLabel: string
  /** Heading of the panel and its accessible name. */
  title: string
  active?: boolean
  kind?: 'dialog' | 'menu'
  align?: 'start' | 'end'
  icon?: ReactNode
  className?: string
  panelClassName?: string
  /** Text of the sheet's closing button on phones; menus close themselves. */
  doneLabel?: string
  children: (close: () => void) => ReactNode
}

/**
 * A filter button and the surface it opens: anchored under the button from
 * tablet up, a bottom sheet on a phone. The sheet is portalled because the bar
 * it lives in has a backdrop filter, which would otherwise become the
 * containing block of anything `fixed` inside it.
 */
export default function FilterPopover({
  label,
  triggerLabel,
  title,
  active = false,
  kind = 'dialog',
  align = 'start',
  icon,
  className,
  panelClassName,
  doneLabel,
  children,
}: FilterPopoverProps) {
  const [open, setOpen] = useState(false)
  const sheet = useBreakpoint() === 'base'
  const panelId = useId()
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)

  const close = useCallback(() => {
    setOpen(false)
    triggerRef.current?.focus()
  }, [])

  useEffect(() => {
    if (!open) return
    const panel = panelRef.current
    const target = panel?.querySelector<HTMLElement>('[data-autofocus]') ?? panel
    target?.focus({ preventScroll: true })
  }, [open, sheet])

  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: PointerEvent) => {
      const node = event.target as Node
      if (rootRef.current?.contains(node) || panelRef.current?.contains(node)) return
      setOpen(false)
    }
    document.addEventListener('pointerdown', onPointerDown)
    return () => document.removeEventListener('pointerdown', onPointerDown)
  }, [open])

  useEffect(() => {
    if (!open || !sheet) return
    const { overflow } = document.body.style
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = overflow
    }
  }, [open, sheet])

  const onPanelKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Escape') {
      event.stopPropagation()
      close()
      return
    }
    const nodes = Array.from(panelRef.current?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? [])
    if (nodes.length === 0) return
    const index = nodes.indexOf(document.activeElement as HTMLElement)
    if (kind === 'menu') {
      const step = { ArrowDown: index + 1, ArrowUp: index - 1, Home: 0, End: nodes.length - 1 }[event.key]
      if (step !== undefined) {
        event.preventDefault()
        nodes[(step + nodes.length) % nodes.length].focus()
      } else if (event.key === 'Tab') {
        event.preventDefault()
        close()
      }
    } else if (sheet && event.key === 'Tab') {
      // Modal on a phone: focus stays in the sheet.
      const edge = event.shiftKey ? 0 : nodes.length - 1
      if (index === edge || index === -1) {
        event.preventDefault()
        nodes[event.shiftKey ? nodes.length - 1 : 0].focus()
      }
    }
  }

  const panel = (
    <div
      ref={panelRef}
      id={panelId}
      role={kind}
      aria-label={title}
      aria-modal={kind === 'dialog' && sheet ? true : undefined}
      tabIndex={-1}
      onKeyDown={onPanelKeyDown}
      onBlur={(event) => {
        const next = event.relatedTarget as Node | null
        // Tabbing past the end of an anchored panel closes it behind you.
        if (!sheet && next && !panelRef.current?.contains(next) && !rootRef.current?.contains(next)) setOpen(false)
      }}
      className={cn(
        'overflow-y-auto overscroll-contain bg-popover text-popover-foreground shadow-panel focus:outline-none focus-visible:outline-none',
        sheet
          ? 'absolute inset-x-0 bottom-0 max-h-[85dvh] animate-fade-in-up rounded-t-2xl p-5'
          : cn(
              'absolute top-full z-10 mt-2 max-h-[calc(100dvh-11rem)] animate-fade-in rounded-lg p-5',
              align === 'end' ? 'right-0' : 'left-0',
              panelClassName,
            ),
        sheet && doneLabel && 'pb-0',
        kind === 'menu' && (sheet ? 'pb-[calc(1.25rem+env(safe-area-inset-bottom))]' : 'p-1.5'),
      )}
    >
      {sheet && <div className="section-title mb-4" aria-hidden="true">{title}</div>}
      {children(close)}
      {sheet && doneLabel && (
        <div className="sticky bottom-0 -mx-5 bg-popover px-5 pb-[calc(1.25rem+env(safe-area-inset-bottom))] pt-4">
          <button
            type="button"
            onClick={close}
            className="flex min-h-12 w-full items-center justify-center rounded-full bg-primary px-5 font-semibold text-primary-foreground"
          >
            {doneLabel}
          </button>
        </div>
      )}
    </div>
  )

  return (
    <div ref={rootRef} className={cn('relative shrink-0', className)}>
      <button
        ref={triggerRef}
        type="button"
        onClick={() => setOpen((value) => !value)}
        aria-haspopup={kind}
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        aria-label={triggerLabel}
        className={cn(
          'inline-flex min-h-11 items-center gap-1.5 rounded-full px-4 text-sm font-semibold transition-colors',
          open
            ? 'bg-foreground text-background [&_*]:text-background'
            : active
              ? 'bg-foreground/[0.14] hover:bg-foreground/20'
              : 'bg-foreground/[0.07] hover:bg-foreground/[0.14]',
        )}
      >
        {icon}
        {label}
        <ChevronDown className={cn('-mr-1 h-4 w-4 opacity-60 transition-transform', open && 'rotate-180')} aria-hidden="true" />
      </button>
      {open &&
        (sheet
          ? createPortal(
              <div className="fixed inset-0 z-dialog">
                <div className="absolute inset-0 animate-fade-in bg-background/70" aria-hidden="true" />
                {panel}
              </div>,
              document.body,
            )
          : panel)}
    </div>
  )
}
