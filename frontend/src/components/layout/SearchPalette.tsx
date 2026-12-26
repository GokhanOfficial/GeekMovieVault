import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Clock, Search, Star } from 'lucide-react'
import { MEDIA_TYPE_LABEL, searchMedia, type MediaItem } from '../../api/media'
import { mediaHref } from '../media/MediaCard'
import { tmdbSize } from '../../lib/image'
import { addRecentSearch, clearRecentSearches, matchedOriginalTitle, readRecentSearches } from '../../lib/recentSearches'
import { cn } from '../../lib/utils'
import { useLanguage, useT } from '../../i18n'
import { cancelUnfinishedImage } from '../../lib/cancelImage'

const LIMIT = 7

/**
 * Search from anywhere ("/" or Ctrl+K). Results are real titles, so the common
 * case is one keystroke burst and Enter; the full result page is the last row.
 */
export default function SearchPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const navigate = useNavigate()
  const t = useT()
  const language = useLanguage()
  const inputRef = useRef<HTMLInputElement>(null)
  const restoreRef = useRef<HTMLElement | null>(null)
  const [query, setQuery] = useState('')
  const [items, setItems] = useState<MediaItem[]>([])
  const [resultTerm, setResultTerm] = useState('')
  const [state, setState] = useState<'idle' | 'loading' | 'done' | 'error'>('idle')
  const [cursor, setCursor] = useState(0)
  const [recent, setRecent] = useState<string[]>([])
  const term = query.trim()
  const latestTermRef = useRef(term)
  latestTermRef.current = term

  useEffect(() => {
    if (!open) return
    restoreRef.current = document.activeElement as HTMLElement | null
    setQuery('')
    setItems([])
    setResultTerm('')
    setState('idle')
    setCursor(0)
    setRecent(readRecentSearches())
    inputRef.current?.focus()
    const { overflow } = document.body.style
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = overflow
      restoreRef.current?.focus?.()
    }
  }, [open])

  useEffect(() => {
    if (!open || term.length < 2) {
      setItems([])
      setResultTerm('')
      setState('idle')
      setCursor(0)
      return
    }
    const controller = new AbortController()
    const requestTerm = term
    const timer = setTimeout(() => {
      setState('loading')
      searchMedia(requestTerm, '', 1, controller.signal)
        .then((res) => {
          if (controller.signal.aborted || requestTerm !== latestTermRef.current) return
          setItems((res.data.items ?? []).slice(0, LIMIT))
          setResultTerm(requestTerm)
          setCursor(0)
          setState('done')
        })
        .catch(() => {
          if (!controller.signal.aborted && requestTerm === latestTermRef.current) setState('error')
        })
    }, 220)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [open, term, language])

  useEffect(() => {
    if (open) document.getElementById(`palette-${cursor}`)?.scrollIntoView({ block: 'nearest' })
  }, [open, cursor])

  if (!open) return null

  // Two lists share the same cursor: recent searches until there is a term to
  // look up, titles (plus the way to the full page) after that.
  const searching = term.length >= 2
  const rows = searching ? items.length + 1 : recent.length > 0 && !term ? recent.length + 1 : 0
  const go = (path: string) => {
    onClose()
    navigate(path)
  }
  const choose = (index: number) => {
    if (!searching && !term) {
      if (index < recent.length) {
        setQuery(recent[index])
        inputRef.current?.focus()
      } else {
        setRecent(clearRecentSearches())
        setCursor(0)
      }
      return
    }
    if (!term) return
    addRecentSearch(term)
    if (index < items.length) go(mediaHref(items[index]))
    else go(`/search?q=${encodeURIComponent(term)}`)
  }

  const onKeyDown = (event: React.KeyboardEvent) => {
    if (event.key === 'Escape') onClose()
    else if (event.key === 'ArrowDown' && rows > 0) {
      event.preventDefault()
      setCursor((value) => (value + 1) % rows)
    } else if (event.key === 'ArrowUp' && rows > 0) {
      event.preventDefault()
      setCursor((value) => (value - 1 + rows) % rows)
    } else if (event.key === 'Enter' && event.target === inputRef.current) {
      event.preventDefault()
      if (!term && rows > 0) choose(cursor)
      else if (term) choose(state === 'done' && resultTerm === term ? cursor : items.length)
    } else if (event.key === 'Tab') {
      // The input is the palette's only tab stop; rows are reached by arrows.
      event.preventDefault()
    }
  }

  const option = (index: number, className?: string) => ({
    id: `palette-${index}`,
    role: 'option',
    'aria-selected': cursor === index,
    onPointerMove: () => setCursor(index),
    onClick: () => choose(index),
    className: cn('flex cursor-pointer items-center rounded-md', className, cursor === index && 'bg-foreground/[0.09]'),
  })

  return (
    <div
      className="fixed inset-0 z-dialog animate-fade-in bg-background/80 backdrop-blur-md md:px-4 md:pt-[12vh]"
      onPointerDown={(event) => event.target === event.currentTarget && onClose()}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={t('search.archive')}
        className="mx-auto flex h-dvh flex-col overflow-hidden bg-popover md:h-auto md:max-h-[76vh] md:max-w-2xl md:rounded-lg md:shadow-panel"
        onKeyDown={onKeyDown}
      >
        <div className="flex shrink-0 items-center gap-3 pl-4 pr-2 pt-[env(safe-area-inset-top)] md:px-5">
          <Search className="h-5 w-5 shrink-0 text-muted-foreground" aria-hidden="true" />
          <input
            ref={inputRef}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t('search.inputLabel')}
            aria-label={t('search.inputLabel')}
            role="combobox"
            aria-expanded={rows > 0}
            aria-controls="palette-results"
            aria-activedescendant={rows > 0 ? `palette-${cursor}` : undefined}
            aria-autocomplete="list"
            autoComplete="off"
            spellCheck={false}
            enterKeyHint="search"
            className="h-16 w-full min-w-0 bg-transparent font-display text-3xl font-semibold caret-primary outline-none placeholder:text-muted-foreground/80 focus-visible:outline-none"
          />
          {/* A phone has no Escape key and, full-screen, no backdrop to tap. */}
          <button type="button" tabIndex={-1} onClick={onClose} className="min-h-11 shrink-0 rounded-full px-3 text-sm font-semibold text-foreground/80 md:hidden">
            {t('common.cancel')}
          </button>
        </div>

        {rows > 0 && (
          <ul
            id="palette-results"
            role="listbox"
            aria-label={t(searching ? 'search.results' : 'search.recent')}
            className="min-h-0 flex-1 overflow-y-auto overscroll-contain border-t border-border p-2 pb-[calc(0.5rem+env(safe-area-inset-bottom))]"
          >
            {!searching &&
              recent.map((entry, index) => (
                <li key={entry} {...option(index, 'min-h-12 gap-4 px-3')}>
                  <Clock className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <span className="truncate">{entry}</span>
                </li>
              ))}
            {!searching && (
              <li {...option(recent.length, 'min-h-12 px-3 text-sm text-muted-foreground')}>{t('search.clearRecent')}</li>
            )}

            {searching &&
              items.map((item, index) => (
                <li key={`${item.id}-${item.type}`} {...option(index, 'gap-4 p-2 pr-3')}>
                  {item.poster ? (
                    <img ref={cancelUnfinishedImage} src={tmdbSize(item.poster, 'w92')} alt="" decoding="async" className="h-14 w-[2.375rem] shrink-0 rounded-sm object-cover" />
                  ) : (
                    <span className="h-14 w-[2.375rem] shrink-0 rounded-sm bg-foreground/10" />
                  )}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-semibold">{item.title}</span>
                    <span className="block truncate text-sm text-muted-foreground">
                      {[
                        MEDIA_TYPE_LABEL[item.type],
                        // Named only when it is why the row is here.
                        matchedOriginalTitle(term, item.title, item.original_title),
                      ]
                        .filter(Boolean)
                        .join(', ')}
                    </span>
                  </span>
                  {/* Fixed columns, so years and ratings line up down the list. */}
                  <span className="w-11 shrink-0 text-right text-sm tabular-nums text-muted-foreground">{item.year}</span>
                  <span className="flex w-11 shrink-0 items-center justify-end gap-1 text-sm tabular-nums">
                    {item.vote_average > 0 && (
                      <>
                        <Star className="h-3 w-3 fill-primary text-primary" aria-hidden="true" />
                        {item.vote_average.toFixed(1)}
                        <span className="sr-only">{t('search.rating')}</span>
                      </>
                    )}
                  </span>
                </li>
              ))}
            {searching && (
              <li {...option(items.length, 'min-h-12 px-3 text-sm')}>
                {state === 'loading' && items.length === 0
                  ? t('search.searching')
                  : state === 'error'
                    ? t('search.failed')
                    : state === 'done' && items.length === 0
                      ? t('search.nothing', { term })
                      : t('search.showAll', { term })}
              </li>
            )}
          </ul>
        )}
      </div>
    </div>
  )
}
