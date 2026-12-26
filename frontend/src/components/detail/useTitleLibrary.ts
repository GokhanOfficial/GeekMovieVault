import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { MediaDetail, MediaType } from '../../api/media'
import { putFavorite, removeFavorite } from '../../api/favorites'
import {
  createUserList,
  getMediaTrackingStatus,
  getUserLists,
  markWatched as markWatchedRequest,
  putUserListItem,
  removeUserListItem,
  upsertProgress,
  type MediaTrackingStatus,
  type ProgressItem,
  type UpsertProgressInput,
  type UserList,
  type WatchedEpisode,
  type WatchedRequest,
} from '../../api/tracking'
import { episodeCode } from './detailCopy'
import {
  airedEpisodes,
  airedSpecials,
  applyWatch,
  clearCompleted,
  expandScope,
  reinstateCompleted,
  restoreKeys,
  watchKey,
  watchedKeySet,
} from './watchedState'
import { useT, type Translate } from '../../i18n'
import { useRevalidateOnFocus } from '../../hooks/useRevalidateOnFocus'

type ProgressInput = Pick<
  UpsertProgressInput,
  | 'season'
  | 'episode'
  | 'position_seconds'
  | 'duration_seconds'
  | 'completed'
  | 'source_provider'
  | 'source_quality'
  | 'source_lang'
>

/**
 * A short notice about what just happened. Held as a recipe rather than as text,
 * so it follows a language change.
 */
export type StatusNote = (t: Translate) => string

/** 404 is the server saying the scope held nothing it may mark (not aired, or not in the catalogue). */
function failureNote(err: unknown): StatusNote {
  const status = (err as { response?: { status?: number } } | null)?.response?.status
  return status === 404 ? (t) => t('detail.notice.episodeNotFound') : (t) => t('detail.notice.watchedFailed')
}

function watchedNote({ action, scope, season, episode }: WatchedRequest): StatusNote {
  const done = action === 'mark'
  switch (scope) {
    case 'episode':
      return (t) => (done ? t('detail.notice.episodeMarked') : t('detail.notice.episodeUnmarked'))
    case 'through':
      return (t) => {
        const code = episodeCode(season ?? 0, episode ?? 0)
        return done ? t('detail.notice.throughMarked', { code }) : t('detail.notice.throughUnmarked', { code })
      }
    case 'season':
      if (season === 0) return (t) => (done ? t('detail.notice.specialsMarked') : t('detail.notice.specialsUnmarked'))
      return (t) =>
        done
          ? t('detail.notice.seasonMarked', { season: season ?? 0 })
          : t('detail.notice.seasonUnmarked', { season: season ?? 0 })
    case 'show':
      return (t) => (done ? t('detail.notice.marked') : t('detail.notice.unmarked'))
  }
}

/**
 * Everything the viewer has done with one title: favourite, lists, collections
 * and playback progress. Mounted per title, so nothing here has to be reset.
 */
export function useTitleLibrary(data: MediaDetail, type: MediaType, signedIn: boolean) {
  const [isFavorite, setIsFavorite] = useState(data.is_favorite)
  const [favLoading, setFavLoading] = useState(false)
  const t = useT()
  const [note, setNote] = useState<{ say: StatusNote } | null>(null)
  const setStatus = useCallback((next: StatusNote | '') => setNote(next ? { say: next } : null), [])
  const status = note ? note.say(t) : ''
  const [tracking, setTracking] = useState<MediaTrackingStatus | null>(null)
  const [inWatchlist, setInWatchlist] = useState(false)
  const [isWatched, setIsWatched] = useState(false)
  const [collectionIds, setCollectionIds] = useState<number[]>([])
  const [collections, setCollections] = useState<UserList[]>([])
  const [busy, setBusy] = useState<string | null>(null)
  const isSeries = type !== 'movie'

  // Marks are sent one after another, so a late failure cannot undo a later success.
  const markQueue = useRef<Promise<unknown>>(Promise.resolve())
  const pendingMarksRef = useRef(0)
  const trackingRef = useRef<MediaTrackingStatus | null>(null)
  useEffect(() => {
    trackingRef.current = tracking
  }, [tracking])
  const refreshedRef = useRef(new Set<string>())
  /** The watched list as the server last confirmed it: what a failed mark falls back to. */
  const confirmedRef = useRef<WatchedEpisode[] | null>(null)
  const loadControllerRef = useRef<AbortController | null>(null)
  const loadSeqRef = useRef(0)

  const invalidateTrackingReads = useCallback(() => {
    loadSeqRef.current += 1
    loadControllerRef.current?.abort()
    loadControllerRef.current = null
  }, [])

  const loadTracking = useCallback(
    (background: boolean) => {
      if (!signedIn) return
      if (background && pendingMarksRef.current > 0) return
      loadControllerRef.current?.abort()
      const controller = new AbortController()
      loadControllerRef.current = controller
      const seq = ++loadSeqRef.current
      const reqOpts = background ? { background: true } : undefined
      getMediaTrackingStatus(data.id, controller.signal, reqOpts)
        .then((res) => {
          if (controller.signal.aborted || loadControllerRef.current !== controller || loadSeqRef.current !== seq) {
            return
          }
          if (background && pendingMarksRef.current > 0) return
          confirmedRef.current = res.watched_episodes
          setTracking(res)
          setInWatchlist(res.in_watchlist)
          setIsWatched(res.is_watched)
          setCollectionIds(res.collection_ids)
        })
        .catch(() => {
          // Silently ignore if tracking endpoint is unavailable or unmocked.
        })

      getUserLists(controller.signal, reqOpts)
        .then((lists) => {
          if (controller.signal.aborted || loadControllerRef.current !== controller || loadSeqRef.current !== seq) {
            return
          }
          setCollections(lists.filter((l) => l.kind === 'collection'))
        })
        .catch(() => {
          // Silently ignore.
        })
    },
    [data.id, signedIn],
  )

  // Load user tracking status & custom collections silently when signed in.
  useEffect(() => {
    loadTracking(false)
    return () => loadControllerRef.current?.abort()
  }, [loadTracking])

  useRevalidateOnFocus(() => loadTracking(true), { enabled: signedIn })

  const progressMap = useMemo(() => {
    const map = new Map<string, ProgressItem>()
    for (const item of tracking?.progress ?? []) {
      map.set(`${item.season}:${item.episode}`, item)
    }
    return map
  }, [tracking])

  const watchedKeys = useMemo(() => watchedKeySet(tracking), [tracking])
  const aired = useMemo(() => airedEpisodes(data.seasons ?? []), [data.seasons])
  const specials = useMemo(() => airedSpecials(data.seasons ?? []), [data.seasons])

  const listItem = useMemo(
    () => ({
      media_id: data.id,
      media_type: type,
      title: data.title,
      poster: data.poster,
      year: data.year,
      vote_average: data.vote_average,
    }),
    [data, type],
  )

  const saveProgress = useCallback(
    (input: ProgressInput) => {
      if (!signedIn) return
      void upsertProgress({
        media_id: data.id,
        media_type: type,
        title: data.title,
        poster: data.poster,
        backdrop: data.backdrop,
        ...input,
      })
        .then((saved) => {
          if (!saved) return
          setTracking((prev) => {
            const base: MediaTrackingStatus = prev ?? {
              media_id: data.id,
              in_watchlist: false,
              is_watched: false,
              collection_ids: [],
              progress: [],
              latest_progress: null,
              watched_episodes: null,
              next_up: null,
            }
            const filtered = base.progress.filter((p) => !(p.season === saved.season && p.episode === saved.episode))
            return {
              ...base,
              progress: [...filtered, saved],
              latest_progress: saved,
              // The server folds a finished episode into the watched list; show it without waiting.
              watched_episodes:
                saved.completed && base.watched_episodes
                  ? applyWatch(base.watched_episodes, [{ season: saved.season, episode: saved.episode }], 'mark')
                  : base.watched_episodes,
            }
          })
          if (!saved.completed) return
          if (confirmedRef.current) {
            confirmedRef.current = applyWatch(confirmedRef.current, [{ season: saved.season, episode: saved.episode }], 'mark')
          }
          if (type === 'movie') setIsWatched(true)
          // What to watch next changed: ask once per finished episode, not on every report after 90%.
          const key = watchKey(saved.season, saved.episode)
          if (refreshedRef.current.has(key)) return
          refreshedRef.current.add(key)
          getMediaTrackingStatus(data.id)
            .then((res) => {
              confirmedRef.current = res.watched_episodes
              setTracking((prev) =>
                prev ? { ...prev, watched_episodes: res.watched_episodes, next_up: res.next_up } : prev,
              )
            })
            .catch(() => {
              refreshedRef.current.delete(key)
            })
        })
        .catch(() => {
          // Non-blocking background sync.
        })
    },
    [data, signedIn, type],
  )

  const toggleFavorite = async () => {
    setFavLoading(true)
    setStatus('')
    try {
      if (isFavorite) {
        await removeFavorite(data.id, type)
        setIsFavorite(false)
        setStatus((t) => t('detail.notice.favoriteRemoved'))
      } else {
        await putFavorite(data.id, type)
        setIsFavorite(true)
        setStatus((t) => t('detail.notice.favoriteAdded'))
      }
    } catch (err) {
      console.error('Favori güncellenemedi', err)
      setStatus((t) => t('detail.notice.favoriteFailed'))
    } finally {
      setFavLoading(false)
    }
  }

  const toggleWatchlist = async () => {
    setBusy('watchlist')
    setStatus('')
    invalidateTrackingReads()
    try {
      if (inWatchlist) {
        await removeUserListItem('watchlist', data.id)
        invalidateTrackingReads()
        setInWatchlist(false)
        setStatus((t) => t('detail.notice.watchLaterRemoved'))
      } else {
        await putUserListItem('watchlist', listItem)
        invalidateTrackingReads()
        setInWatchlist(true)
        setStatus((t) => t('detail.notice.watchLaterAdded'))
      }
    } catch {
      setStatus((t) => t('detail.notice.listFailed'))
    } finally {
      setBusy(null)
    }
  }

  const syncIsWatched = (value: boolean) => {
    setIsWatched(value)
    setTracking((prev) => (prev ? { ...prev, is_watched: value } : prev))
  }

  /** A film: the list toggle. A series goes through `markWatched` with scope `show`. */
  const toggleWatched = async () => {
    setBusy('watched')
    setStatus('')
    invalidateTrackingReads()
    try {
      if (isWatched) {
        await removeUserListItem('watched', data.id)
        invalidateTrackingReads()
        syncIsWatched(false)
        setStatus((t) => t('detail.notice.unmarked'))
      } else {
        await putUserListItem('watched', listItem)
        invalidateTrackingReads()
        syncIsWatched(true)
        setStatus((t) => t('detail.notice.marked'))
      }
    } catch {
      setStatus((t) => t('detail.notice.watchedFailed'))
    } finally {
      setBusy(null)
    }
  }

  /**
   * Marks or unmarks episodes. The list updates at once and the server's answer
   * (watched list + what to watch next) replaces the guess; a failure puts back
   * only the episodes this call touched and says so.
   */
  const markWatched = useCallback(
    (req: WatchedRequest): Promise<boolean> => {
      const special = isSeries && req.season === 0 && (req.scope === 'episode' || req.scope === 'season')
      const keys = isSeries ? expandScope(special ? specials : aired, req) : [{ season: 0, episode: 0 }]
      // Only these scopes can come up empty on the server (404); `show` is always sent.
      const needsEpisodes = req.scope === 'episode' || req.scope === 'season' || req.scope === 'through'
      if (!signedIn || (needsEpisodes && keys.length === 0)) {
        if (signedIn) setStatus((t) => t('detail.notice.nothingAired'))
        return Promise.resolve(false)
      }
      const unmark = req.action === 'unmark'
      const optimistic = (t: MediaTrackingStatus): MediaTrackingStatus => ({
        ...t,
        watched_episodes: applyWatch(t.watched_episodes ?? [], keys, req.action),
        // The server resets `completed` on an unmark, so the local record must agree.
        progress: unmark ? clearCompleted(t.progress, keys) : t.progress,
        latest_progress:
          unmark && t.latest_progress ? (clearCompleted([t.latest_progress], keys)[0] ?? null) : t.latest_progress,
      })
      // What this call is about to clear, read from the freshest state (earlier calls' guesses included).
      const current = trackingRef.current
      const cleared = unmark
        ? keys.filter((k) => current?.progress.some((p) => p.completed && p.season === k.season && p.episode === k.episode))
        : []
      if (current) trackingRef.current = optimistic(current)
      setTracking((prev) => (prev ? optimistic(prev) : prev))
      if (req.scope === 'show') setBusy('watched')
      setStatus('')
      invalidateTrackingReads()

      const run = async (): Promise<boolean> => {
        try {
          const res = await markWatchedRequest(data.id, req)
          invalidateTrackingReads()
          confirmedRef.current = res.watched_episodes
          const have = new Set(res.watched_episodes.map((w) => watchKey(w.season, w.episode)))
          // Mirrors the server: the title is "watched" once every aired episode is.
          let all: boolean | null = null
          // A special says nothing about having watched the show.
          if (special) all = null
          else if (req.action === 'unmark') all = false
          else if (!isSeries) all = true
          else if (aired.length > 0) all = aired.every((k) => have.has(watchKey(k.season, k.episode)))
          setTracking((prev) =>
            prev
              ? {
                  ...prev,
                  watched_episodes: res.watched_episodes,
                  next_up: res.next_up,
                  is_watched: all ?? prev.is_watched,
                }
              : prev,
          )
          if (all !== null) setIsWatched(all)
          setStatus(watchedNote(req))
          return true
        } catch (err) {
          // Read when it runs: every earlier call has settled, so this is the server's last word.
          const confirmed = confirmedRef.current
          setTracking((prev) =>
            prev
              ? {
                  ...prev,
                  watched_episodes: confirmed ? restoreKeys(prev.watched_episodes ?? [], confirmed, keys) : null,
                  progress: reinstateCompleted(prev.progress, cleared),
                  latest_progress: prev.latest_progress
                    ? (reinstateCompleted([prev.latest_progress], cleared)[0] ?? null)
                    : prev.latest_progress,
                }
              : prev,
          )
          setStatus(failureNote(err))
          return false
        } finally {
          pendingMarksRef.current = Math.max(0, pendingMarksRef.current - 1)
          if (req.scope === 'show') setBusy(null)
        }
      }
      pendingMarksRef.current += 1
      const task = markQueue.current.then(run)
      markQueue.current = task
      return task
    },
    [aired, data.id, invalidateTrackingReads, isSeries, setStatus, signedIn, specials],
  )

  const toggleCollection = async (list: UserList) => {
    const exists = collectionIds.includes(list.id)
    setBusy(`collection-${list.id}`)
    setStatus('')
    invalidateTrackingReads()
    try {
      if (exists) {
        await removeUserListItem(list.id, data.id)
        invalidateTrackingReads()
        setCollectionIds((prev) => prev.filter((id) => id !== list.id))
        setStatus((t) => t('detail.notice.collectionRemoved', { name: list.name }))
      } else {
        await putUserListItem(list.id, listItem)
        invalidateTrackingReads()
        setCollectionIds((prev) => (prev.includes(list.id) ? prev : [...prev, list.id]))
        setStatus((t) => t('detail.notice.collectionAdded', { name: list.name }))
      }
    } catch {
      setStatus((t) => t('detail.notice.collectionUpdateFailed'))
    } finally {
      setBusy(null)
    }
  }

  /** Resolves true once the collection exists, so the form knows to clear itself. */
  const createCollection = async (name: string): Promise<boolean> => {
    setBusy('collection-create')
    setStatus('')
    invalidateTrackingReads()
    try {
      const created = await createUserList(name)
      await putUserListItem(created.id, listItem)
      invalidateTrackingReads()
      setCollections((prev) => [...prev, created])
      setCollectionIds((prev) => [...prev, created.id])
      setStatus((t) => t('detail.notice.collectionCreated', { name: created.name }))
      return true
    } catch {
      setStatus((t) => t('detail.notice.collectionCreateFailed'))
      return false
    } finally {
      setBusy(null)
    }
  }

  return {
    isFavorite,
    favLoading,
    inWatchlist,
    isWatched,
    collections,
    collectionIds,
    busy,
    status,
    setStatus,
    isSeries,
    trackingLoaded: tracking !== null,
    latest: tracking?.latest_progress ?? null,
    progressMap,
    watchedKeys,
    nextUp: tracking?.next_up ?? null,
    markWatched,
    saveProgress,
    toggleFavorite,
    toggleWatchlist,
    toggleWatched,
    toggleCollection,
    createCollection,
  }
}

export type TitleLibrary = ReturnType<typeof useTitleLibrary>
