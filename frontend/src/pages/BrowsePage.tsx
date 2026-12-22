import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { ArrowUpDown, Loader2, X } from 'lucide-react'
import {
  browse,
  getGenres,
  toBrowseSort,
  toMediaTypeFilter,
  type BrowseOut,
  type BrowseSort,
  type Genre,
  type MediaItem,
  type MediaType,
} from '../api/media'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import Ambient from '../components/layout/Ambient'
import MediaCard from '../components/media/MediaCard'
import FilterPopover from '../components/browse/FilterPopover'
import {
  GenrePanel,
  ScorePanel,
  SortMenu,
  YearPanel,
  sortLabel,
  yearChip,
} from '../components/browse/FilterPanels'
import PosterGridSkeleton from '../components/browse/PosterGridSkeleton'
import { wordTab } from '../components/browse/wordTab'
import { cn } from '../lib/utils'
import { genreGroupLabel, genreLabel } from '../lib/genres'
import {
  appliedFilterNotice,
  mergePagedBrowse,
  readBrowse,
  resultCountLabel,
  type BrowseReading,
} from '../lib/browse'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { compare, useT } from '../i18n'
import { useIntersectionObserver } from '../hooks/useIntersectionObserver'

/**
 * The three content types. `aria-pressed` buttons rather than a `role="tablist"`:
 * these do not swap panels, they re-scope the one grid below, so the tab
 * keyboard contract (arrow keys, roving tabindex) would be semantics the widget
 * does not have.
 *
 * There were four until the catalogue moved to TMDB. `korean` was never a media
 * type — it was a union of two upstream listings the old panel had no category
 * for — and on TMDB it is a language filter (`with_original_language=ko`). The
 * backend now answers 400 for `?type=korean`, and the home page's
 * `korean_series` shelf, which is a curated row rather than a browse category,
 * still exists and still renders it.
 */
const TYPE_TABS = ['movie', 'serie', 'anime'] as const satisfies readonly MediaType[]

/** Rating floor as a slider: 0.5 steps, so every position is a real filter. */
const RATING_STEP = 0.5
const RATING_MAX = 10
/**
 * Year bounds. 1920 is the oldest year the upstream catalogue can plausibly
 * hold and 1950 left a decade of silent, unreachable results at the bottom of
 * the list — a filter the control offers nowhere. The newest is this year: a
 * future one can only list announcements nobody can watch yet.
 */
const YEAR_MIN_OPTION = 1920
const YEAR_MAX_OPTION = new Date().getFullYear()

/**
 * Server page size. The backend default is 24 and its maximum 60 — but TMDB
 * itself returns 20 rows per page, so a 24-row request is answered with 20 and
 * `has_next` still true. That is why paging here is driven by `has_next` and the
 * rows actually received, never by "did I get a full page".
 */
const PAGE_SIZE = 24

const EMPTY_READING: BrowseReading = {
  totalExact: false,
  loaded: 0,
  total: null,
  typeMismatch: '',
}

function roundToStep(value: number): number {
  return Math.round(value / RATING_STEP) * RATING_STEP
}

/**
 * Reads one integer query parameter, rejecting anything that is not a finite
 * integer. A raw `Number()` would turn `?year_min=abc` into NaN, `NaN > 0` is
 * false, and the filter would silently vanish from the request while the select
 * still showed a value — the same "bad URL reported as a working page" failure
 * the type validator exists to prevent.
 */
function readIntParam(params: URLSearchParams, name: string, min: number, max: number): number {
  const raw = params.get(name)
  if (raw === null || raw.trim() === '') return 0
  const parsed = Number(raw)
  if (!Number.isFinite(parsed)) return 0
  const whole = Math.trunc(parsed)
  if (whole < min || whole > max) return 0
  return whole
}

/**
 * Reads the rating floor, which the backend parses as a *float* and the slider
 * offers in half-point steps. It therefore must not go through `readIntParam`:
 * truncating there turned a shared `?min_vote=7.5` link into a 7.0 filter, and
 * the slider then snapped to 7 — the URL and the control disagreed, and the
 * user's filter quietly tightened.
 */
function readVoteParam(params: URLSearchParams): number {
  const raw = params.get('min_vote')
  if (raw === null || raw.trim() === '') return 0
  const parsed = Number(raw)
  if (!Number.isFinite(parsed) || parsed <= 0) return 0
  return roundToStep(Math.min(parsed, RATING_MAX))
}

function readGenreParam(params: URLSearchParams): string[] {
  const raw = params.get('genre')
  if (!raw) return []
  const seen = new Set<string>()
  const keys: string[] = []
  for (const part of raw.split(',')) {
    const key = part.trim()
    if (!key || seen.has(key)) continue
    seen.add(key)
    keys.push(key)
  }
  return keys
}

/**
 * Newest first, and built once: the bounds are module constants, so rebuilding
 * this list on every render only ever produced two identical hundred-element
 * arrays for the two selects to walk.
 */
const YEAR_OPTIONS: number[] = (() => {
  const options: number[] = []
  for (let year = YEAR_MAX_OPTION; year >= YEAR_MIN_OPTION; year--) options.push(year)
  return options
})()

/** What one response said it applied, kept so the notices are worded at render. */
interface Applied {
  filters: BrowseOut['applied_filters']
  /** The type that request asked for. */
  type: MediaType
}

const asResponse = (applied: Applied) => ({ applied_filters: applied.filters }) as BrowseOut

/** Accessible names that carry the year range, one whole entry per shape. */
function yearShape(min: number, max: number) {
  if (min > 0 && max > 0) return min === max ? 'only' : 'range'
  return min > 0 ? 'after' : 'before'
}

/** Must match the header the bar docks under; see `--header-h`. */
const HEADER_HEIGHT = 72

export default function BrowsePage() {
  const t = useT()
  useDocumentTitle(t('nav.discover'))
  const [searchParams, setSearchParams] = useSearchParams()

  // The filter state is read through a memo keyed on `searchParams.toString()`
  // rather than on the object. `useSearchParams` hands back a *new* URLSearchParams
  // on every render, so `urlGenres` and `request` would get a new identity each
  // time and the load effect would re-run in a loop. The string is the value the
  // URL actually holds, so it changes exactly when the filter set does.
  const paramString = searchParams.toString()

  // The URL is the single source of truth for every filter, exactly as SearchPage
  // does it for `q`/`type`. The browser's back button therefore restores the
  // previous filter set instead of leaving results from the old one on screen.
  // All five are validated on read, because each one that reaches the backend
  // unvalidated is a 400 the page would report as a connection problem.
  const filters = useMemo(() => {
    const params = new URLSearchParams(paramString)
    return {
      type: toMediaTypeFilter(params.get('type')) || 'movie',
      sort: toBrowseSort(params.get('sort')),
      genres: readGenreParam(params),
      minVote: readVoteParam(params),
      yearMin: readIntParam(params, 'year_min', YEAR_MIN_OPTION, YEAR_MAX_OPTION),
      yearMax: readIntParam(params, 'year_max', YEAR_MIN_OPTION, YEAR_MAX_OPTION),
    }
  }, [paramString])
  const {
    type: urlType,
    sort: urlSort,
    genres: urlGenres,
    minVote: urlMinVote,
    yearMin: urlYearMin,
    yearMax: urlYearMax,
  } = filters

  /**
   * Local mirror of the rating so dragging the slider is not gated by the
   * debounce that writes it to the URL — the same split SearchPage uses for its
   * text input. The committed value (`urlMinVote`) is what filters.
   */
  const [draftVote, setDraftVote] = useState(urlMinVote)
  useEffect(() => setDraftVote(urlMinVote), [urlMinVote])

  const [genres, setGenres] = useState<Genre[]>([])
  const [genresError, setGenresError] = useState(false)

  const [items, setItems] = useState<MediaItem[]>([])
  const [page, setPage] = useState(1)
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState(false)
  // A load-more that failed. Separate from `error` on purpose: a paging failure
  // must be visible without hiding the rows the user already has, and `error`
  // replaces the grid wholesale.
  const [moreError, setMoreError] = useState(false)
  const [reading, setReading] = useState<BrowseReading>(EMPTY_READING)
  const [firstApplied, setFirstApplied] = useState<Applied | null>(null)
  /** The latest response that answered with another type than the one asked for. */
  const [substituted, setSubstituted] = useState<Applied | null>(null)
  const [attempt, setAttempt] = useState(0)
  const [docked, setDocked] = useState(false)
  const dockRef = useRef<HTMLDivElement>(null)

  const inFlight = useRef(false)
  const moreControllerRef = useRef<AbortController | null>(null)
  const armedRef = useRef(true)

  /**
   * Identity of the filter set the visible rows belong to. A page-N response
   * that arrives after the user changed a filter is dropped even when the abort
   * lost the race (the body was already in the socket buffer), and because
   * `page` only advances for the current filter set the next "load more" asks
   * for the *new* set's page 2 instead of silently skipping it.
   */
  const filterKey = `${urlType}|${urlSort}|${urlGenres.join(',')}|${urlMinVote}|${urlYearMin}|${urlYearMax}`
  const filterKeyRef = useRef(filterKey)

  /**
   * The genre dictionary is static, so it is fetched once and never re-fetched
   * on a filter change. A failure is not the end of the page: the picker renders
   * empty and every other filter still works, so the error is confined to the
   * picker's own message instead of replacing the grid.
   */
  useEffect(() => {
    const controller = new AbortController()
    getGenres(controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        // An empty dictionary is served as the built-in seed upstream, but a
        // defensive filter costs nothing and keeps the groups below total.
        setGenres(res.data.genres ?? [])
        setGenresError(false)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('Türler yüklenemedi', err)
        setGenres([])
        setGenresError(true)
      })
    return () => controller.abort()
  }, [])

  /**
   * Disabled categories are hidden rather than offered and then answering with
   * nothing. `probe_state` is gone: TMDB's genre lists are fixed and documented,
   * so there is no longer a "possibly unsupported" state to filter out — what
   * remains is an operator's own `enabled` toggle.
   *
   * `GET /media/genres` already applies this filter server-side, so this is a
   * second line of defence rather than the mechanism: offering a chip the user
   * cannot use is worse than showing eighteen instead of nineteen.
   */
  const pickableGenres = useMemo(() => genres.filter((genre) => genre.enabled !== false), [genres])

  const groups = useMemo(() => {
    const buckets = new Map<string, Genre[]>()
    for (const genre of pickableGenres) {
      const bucket = buckets.get(genre.group)
      if (bucket) bucket.push(genre)
      else buckets.set(genre.group, [genre])
    }
    return [...buckets.entries()]
      .map(([group, entries]) => ({ group, label: genreGroupLabel(group), entries }))
      // Alphabetical by display label, not by the storage key: the Turkish
      // headings have to read in Turkish order, and `sort` on a raw key would
      // put "Belgesel ve tarih" under B in a different place than it belongs.
      // The catch-all closes the list.
      .sort((a, b) => Number(a.group === 'diger') - Number(b.group === 'diger') || compare(a.label, b.label))
    // The group labels and their order follow the language, which `t` stands for.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pickableGenres, t])

  const request = useCallback(
    (nextPage: number, signal: AbortSignal) =>
      browse(
        {
          type: urlType,
          genre: urlGenres.length > 0 ? urlGenres : undefined,
          sort: urlSort,
          // 0 is the "no filter" value on the wire: the backend only applies
          // the range when the parameter is above zero, so sending 0 would be
          // the same as sending nothing and would only add noise to the echo.
          min_vote: urlMinVote > 0 ? urlMinVote : undefined,
          year_min: urlYearMin > 0 ? urlYearMin : undefined,
          year_max: urlYearMax > 0 ? urlYearMax : undefined,
          page: nextPage,
          limit: PAGE_SIZE,
        },
        signal,
      ),
    [urlType, urlGenres, urlSort, urlMinVote, urlYearMin, urlYearMax],
  )

  const loadMore = useCallback(async (retry = false) => {
    if (inFlight.current || (!hasMore && !retry)) return
    const controller = new AbortController()
    moreControllerRef.current = controller
    const requestKey = filterKey
    inFlight.current = true
    setLoadingMore(true)
    // Cleared on every attempt, so a retry that succeeds does not leave a stale
    // failure banner next to a grid that just grew.
    setMoreError(false)
    const nextPage = page + 1
    try {
      const res = await request(nextPage, controller.signal)
      // Identity check. A test that resolves the old page-2 request only *after*
      // the new filter set's page 1 is on screen does land in the window
      // between the commit and the passive effects, and without this check the
      // layout effect has already moved the key while the old response is still
      // free to write. `abort()` alone does not close that window: the body was
      // already in the socket buffer, so the promise resolves regardless.
      if (requestKey !== filterKeyRef.current) return
      const incoming = res.data.items ?? []
      if (incoming.length === 0) {
        setHasMore(false)
        return
      }
      let rows = 0
      setItems((prev) => {
        const merged = Array.from(new Map([...prev, ...incoming].map((item) => [item.id, item])).values())
        // Every incoming row was a duplicate: the upstream has nothing new, so
        // requesting the next page again would loop on the same rows.
        if (merged.length === prev.length) setHasMore(false)
        rows = merged.length
        return merged
      })
      setPage(nextPage)
      setHasMore(res.data.has_next)
      /**
       * Only the *first* page owns the per-request state. This used to be
       * `setReading(readBrowse(res.data))`, which replaced the count with this
       * response's own page length — 36 cards on screen announcing "12 sonuç
       * yüklendi" — and a second `readBrowse` is a whole new reading, not a
       * continuation of the first: a client-sorted page 2 legitimately reports a
       * *narrower* window than page 1, so taking it wholesale also shrank the
       * window the page was describing. What a later page may legitimately
       * change is merged; the count is recomputed from the rows on screen.
       *
       * `res.data.total` is deliberately not used, because it is the count of
       * the set the server returned rather than of what is displayed: with a
       * 24-item page size the real backend reports `total: 24, has_next: true`
       * for a first page, so a header that printed it would say "24 sonuç" over
       * 36 cards — the same lie in the other direction, and the unqualified
       * direction, which `readBrowse` exists to prevent. For an exact ordering
       * `resultCountLabel` still prefers that total, because there it *is* the
       * catalogue count and the catalogue count is the more useful sentence.
       * The row count is what the string "sonuç yüklendi" means, and it is the
       * only number a user can check by looking.
       */
      setReading((prev) => {
        const merged = mergePagedBrowse(prev, readBrowse(res.data, rows || undefined, urlType))
        return { ...merged, loaded: rows || prev.loaded }
      })
      if (readBrowse(res.data, undefined, urlType).typeMismatch) {
        setSubstituted({ filters: res.data.applied_filters, type: urlType })
      }
    } catch (err) {
      if (controller.signal.aborted || requestKey !== filterKeyRef.current) return
      // Only `console.error` before: the failure set `hasMore` false, which
      // silently ended paging and left the user with a grid that simply stopped
      // growing and no reason why. A load-more failure is reported, and the rows
      // already on screen are kept.
      console.error('Daha fazla sonuç yüklenemedi', err)
      setHasMore(false)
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
  }, [hasMore, page, request, filterKey, urlType])

  // A new filter set aborts everything in flight: without this a slow page-N
  // request for the old filters could land after the new results and append
  // rows from a different query.
  //
  // A layout effect, not a passive one. The reason is the synchronous
  // `inFlight.current = false` below, and it is not a theoretical ordering
  // concern: the *remounted* sentinel in `useIntersectionObserver` clears
  // `isIntersecting` to false in a ref callback, which React runs in a layout
  // effect. The re-arm effect that watches it is therefore also a layout effect
  // and runs immediately after, in the same commit — where the browser then
  // delivers the new observer's first real intersection, which is `true`. A
  // passive re-arm effect would run in a phase that comes *after* that
  // intersection, restoring `armedRef` behind a gate that had already been
  // consumed: the new filter set's page 2 would never load and the user would
  // have to scroll away and back to break the deadlock.
  //
  // It also moves the key, which the same commit-time reasoning makes pointless
  // in a passive effect: a page-N response delivered before the passive phase
  // reads the *old* key and is accepted into the new grid. The response handlers
  // check the key themselves, because `abort()` does not close that window — a
  // body already in the socket buffer resolves regardless.
  useLayoutEffect(() => {
    filterKeyRef.current = filterKey
    moreControllerRef.current?.abort()
    moreControllerRef.current = null
    inFlight.current = false
    setLoadingMore(false)
    armedRef.current = true
  }, [filterKey])

  useEffect(() => {
    const controller = new AbortController()
    // Captured for the same reason loadMore captures it: `controller.abort()` in
    // the cleanup below rejects a request only in a microtask, so a page-1
    // response that was already on its way can still resolve after the user
    // changed the filter set.
    const requestKey = filterKey
    setLoading(true)
    setError(false)
    setFirstApplied(null)
    setMoreError(false)
    setPage(1)

    request(1, controller.signal)
      .then((res: { data: BrowseOut }) => {
        if (controller.signal.aborted) return
        // A page-1 response for the previous filter set would otherwise replace
        // the new grid wholesale: the user would be looking at the old
        // catalogue under the new filter's URL, with no error to explain it.
        if (requestKey !== filterKeyRef.current) return
        setItems(res.data.items ?? [])
        setPage(1)
        setHasMore(res.data.has_next)
        setReading(readBrowse(res.data, undefined, urlType))
        const applied = { filters: res.data.applied_filters, type: urlType }
        setFirstApplied(applied)
        setSubstituted(readBrowse(res.data, undefined, urlType).typeMismatch ? applied : null)
      })
      .catch((err) => {
        if (controller.signal.aborted) return
        // Clearing the list silently made a network failure look identical to
        // "no results"; the two states are now distinguishable.
        console.error('Keşfet yüklenemedi', err)
        setItems([])
        setHasMore(false)
        setReading(EMPTY_READING)
        setSubstituted(null)
        setError(true)
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })

    return () => {
      controller.abort()
      // `loadMore` is threaded with its own signal; without this cleanup nothing
      // cancelled it, so its rows landed in the new grid and it advanced `page`,
      // so the new filter set's own page 2 was never requested.
      moreControllerRef.current?.abort()
    }
  }, [request, filterKey, urlType, attempt])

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
      // disarming: disarming first and then calling silently ate the
      // intersection event of a still-running request, and the user had to
      // scroll out of the band and back in before the next page loaded.
      if (!armedRef.current || inFlight.current || !hasMore) return
      armedRef.current = false
      void loadMore()
    },
  })

  // A layout effect, and not for symmetry with the effect above: the hook
  // resets `isIntersecting` from a *ref callback*, which React runs in the
  // layout phase, so a passive re-arm would be scheduled behind the very
  // intersection event it is meant to prepare for — the gate would come back
  // open only after the event that needed it had already been consumed.
  useLayoutEffect(() => {
    if (isIntersecting) return
    armedRef.current = true
  }, [isIntersecting])

  /**
   * Writes one filter into the URL. Filter changes *replace* the history entry
   * rather than pushing one: dragging a rating slider would otherwise bury the
   * page the user came from under sixty entries, and "back" has to mean "the
   * previous filter set", not "the last of two hundred slider positions".
   */
  const applyParams = useCallback(
    (mutate: (params: URLSearchParams) => void) => {
      const next = new URLSearchParams(searchParams)
      mutate(next)
      setSearchParams(next, { replace: true })
    },
    [searchParams, setSearchParams],
  )

  const setType = (next: MediaType) => applyParams((params) => params.set('type', next))
  const setSort = (next: BrowseSort) => applyParams((params) => params.set('sort', next))
  const setYearMin = (value: number) =>
    applyParams((params) => {
      if (value > 0) params.set('year_min', String(value))
      else params.delete('year_min')
    })
  const setYearMax = (value: number) =>
    applyParams((params) => {
      if (value > 0) params.set('year_max', String(value))
      else params.delete('year_max')
    })
  const setGenre = (key: string) =>
    applyParams((params) => {
      const next = urlGenres.includes(key) ? urlGenres.filter((entry) => entry !== key) : [...urlGenres, key]
      if (next.length > 0) params.set('genre', next.join(','))
      else params.delete('genre')
    })
  const setYears = (min: number, max: number) =>
    applyParams((params) => {
      if (min > 0) params.set('year_min', String(min))
      else params.delete('year_min')
      if (max > 0) params.set('year_max', String(max))
      else params.delete('year_max')
    })
  const clearVote = () => {
    setDraftVote(0)
    applyParams((params) => params.delete('min_vote'))
  }
  const clearGenres = () => applyParams((params) => params.delete('genre'))

  /**
   * The rating slider is the one continuously-driven control on the page, so it
   * is the only one that is debounced: every `input` event would otherwise fire
   * a full catalogue scan, and the server sorts most of those client-side.
   * Selects and toggles are discrete and apply immediately.
   */
  useEffect(() => {
    if (draftVote === urlMinVote) return
    const timer = setTimeout(() => {
      applyParams((params) => {
        if (draftVote > 0) params.set('min_vote', String(draftVote))
        else params.delete('min_vote')
      })
    }, 400)
    return () => clearTimeout(timer)
  }, [draftVote, urlMinVote, applyParams])

  const resetAll = () => setSearchParams(new URLSearchParams({ type: urlType }), { replace: true })

  // The bar only needs a surface of its own once posters slide under it.
  useEffect(() => {
    const onScroll = () => {
      const top = dockRef.current?.getBoundingClientRect().top ?? 0
      setDocked(window.scrollY > 0 && top <= HEADER_HEIGHT)
    }
    onScroll()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

  // Filtering from deep in the list: the new results start right under the bar,
  // instead of wherever the browser clamps the old scroll offset to.
  const shownKeyRef = useRef(filterKey)
  useEffect(() => {
    if (shownKeyRef.current === filterKey) return
    shownKeyRef.current = filterKey
    const top = dockRef.current?.getBoundingClientRect().top
    if (top === undefined || window.scrollY === 0 || top > HEADER_HEIGHT) return
    window.scrollTo({ top: window.scrollY + top - HEADER_HEIGHT + 1, behavior: 'instant' })
  }, [filterKey])

  const genreName = (key: string) => genreLabel(key, genres.find((genre) => genre.key === key)?.label_tr)
  const hasYears = urlYearMin > 0 || urlYearMax > 0
  const hasFilters = urlGenres.length > 0 || urlMinVote > 0 || hasYears
  const removeYearsLabel = () => {
    switch (yearShape(urlYearMin, urlYearMax)) {
      case 'only':
        return t('browse.removeYears.only', { year: urlYearMin })
      case 'range':
        return t('browse.removeYears.range', { min: urlYearMin, max: urlYearMax })
      case 'after':
        return t('browse.removeYears.after', { min: urlYearMin })
      default:
        return t('browse.removeYears.before', { max: urlYearMax })
    }
  }
  const chips = [
    ...urlGenres.map((key) => ({
      id: key,
      label: genreName(key),
      removeLabel: t('browse.removeGenre', { genre: genreName(key) }),
      remove: () => setGenre(key),
    })),
    ...(urlMinVote > 0
      ? [
          {
            id: 'vote',
            label: t('browse.scoreChip', { value: urlMinVote }),
            removeLabel: t('browse.removeScore', { value: urlMinVote }),
            remove: clearVote,
          },
        ]
      : []),
    ...(hasYears
      ? [
          {
            id: 'years',
            label: yearChip(urlYearMin, urlYearMax),
            removeLabel: removeYearsLabel(),
            remove: () => setYears(0, 0),
          },
        ]
      : []),
  ]
  // Both checks can notice the same substitution; it is said once.
  const typeMismatch = substituted ? readBrowse(asResponse(substituted), 0, substituted.type).typeMismatch : ''
  const appliedNotice = firstApplied
    ? appliedFilterNotice(asResponse(firstApplied), { limit: PAGE_SIZE, type: firstApplied.type })
    : ''
  const notices = [...new Set([typeMismatch, appliedNotice].filter(Boolean))]
  const resultText = loading ? t('common.loading') : error ? t('browse.loadFailed') : resultCountLabel(reading)
  const yearTrigger = () => {
    switch (yearShape(urlYearMin, urlYearMax)) {
      case 'only':
        return t('browse.yearTrigger.only', { year: urlYearMin })
      case 'range':
        return t('browse.yearTrigger.range', { min: urlYearMin, max: urlYearMax })
      case 'after':
        return t('browse.yearTrigger.after', { min: urlYearMin })
      default:
        return t('browse.yearTrigger.before', { max: urlYearMax })
    }
  }

  return (
    <div className="page">
      {!loading && <Ambient src={items[0]?.backdrop || items[0]?.poster} strength={0.28} />}

      <div className="flex flex-wrap items-baseline justify-between gap-x-10 gap-y-2">
        <h1 className="page-title">{t('nav.discover')}</h1>
        <p className="text-sm text-muted-foreground md:order-last" role="status" aria-live="polite">
          {error ? '' : resultText}
          {error && <span className="sr-only">{resultText}</span>}
        </p>
        <div className="flex w-full gap-6 md:mr-auto md:w-auto" role="group" aria-label={t('browse.typeFilter')}>
          {TYPE_TABS.map((key) => (
            <button
              key={key}
              type="button"
              onClick={() => setType(key)}
              className={wordTab(urlType === key)}
              aria-pressed={urlType === key}
            >
              {t(`browse.tabs.${key}`)}
            </button>
          ))}
        </div>
      </div>

      <div ref={dockRef} className="h-3" aria-hidden="true" />
      <div
        className={cn(
          'sticky top-[var(--header-h)] z-30 -mx-[var(--gutter)] px-[var(--gutter)] py-2.5 transition-[background-color]',
          docked && 'bg-background/80 backdrop-blur-xl',
        )}
      >
        <div className="flex flex-wrap items-start gap-2 lg:flex-nowrap">
          <FilterPopover
            label={
              <>
                {t('browse.genre')}
                {urlGenres.length > 0 && <span className="tabular-nums text-primary">{urlGenres.length}</span>}
              </>
            }
            triggerLabel={urlGenres.length > 0 ? t('browse.genreSelected', { count: urlGenres.length }) : t('browse.genre')}
            title={t('browse.genresTitle')}
            active={urlGenres.length > 0}
            panelClassName="w-[min(44rem,calc(100vw-2*var(--gutter)))] pb-3"
            doneLabel={t('browse.done')}
          >
            {() => (
              <GenrePanel groups={groups} failed={genresError} selected={urlGenres} onToggle={setGenre} onClear={clearGenres} />
            )}
          </FilterPopover>
          <FilterPopover
            label={t('browse.score')}
            triggerLabel={draftVote > 0 ? t('browse.scoreAtLeast', { value: draftVote }) : t('browse.score')}
            title={t('browse.minScore')}
            active={draftVote > 0}
            panelClassName="w-80"
            doneLabel={t('browse.done')}
          >
            {() => (
              <ScorePanel
                value={draftVote}
                max={RATING_MAX}
                step={RATING_STEP}
                onChange={(value) => setDraftVote(roundToStep(value))}
              />
            )}
          </FilterPopover>
          <FilterPopover
            label={t('browse.year')}
            triggerLabel={hasYears ? yearTrigger() : t('browse.year')}
            title={t('browse.yearRange')}
            active={hasYears}
            panelClassName="w-80"
            doneLabel={t('browse.done')}
          >
            {() => (
              <YearPanel
                min={urlYearMin}
                max={urlYearMax}
                options={YEAR_OPTIONS}
                onMin={setYearMin}
                onMax={setYearMax}
                onRange={setYears}
              />
            )}
          </FilterPopover>

          <FilterPopover
            kind="menu"
            align="end"
            label={<span className="max-sm:hidden">{sortLabel(urlSort)}</span>}
            triggerLabel={t(`browse.sortTrigger.${urlSort}`)}
            title={t('browse.sortTitle')}
            icon={<ArrowUpDown className="-ml-1 h-4 w-4 opacity-70" aria-hidden="true" />}
            className="ml-auto lg:order-last"
            panelClassName="w-56"
          >
            {(close) => (
              <SortMenu
                value={urlSort}
                onSelect={(next) => {
                  setSort(next)
                  close()
                }}
              />
            )}
          </FilterPopover>

          {hasFilters && (
            <div className="no-scrollbar -mx-[var(--gutter)] flex w-[calc(100%+2*var(--gutter))] shrink-0 items-center gap-2 overflow-x-auto px-[var(--gutter)] lg:mx-0 lg:w-auto lg:min-w-0 lg:flex-1 lg:flex-wrap lg:px-0 lg:pl-2">
              {chips.map((chip) => (
                <button
                  key={chip.id}
                  type="button"
                  onClick={chip.remove}
                  aria-label={chip.removeLabel}
                  className="inline-flex min-h-11 shrink-0 items-center gap-1.5 rounded-full bg-primary/15 pl-4 pr-3 text-sm font-semibold text-primary transition-colors hover:bg-primary/25"
                >
                  {chip.label}
                  <X className="h-4 w-4" aria-hidden="true" />
                </button>
              ))}
              <button
                type="button"
                onClick={resetAll}
                className="min-h-11 shrink-0 rounded-full px-3 text-sm font-semibold text-foreground/75 transition-colors hover:text-foreground"
              >
                {t('browse.reset')}
              </button>
            </div>
          )}
        </div>
      </div>

      {!error &&
        notices.map((notice) => (
          <p key={notice} className="mt-3 text-sm text-muted-foreground" aria-live="polite">
            {notice}
          </p>
        ))}

      {loading && <PosterGridSkeleton className="mt-4" />}

      {!loading && error && (
        <EmptyState
          role="alert"
          title={t('browse.loadFailedTitle')}
          description={t('browse.loadFailed')}
          action={<Button onClick={() => setAttempt((value) => value + 1)}>{t('common.retry')}</Button>}
        />
      )}

      {!loading && !error && items.length === 0 && (
        <EmptyState
          title={urlGenres.length > 0 ? t('browse.emptyWithGenres') : t('browse.empty')}
          description={t('browse.emptyHint')}
          action={hasFilters && <Button onClick={resetAll}>{t('browse.removeAll')}</Button>}
        />
      )}

      {!loading && !error && items.length > 0 && (
        <>
          <div className="poster-grid mt-4">
            {/* A plain card: the download/copy overlay this used to carry
                indexed into the detail payload's `videos[]`, which the TMDB
                catalogue does not have. A source is resolved per title on the
                detail page, so the grid has nothing to download yet. */}
            {items.map((item) => (
              <MediaCard key={`${item.id}-${item.type}`} item={item} />
            ))}
          </div>

          <div ref={sentinelRef} className="mt-8 flex h-12 items-center justify-center">
            {loadingMore && (
              <>
                <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" aria-hidden="true" />
                <span className="sr-only">{t('browse.loadingMore')}</span>
              </>
            )}
          </div>

          {/* A paging failure, not a page-1 failure: the grid above is intact and
              correct for the rows it holds, so this is an interruption of the
              *next* page rather than of the results. The copy says so, because
              the alternative is a grid that quietly stops growing. */}
          {moreError && !loadingMore && (
            <div className="flex flex-wrap items-center justify-center gap-x-4 gap-y-2" role="alert">
              <p className="text-sm text-destructive">{t('browse.moreFailed')}</p>
              <Button variant="secondary" size="sm" className="min-h-11" onClick={() => void loadMore(true)}>
                {t('browse.retryMore')}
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
                {t('browse.showMore')}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  )
}
