import { useState } from 'react'
import { cn } from '../../lib/utils'
import { useT } from '../../i18n'

/** Roughly five lines of the stage's measure; past it the text eats the artwork. */
const LONG = 340

export default function Synopsis({ text, className }: { text: string; className?: string }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  if (!text) return null
  const long = text.length > LONG
  return (
    <div className={className}>
      <p className={cn('text-pretty text-foreground/90', long && !open && 'line-clamp-4')}>{text}</p>
      {long && (
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((value) => !value)}
          className="inline-flex min-h-11 items-center text-sm font-semibold underline decoration-primary underline-offset-4 md:min-h-9"
        >
          {open ? t('detail.synopsis.collapse') : t('detail.synopsis.expand')}
        </button>
      )}
    </div>
  )
}
