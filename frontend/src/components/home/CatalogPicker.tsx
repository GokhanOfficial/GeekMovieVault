import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Search, X } from 'lucide-react'
import { MEDIA_TYPE_LABEL, toMediaTypeFilter, type AddonCatalogMeta, type Genre } from '../../api/media'
import { cn } from '../../lib/utils'
import { catalogKey, groupCatalogs } from './catalogGroups'
import { foldName, stripEmoji } from './text'
import { useT } from '../../i18n'

interface CatalogPickerProps {
  catalogs: AddonCatalogMeta[]
  genres: Genre[]
  selectedKey: string
  onSelect: (cat: AddonCatalogMeta) => void
  onClose: () => void
}

/** The index of every catalogue, set as a printed programme rather than pills. */
export default function CatalogPicker({ catalogs, genres, selectedKey, onSelect, onClose }: CatalogPickerProps) {
  const [query, setQuery] = useState('')
  const panelRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const titleId = useId()
  const t = useT()

  useEffect(() => {
    const opener = document.activeElement as HTMLElement | null
    // Focusing the field on touch would raise the keyboard over the list.
    if (window.matchMedia('(hover: none)').matches) panelRef.current?.focus()
    else inputRef.current?.focus()
    const { overflow } = document.body.style
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = overflow
      opener?.focus?.()
    }
  }, [])

  const q = foldName(query)
  const searching = query.trim() !== ''
  const matches = useMemo(
    () => (searching ? catalogs.filter((cat) => foldName(cat.name).includes(q)) : catalogs),
    [catalogs, q, searching],
  )
  const groups = useMemo(
    () => (searching ? [{ label: '', items: matches }] : groupCatalogs(catalogs, genres)),
    // `t` is not called here, but its identity changes with the language and the group labels do too.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [catalogs, genres, matches, searching, t],
  )

  // The same name can exist per type or per addon; only then is it spelled out.
  const repeated = useMemo(() => {
    const counts = new Map<string, number>()
    for (const cat of catalogs) counts.set(foldName(cat.name), (counts.get(foldName(cat.name)) ?? 0) + 1)
    return counts
  }, [catalogs])
  const manyAddons = new Set(catalogs.map((cat) => cat.manifest_id)).size > 1
  const note = (cat: AddonCatalogMeta) => {
    if ((repeated.get(foldName(cat.name)) ?? 0) < 2) return ''
    const type = toMediaTypeFilter(cat.type)
    return [type && MEDIA_TYPE_LABEL[type], manyAddons && cat.manifest_label].filter(Boolean).join(', ')
  }

  const onKeyDown = (event: React.KeyboardEvent) => {
    if (event.key === 'Escape') {
      event.stopPropagation()
      onClose()
      return
    }
    if (event.key !== 'Tab') return
    const stops = panelRef.current?.querySelectorAll<HTMLElement>('button, input')
    if (!stops?.length) return
    const first = stops[0]
    const last = stops[stops.length - 1]
    const here = document.activeElement
    if (event.shiftKey && (here === first || here === panelRef.current)) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && here === last) {
      event.preventDefault()
      first.focus()
    }
  }

  return createPortal(
    <div
      className="fixed inset-0 z-dialog flex animate-fade-in items-end bg-background/80 backdrop-blur-md md:items-start md:px-8 md:pt-[8vh]"
      onPointerDown={(event) => event.target === event.currentTarget && onClose()}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        onKeyDown={onKeyDown}
        className="mx-auto flex h-[88dvh] w-full max-w-5xl flex-col overflow-hidden rounded-t-lg bg-popover shadow-panel outline-none focus-visible:outline-none md:h-auto md:max-h-[82vh] md:rounded-lg"
      >
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 px-5 pb-4 pt-5 md:px-8 md:pt-7">
          <h2 id={titleId} className="section-title">
            {t('home.catalogs.title')}
          </h2>
          <div className="relative order-last w-full md:order-none md:ml-auto md:w-72">
            <Search className="pointer-events-none absolute left-4 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <input
              ref={inputRef}
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t('home.catalogs.search')}
              aria-label={t('home.catalogs.search')}
              className="h-11 w-full rounded-full bg-foreground/10 pl-11 pr-4 text-base outline-none placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-primary [&::-webkit-search-cancel-button]:appearance-none"
            />
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label={t('home.catalogs.close')}
            className="ml-auto flex h-11 w-11 items-center justify-center rounded-full text-foreground/80 transition-colors hover:bg-foreground/10 hover:text-foreground md:ml-0"
          >
            <X className="h-5 w-5" aria-hidden="true" />
          </button>
        </div>

        <div className="flex-1 overflow-y-auto overscroll-contain px-5 pb-8 md:px-8">
          <p className="sr-only" role="status">
            {searching ? t('home.catalogs.found', { count: matches.length }) : ''}
          </p>
          {matches.length === 0 ? (
            <p className="py-10 text-muted-foreground">{t('home.catalogs.noMatch', { query: query.trim() })}</p>
          ) : (
            groups.map((group) => (
              <div key={group.label || 'matches'} className="pb-6">
                {group.label && <h3 className="mb-1 font-semibold text-muted-foreground">{group.label}</h3>}
                <ul className="columns-2 gap-x-8 md:columns-3 lg:columns-4">
                  {group.items.map((cat) => {
                    const active = catalogKey(cat) === selectedKey
                    const extra = note(cat)
                    return (
                      <li key={catalogKey(cat)} className="break-inside-avoid">
                        <button
                          type="button"
                          aria-pressed={active}
                          onClick={() => onSelect(cat)}
                          className={cn(
                            'min-h-11 w-full py-1.5 text-left leading-snug transition-colors hover:text-primary',
                            active && 'font-semibold text-primary',
                          )}
                        >
                          {stripEmoji(cat.name)}
                          {extra && <span className="block text-sm font-normal text-muted-foreground">{extra}</span>}
                        </button>
                      </li>
                    )
                  })}
                </ul>
              </div>
            ))
          )}
        </div>
      </div>
    </div>,
    document.body,
  )
}
