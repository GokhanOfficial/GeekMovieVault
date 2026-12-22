import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Check, ListPlus, Plus } from 'lucide-react'
import { cn } from '../../lib/utils'
import type { TitleLibrary } from './useTitleLibrary'
import { useT } from '../../i18n'

interface CollectionMenuProps {
  library: TitleLibrary
  /** The shared look of the library cluster's buttons. */
  buttonClassName: string
}

export default function CollectionMenu({ library, buttonClassName }: CollectionMenuProps) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const [name, setName] = useState('')
  const rootRef = useRef<HTMLDivElement>(null)
  const buttonRef = useRef<HTMLButtonElement>(null)
  const count = library.collectionIds.length

  useEffect(() => {
    if (!open) return
    const onPointer = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setOpen(false)
      buttonRef.current?.focus()
    }
    document.addEventListener('pointerdown', onPointer)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', onPointer)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  const onSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const trimmed = name.trim()
    if (!trimmed) return
    if (await library.createCollection(trimmed)) setName('')
  }

  return (
    <div ref={rootRef} className="flex">
      <button
        ref={buttonRef}
        type="button"
        onClick={() => setOpen((value) => !value)}
        aria-expanded={open}
        aria-controls="collection-menu"
        className={cn(buttonClassName, 'flex-1', count > 0 && 'text-primary')}
      >
        <ListPlus className="h-5 w-5" aria-hidden="true" />
        <span>
          {count > 0 ? t('detail.collections.buttonCount', { total: count }) : t('detail.collections.button')}
        </span>
      </button>

      {open && (
        <div
          id="collection-menu"
          role="group"
          aria-label={t('detail.collections.mine')}
          className="absolute bottom-full right-0 z-30 mb-2 w-full min-w-64 max-w-80 animate-fade-in rounded-lg bg-popover p-2 text-left shadow-panel"
        >
          {library.collections.length === 0 ? (
            <p className="px-3 py-2 text-sm text-muted-foreground">
              {t('detail.collections.empty')}
            </p>
          ) : (
            <ul className="max-h-60 overflow-y-auto overscroll-contain">
              {library.collections.map((list) => {
                const checked = library.collectionIds.includes(list.id)
                return (
                  <li key={list.id}>
                    <button
                      type="button"
                      aria-pressed={checked}
                      disabled={library.busy === `collection-${list.id}`}
                      onClick={() => void library.toggleCollection(list)}
                      className="flex min-h-11 w-full items-center gap-3 rounded-md px-3 text-left text-sm font-medium hover:bg-accent disabled:opacity-50"
                    >
                      <span
                        aria-hidden="true"
                        className={cn(
                          'flex h-5 w-5 shrink-0 items-center justify-center rounded-sm',
                          checked
                            ? 'bg-primary text-primary-foreground'
                            : 'shadow-[inset_0_0_0_1.5px_hsl(var(--muted-foreground))]',
                        )}
                      >
                        {checked && <Check className="h-3.5 w-3.5" strokeWidth={3} />}
                      </span>
                      <span className="truncate">{list.name}</span>
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
          <form onSubmit={(event) => void onSubmit(event)} className="mt-2 flex gap-2 border-t border-border pt-2">
            <input
              type="text"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder={t('detail.collections.placeholder')}
              aria-label={t('detail.collections.nameLabel')}
              maxLength={80}
              className="h-11 min-w-0 flex-1 rounded-md bg-foreground/[0.07] px-3 text-base placeholder:text-muted-foreground md:text-sm"
            />
            <button
              type="submit"
              disabled={!name.trim() || library.busy === 'collection-create'}
              aria-label={t('detail.collections.create')}
              className="flex h-11 w-11 shrink-0 items-center justify-center rounded-md bg-foreground text-background transition-opacity disabled:opacity-30"
            >
              <Plus className="h-5 w-5" aria-hidden="true" />
            </button>
          </form>
        </div>
      )}
    </div>
  )
}
