import * as React from 'react'
import { cn } from '../../lib/utils'

/**
 * Minimal modal. Not a Radix Dialog (the project ships no @radix-ui), but it
 * does the three things a confirm dialog cannot work without: `role="dialog"`
 * + `aria-modal` so assistive tech treats the rest of the page as inert,
 * Escape-to-close, and focus restore to the trigger.
 *
 * The fourth thing is naming, and it is wired through context rather than a
 * prop so no call site can forget it. `role="dialog"` without a name is a
 * dialog a screen reader announces as nothing at all (axe's `aria-dialog-name`
 * rule), and the title is already rendered a few lines down — the only question
 * was whether the two were connected. `DialogTitle` therefore takes the id
 * `Dialog` mints, which is why a title is not optional in practice: a dialog
 * with no `DialogTitle` has no name, and the component cannot invent one.
 */
const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex="0"]'

const DialogTitleIdContext = React.createContext<string | undefined>(undefined)

const Dialog = ({ open, onOpenChange, children }: { open: boolean; onOpenChange: (v: boolean) => void; children: React.ReactNode }) => {
  const panelRef = React.useRef<HTMLDivElement>(null)
  const restoreFocusRef = React.useRef<HTMLElement | null>(null)
  const titleId = React.useId()

  React.useEffect(() => {
    if (!open) return
    restoreFocusRef.current = document.activeElement as HTMLElement | null
    panelRef.current?.focus()
    return () => restoreFocusRef.current?.focus?.()
  }, [open])

  React.useEffect(() => {
    if (!open) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        onOpenChange(false)
        return
      }
      if (event.key !== 'Tab' || !panelRef.current) return
      // Keep focus inside: the page behind is inert to assistive tech, so it
      // must not be reachable by Tab either.
      const stops = panelRef.current.querySelectorAll<HTMLElement>(FOCUSABLE)
      if (stops.length === 0) return
      const first = stops[0]
      const last = stops[stops.length - 1]
      const active = document.activeElement
      if (event.shiftKey && (active === first || active === panelRef.current)) {
        event.preventDefault()
        last.focus()
      } else if (!event.shiftKey && active === last) {
        event.preventDefault()
        first.focus()
      }
    }
    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [open, onOpenChange])

  if (!open) return null
  return (
    <div
      className="fixed inset-0 z-dialog flex items-center justify-center animate-fade-in bg-background/80 p-4 backdrop-blur-md"
      onClick={() => onOpenChange(false)}
    >
      <DialogTitleIdContext.Provider value={titleId}>
        <div
          ref={panelRef}
          role="dialog"
          aria-modal="true"
          aria-labelledby={titleId}
          tabIndex={-1}
          className="relative max-h-full w-full max-w-lg overflow-y-auto rounded-lg bg-popover p-6 shadow-panel focus:outline-none"
          onClick={(e) => e.stopPropagation()}
        >
          {children}
        </div>
      </DialogTitleIdContext.Provider>
    </div>
  )
}

const DialogHeader = ({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) => (
  <div className={cn('flex flex-col space-y-1.5 text-center sm:text-left', className)} {...props} />
)

const DialogTitle = ({ className, id, ...props }: React.HTMLAttributes<HTMLHeadingElement>) => {
  const contextId = React.useContext(DialogTitleIdContext)
  return <h2 id={id ?? contextId} className={cn('font-display text-3xl font-bold leading-none', className)} {...props} />
}

const DialogDescription = ({ className, ...props }: React.HTMLAttributes<HTMLParagraphElement>) => (
  <p className={cn('text-sm text-muted-foreground', className)} {...props} />
)

const DialogFooter = ({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) => (
  <div className={cn('flex flex-col-reverse sm:flex-row sm:justify-end sm:gap-2 gap-2', className)} {...props} />
)

export { Dialog, DialogHeader, DialogTitle, DialogDescription, DialogFooter }
