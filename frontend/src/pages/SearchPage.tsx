import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { Loader2, X } from 'lucide-react'
import { getGenres, searchMedia, toMediaTypeFilter, type Genre, type MediaItem, type MediaType } from '../api/media'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import Ambient from '../components/layout/Ambient'
import MediaCard, { RatingBadge, TypeBadge } from '../components/media/MediaCard'
import PosterGridSkeleton from '../components/browse/PosterGridSkeleton'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useIntersectionObserver } from '../hooks/useIntersectionObserver'
import { useT } from '../i18n'
import { resultCountLabel } from '../lib/browse'
import { genreLabel } from '../lib/genres'
import {
  addRecentSearch,
  clearRecentSearches,
  matchedOriginalTitle,
  readRecentSearches,
  removeRecentSearch,
} from '../lib/recentSearches'

const TYPE_TABS: ReadonlyArray<MediaType | ''> = ['', 'movie', 'serie', 'anime']

export default function SearchPage() {
  const t = useT()
  const navigate = useNavigate()
  const [searchParams, setSearchParams] = useSearchParams()

  // The URL is the single source of truth for the query, so the browser's
  // back/forward buttons restore a previous search instead of leaving stale
  // results on screen.
  const urlQuery = searchParams.get('q') ?? ''
  // Validated, not cast: `?type=Movie` used to be forwarded verbatim and came
  // back as a 400 that the page reported as a connection problem.
  const urlType = toMediaTypeFilter(searchParams.get('type'))

  useDocumentTitle(urlQuery.trim() ? t('search.documentTitle', { term: urlQuery.trim() }) : t('nav.search'))

  // Local mirror of the input so typing is not gated by the 400ms debounce.
  // Keep trailing spaces the user is still typing when the URL catches up with the trimmed value.
  const [draft, setDraft] = useState(urlQuery)
  useEffect(() => {
    setDraft((prev) => (prev.trim() === urlQuery.trim() ? prev : urlQuery))
  }, [urlQuery])

  useEffect(() => {
    if (draft.trim() === urlQuery.trim()) return
    const timer = setTimeout(() => {
      const next = new URLSearchParams(searchParams)
      if (draft.trim()) next.set('q', draft.trim())
      else next.delete('q')
      setSearchParams(next, { replace: true })
    }, 400)
    return () => clearTimeout(timer)
  }, [draft, urlQuery, searchParams, setSearchParams])

  const [items, setItems] = useState<MediaItem[]>([])
  const [page, setPage] = useState(1)
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState(false)
  const [moreError, setMoreError] = useState(false)
  const [total, setTotal] = useState<number | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [recent, setRecent] = useState(readRecentSearches)
  const inputRef = useRef<HTMLInputElement>(null)

  const hasQuery = Boolean(urlQuery.trim() || urlType)
  const inFlight = useRef(false)
  const moreControllerRef = useRef<AbortController | null>(null)
  const armedRef = useRef(true)

  /**
   * Identity of the query the visible rows belong to. A page-N response that
   * arrives after the user changed the search is dropped even when the abort
   * lost the race (the body was already in the socket buffer), and because
   * `page` only advances for the current query the next "load more" asks for the
   * *new* query's page 2 instead of silently skipping it.
   */
  const queryKey = `${urlQuery.trim()}|${urlType}`
  const queryKeyRef = useRef(queryKey)

  const loadMore = useCallback(async (retry = false) => {
    if (inFlight.current || (!hasMore && !retry) || !hasQuery) return
    const controller = new AbortController()
    moreControllerRef.current = controller
    const requestKey = queryKey
    inFlight.current = true
    setLoadingMore(true)
    setMoreError(false)
    const nextPage = page + 1
    try {
      const res = await searchMedia(urlQuery.trim(), urlType, nextPage, controller.signal)
      if (requestKey !== queryKeyRef.current) return
      const incoming = res.data.items ?? []
      if (incoming.length === 0) {
        setHasMore(false)
        return
      }
      setItems((prev) => {
        const merged = Array.from(new Map([...prev, ...incoming].map((item) => [item.id, item])).values())
        // Every incoming row was a duplicate: the upstream has nothing new, so
        // requesting the next page again would loop on the same rows.
        if (merged.length === prev.length) setHasMore(false)
        return merged
      })
      setPage(nextPage)
      setHasMore(res.data.has_next)
    } catch (err) {
      if (controller.signal.aborted || requestKey !== queryKeyRef.current) return
      console.error('Daha fazla sonuç yüklenemedi', err)
      setHasMore(false)
      // Said out loud: a grid that just stops growing looks like the last page.
      setMoreError(true)
    } finally {
      // Identity check: a newer page may already own the flags, and this run
      // must not clear its spinner.
      if (moreControllerRef.current === controller) {
        moreControllerRef.current = null
        inFlight.current = false
        setLoadingMore(false)
      }
    }
  }, [hasMore, hasQuery, page, urlQuery, urlType, queryKey])

  // A new query aborts everything in flight: without this a slow page-N request
  // for the old term could land after the new results and append rows from a
  // different search.
  //
  // Split in two on purpose. Passive effects run *after* the commit, so a
  // page-N response delivered in that window would still see the previous
  // query's key through `queryKeyRef` and write its rows into the new grid —
  // and `setPage(2)` then made the new query skip its own page 2 entirely. The
  // cancellation and the key therefore move in a layout effect, which is
  // synchronous with the commit and therefore cannot be interleaved with a
  // promise continuation.
  useLayoutEffect(() => {
    queryKeyRef.current = queryKey
    moreControllerRef.current?.abort()
    moreControllerRef.current = null
    // An aborted loadMore only clears the guard in a microtask; until it does,
    // the new query's first page-2 request would be refused as "in flight".
    inFlight.current = false
    setLoadingMore(false)
    armedRef.current = true
  }, [queryKey])

  useEffect(() => {
    if (!hasQuery) {
      setItems([])
      setHasMore(false)
      setPage(1)
      setError(false)
      setMoreError(false)
      setLoading(false)
      return
    }

    const controller = new AbortController()
    const requestKey = queryKey
    setLoading(true)
    setError(false)
    setMoreError(false)
    setPage(1)

    searchMedia(urlQuery.trim(), urlType, 1, controller.signal)
      .then((res) => {
        if (controller.signal.aborted || requestKey !== queryKeyRef.current) return
        setItems(res.data.items ?? [])
        setPage(1)
        setHasMore(res.data.has_next)
        setTotal(res.data.total_exact ? res.data.total : null)
      })
      .catch((err) => {
        if (controller.signal.aborted || requestKey !== queryKeyRef.current) return
        // Clearing the list silently made a network failure look identical to
        // "no results"; the two states are now distinguishable.
        console.error('Arama başarısız', err)
        setItems([])
        setHasMore(false)
        setError(true)
      })
      .finally(() => {
        if (!controller.signal.aborted && requestKey === queryKeyRef.current) setLoading(false)
      })

    return () => {
      controller.abort()
      // `loadMore` used to run with no signal at all, so nothing cancelled it:
      // its rows landed in the new query's grid and it advanced `page`, so the
      // new query's own page 2 was never requested.
      moreControllerRef.current?.abort()
    }
  }, [urlQuery, urlType, hasQuery, queryKey, attempt])

  /**
   * Infinite scroll with a "must leave and re-enter" gate.
   *
   * The sentinel sits inside a `rootMargin: 400px` band. After a page is
   * appended the sentinel is still inside that band, so `isIntersecting` never
   * went false and the loader fired again with no user scroll — on desktop that
   * pulled the whole catalogue. Leaving the band re-arms it, and the explicit
   * button gives keyboard users the same capability.
   */
  const { ref: sentinelRef, isIntersecting } = useIntersectionObserver<HTMLDivElement>({
    rootMargin: '400px',
    onIntersect: () => {
      // Every reason `loadMore` would refuse has to be checked *before*
      // disarming: the old code disarmed first and then called, so a
      // still-running request silently ate the intersection event and the user
      // had to scroll out of the band and back in before the next page loaded.
      if (!armedRef.current || inFlight.current || !hasMore || !hasQuery) return
      armedRef.current = false
      void loadMore()
    },
  })

  useEffect(() => {
    if (isIntersecting) return
    armedRef.current = true
  }, [isIntersecting])

  const setType = (next: MediaType | '') => {
    const params = new URLSearchParams(searchParams)
    if (next) params.set('type', next)
    else params.delete('type')
    setSearchParams(params, { replace: true })
  }

  // Landing here with nothing to show means the next thing is typing. Not on
  // touch, where it would throw the keyboard over the suggestions.
  useEffect(() => {
    if (!hasQuery && window.matchMedia('(hover: hover)').matches) inputRef.current?.focus({ preventScroll: true })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // Recorded when a search turned out to be worth something (submitted, or a
  // result was opened), so half-typed words never reach the list.
  const remember = () => {
    if (urlQuery.trim()) setRecent(addRecentSearch(urlQuery))
  }

  const submit = (event: React.FormEvent) => {
    event.preventDefault()
    const term = draft.trim()
    if (!term) return
    setRecent(addRecentSearch(term))
    // Enter does not wait for the debounce.
    if (term !== urlQuery.trim()) {
      const params = new URLSearchParams(searchParams)
      params.set('q', term)
      setSearchParams(params, { replace: true })
    }
    inputRef.current?.blur()
  }

  const term = urlQuery.trim()
  const countLabel = items.length > 0 ? resultCountLabel({ total, loaded: items.length, totalExact: total != null, typeMismatch: '' }) : ''

  return (
    <div className="page">
      {!loading && <Ambient src={items[0]?.backdrop || items[0]?.poster} strength={0.28} />}
      <h1 className="sr-only">{t('nav.search')}</h1>

      <form role="search" onSubmit={submit} className="group relative border-b-2 border-foreground/15 transition-colors focus-within:border-primary">
        <label htmlFor="search-input" className="sr-only">
          {t('search.fieldLabel')}
        </label>
        <input
          ref={inputRef}
          id="search-input"
          type="search"
          value={draft}
          onChange={(event) => setDraft(event.target.value)}
          placeholder={t('search.placeholder')}
          autoComplete="off"
          spellCheck={false}
          enterKeyHint="search"
          className="w-full appearance-none bg-transparent py-2 pr-14 font-display text-[clamp(2.75rem,6vw,5.25rem)] font-extrabold leading-none caret-primary placeholder:text-foreground/45 focus-visible:outline-none [&::-webkit-search-cancel-button]:hidden"
        />
        {draft && (
          <button
            type="button"
            onClick={() => {
              setDraft('')
              inputRef.current?.focus()
            }}
            aria-label={t('search.clearInput')}
            className="absolute right-0 top-1/2 flex h-11 w-11 -translate-y-1/2 items-center justify-center rounded-full text-foreground/70 transition-colors hover:bg-foreground/10 hover:text-foreground"
          >
            <X className="h-6 w-6" aria-hidden="true" />
          </button>
        )}
      </form>

      <div className="mt-5 flex flex-wrap items-center gap-x-6 gap-y-3">
        <div className="no-scrollbar -mx-[var(--gutter)] flex gap-2 overflow-x-auto px-[var(--gutter)] md:mx-0 md:px-0" role="group" aria-label={t('search.typeFilter')}>
          {TYPE_TABS.map((key) => (
            <button
              key={key || 'all'}
              type="button"
              onClick={() => setType(key)}
              className="chip min-h-11 shrink-0"
              aria-pressed={urlType === key}
            >
              {t(`search.tabs.${key || 'all'}`)}
            </button>
          ))}
        </div>
        <p className="w-full text-sm md:ml-auto md:w-auto text-muted-foreground" role="status" aria-live="polite">
          {loading ? t('search.searching') : error ? <span className="sr-only">{t('search.failedHint')}</span> : countLabel}
        </p>
      </div>

      {loading && <PosterGridSkeleton className="mt-8" />}

      {!loading && error && (
        <EmptyState
          role="alert"
          title={t('search.failedTitle')}
          description={t('search.failedHint')}
          action={<Button onClick={() => setAttempt((value) => value + 1)}>{t('common.retry')}</Button>}
        />
      )}

      {!loading && !error && !hasQuery && (
        <Idle
          recent={recent}
          onPick={(value) => navigate(`/search?q=${encodeURIComponent(value)}`, { replace: true })}
          onRemove={(value) => setRecent(removeRecentSearch(value))}
          onClear={() => setRecent(clearRecentSearches())}
        />
      )}

      {!loading && !error && hasQuery && items.length === 0 && (
        <EmptyState
          className="max-w-3xl"
          title={
            // With nothing typed, a type is what made this a search.
            term || !urlType
              ? t(`search.noResults.${urlType || 'all'}`, { term })
              : t(`search.noResultsForType.${urlType}`)
          }
          description={t('search.noResultsHint')}
          action={
            <>
              {urlType && term && <Button onClick={() => setType('')}>{t('search.searchAll')}</Button>}
              <Link
                to="/discover"
                className="inline-flex min-h-11 items-center rounded-full bg-foreground/10 px-5 text-sm font-semibold transition-colors hover:bg-foreground/[0.17]"
              >
                {t('search.browseCatalog')}
              </Link>
            </>
          }
        />
      )}

      {!loading && !error && items.length > 0 && (
        <>
          <div className="poster-grid mt-8" onClickCapture={remember}>
            {/* A plain card, no download/copy overlay. Those actions used to
                index into the detail payload's `videos[]`, which no longer
                exists: a source is resolved per title against live providers,
                so the grid has nothing to hand a download button until the
                detail page has asked for sources. Playback and the player link
                both live there now. */}
            {items.map((item) => {
              const original = matchedOriginalTitle(term, item.title, item.original_title)
              return (
                <MediaCard
                  key={`${item.id}-${item.type}`}
                  item={item}
                  caption={original ? [original, item.year].filter(Boolean).join(', ') : undefined}
                  badge={
                    <>
                      {!urlType && !original && <TypeBadge type={item.type} />}
                      <RatingBadge value={item.vote_average} />
                    </>
                  }
                />
              )
            })}
          </div>

          <div ref={sentinelRef} className="mt-8 flex h-12 items-center justify-center">
            {loadingMore && (
              <>
                <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" aria-hidden="true" />
                <span className="sr-only">{t('search.loadingMore')}</span>
              </>
            )}
          </div>

          {moreError && !loadingMore && (
            <div className="flex flex-wrap items-center justify-center gap-x-4 gap-y-2" role="alert">
              <p className="text-sm text-destructive">{t('search.moreFailed')}</p>
              <Button variant="secondary" onClick={() => void loadMore(true)}>
                {t('search.retryMore')}
              </Button>
            </div>
          )}

          {hasMore && !loadingMore && (
            <div className="flex justify-center">
              <Button
                variant="outline"
                onClick={() => {
                  armedRef.current = false
                  void loadMore()
                }}
              >
                {t('search.showMore')}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  )
}

/** Before the first letter: where you were, and where you could go. */
function Idle({
  recent,
  onPick,
  onRemove,
  onClear,
}: {
  recent: string[]
  onPick: (term: string) => void
  onRemove: (term: string) => void
  onClear: () => void
}) {
  const t = useT()
  const [genres, setGenres] = useState<Genre[]>([])

  useEffect(() => {
    const controller = new AbortController()
    getGenres(controller.signal)
      .then((res) => {
        if (!controller.signal.aborted) setGenres((res.data.genres ?? []).filter((genre) => genre.enabled !== false))
      })
      // Shortcuts are a convenience; without them the page still searches.
      .catch(() => undefined)
    return () => controller.abort()
  }, [])

  return (
    <div className="mt-10 animate-fade-in">
      <p className="text-muted-foreground">
        {t('search.intro')}
      </p>

      <div className={recent.length > 0 ? 'mt-12 grid gap-x-16 gap-y-12 lg:grid-cols-[minmax(16rem,1fr)_2.4fr]' : 'mt-12'}>
        {recent.length > 0 && (
          <section aria-labelledby="recent-heading">
            <div className="flex items-baseline justify-between gap-4">
              <h2 id="recent-heading" className="section-title">
                {t('search.recent')}
              </h2>
              <button
                type="button"
                onClick={onClear}
                className="-mr-3 min-h-11 rounded-full px-3 text-sm font-semibold text-muted-foreground transition-colors hover:text-foreground"
              >
                {t('search.clearList')}
              </button>
            </div>
            <ul className="mt-2">
              {recent.map((term) => (
                <li key={term} className="group flex items-center">
                  <button
                    type="button"
                    onClick={() => onPick(term)}
                    className="min-h-11 min-w-0 flex-1 truncate text-left text-foreground/85 transition-colors hover:text-primary"
                  >
                    {term}
                  </button>
                  <button
                    type="button"
                    onClick={() => onRemove(term)}
                    aria-label={t('search.removeRecent', { term })}
                    className="-mr-3 flex h-11 w-11 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors hover:text-foreground"
                  >
                    <X className="h-4 w-4" aria-hidden="true" />
                  </button>
                </li>
              ))}
            </ul>
          </section>
        )}

        {genres.length > 0 && (
          <section aria-labelledby="genres-heading">
            <h2 id="genres-heading" className="section-title">
              {t('search.browseByGenre')}
            </h2>
            <ul className="mt-4 flex flex-wrap gap-x-7 gap-y-1">
              {genres.map((genre) => (
                <li key={genre.key}>
                  <Link
                    to={`/discover?genre=${encodeURIComponent(genre.key)}&type=movie`}
                    className="inline-flex min-h-11 items-center font-display text-[clamp(2.25rem,3.6vw,3.5rem)] font-bold leading-none text-foreground/80 transition-colors hover:text-primary"
                  >
                    {genreLabel(genre.key, genre.label_tr)}
                  </Link>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
    </div>
  )
}
