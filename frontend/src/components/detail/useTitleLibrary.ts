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
  applyWatch,
  clearCompleted,
  expandScope,
  reinstateCompleted,
  restoreKeys,
  watchKey,
  watchedKeySet,
} from './watchedState'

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

/** 404 is the server saying the scope held nothing it may mark (not aired, or not in the catalogue). */
function failureMessage(err: unknown): string {
  const status = (err as { response?: { status?: number } } | null)?.response?.status
  return status === 404
    ? 'Bölüm bulunamadı ya da henüz yayınlanmadı.'
    : 'İzlendi durumu güncellenemedi. Tekrar dene.'
}

function watchedMessage({ action, scope, season, episode }: WatchedRequest): string {
  const done = action === 'mark'
  switch (scope) {
    case 'episode':
      return done ? 'Bölüm izlendi olarak işaretlendi.' : 'Bölümün izlendi işareti kaldırıldı.'
    case 'through':
      return done
        ? `${episodeCode(season ?? 0, episode ?? 0)} dahil önceki bölümler izlendi olarak işaretlendi.`
        : `${episodeCode(season ?? 0, episode ?? 0)} dahil önceki bölümlerin izlendi işareti kaldırıldı.`
    case 'season':
      return done ? `Sezon ${season} izlendi olarak işaretlendi.` : `Sezon ${season} izlenmedi olarak işaretlendi.`
    case 'show':
      return done ? 'İzlendi olarak işaretlendi.' : 'İzlendi işareti kaldırıldı.'
  }
}

/**
 * Everything the viewer has done with one title: favourite, lists, collections
 * and playback progress. Mounted per title, so nothing here has to be reset.
 */
export function useTitleLibrary(data: MediaDetail, type: MediaType, signedIn: boolean) {
  const [isFavorite, setIsFavorite] = useState(data.is_favorite)
  const [favLoading, setFavLoading] = useState(false)
  const [status, setStatus] = useState('')
  const [tracking, setTracking] = useState<MediaTrackingStatus | null>(null)
  const [inWatchlist, setInWatchlist] = useState(false)
  const [isWatched, setIsWatched] = useState(false)
  const [collectionIds, setCollectionIds] = useState<number[]>([])
  const [collections, setCollections] = useState<UserList[]>([])
  const [busy, setBusy] = useState<string | null>(null)
  const isSeries = type !== 'movie'

  // Marks are sent one after another, so a late failure cannot undo a later success.
  const markQueue = useRef<Promise<unknown>>(Promise.resolve())
  const trackingRef = useRef<MediaTrackingStatus | null>(null)
  useEffect(() => {
    trackingRef.current = tracking
  }, [tracking])
  const refreshedRef = useRef(new Set<string>())
  /** The watched list as the server last confirmed it: what a failed mark falls back to. */
  const confirmedRef = useRef<WatchedEpisode[] | null>(null)

  // Load user tracking status & custom collections silently when signed in.
  useEffect(() => {
    if (!signedIn) return
    const controller = new AbortController()
    getMediaTrackingStatus(data.id, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        confirmedRef.current = res.watched_episodes
        setTracking(res)
        setInWatchlist(res.in_watchlist)
        setIsWatched(res.is_watched)
        setCollectionIds(res.collection_ids)
      })
      .catch(() => {
        // Silently ignore if tracking endpoint is unavailable or unmocked.
      })

    getUserLists(controller.signal)
      .then((lists) => {
        if (controller.signal.aborted) return
        setCollections(lists.filter((l) => l.kind === 'collection'))
      })
      .catch(() => {
        // Silently ignore.
      })

    return () => controller.abort()
  }, [data.id, signedIn])

  const progressMap = useMemo(() => {
    const map = new Map<string, ProgressItem>()
    for (const item of tracking?.progress ?? []) {
      map.set(`${item.season}:${item.episode}`, item)
    }
    return map
  }, [tracking])

  const watchedKeys = useMemo(() => watchedKeySet(tracking), [tracking])
  const aired = useMemo(() => airedEpisodes(data.seasons ?? []), [data.seasons])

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
        setStatus('Favorilerden çıkarıldı.')
      } else {
        await putFavorite(data.id, type)
        setIsFavorite(true)
        setStatus('Favorilere eklendi.')
      }
    } catch (err) {
      console.error('Favori güncellenemedi', err)
      setStatus('Favori güncellenemedi. Tekrar dene.')
    } finally {
      setFavLoading(false)
    }
  }

  const toggleWatchlist = async () => {
    setBusy('watchlist')
    setStatus('')
    try {
      if (inWatchlist) {
        await removeUserListItem('watchlist', data.id)
        setInWatchlist(false)
        setStatus('Daha sonra izle listesinden çıkarıldı.')
      } else {
        await putUserListItem('watchlist', listItem)
        setInWatchlist(true)
        setStatus('Daha sonra izle listesine eklendi.')
      }
    } catch {
      setStatus('Liste güncellenemedi. Tekrar dene.')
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
    try {
      if (isWatched) {
        await removeUserListItem('watched', data.id)
        syncIsWatched(false)
        setStatus('İzlendi işareti kaldırıldı.')
      } else {
        await putUserListItem('watched', listItem)
        syncIsWatched(true)
        setStatus('İzlendi olarak işaretlendi.')
      }
    } catch {
      setStatus('İzlendi durumu güncellenemedi. Tekrar dene.')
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
      const keys = isSeries ? expandScope(aired, req) : [{ season: 0, episode: 0 }]
      // Only these scopes can come up empty on the server (404); `show` is always sent.
      const needsEpisodes = req.scope === 'episode' || req.scope === 'season' || req.scope === 'through'
      if (!signedIn || (needsEpisodes && keys.length === 0)) {
        if (signedIn) setStatus('Bu kapsamda yayınlanmış bölüm yok.')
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

      const run = async (): Promise<boolean> => {
        try {
          const res = await markWatchedRequest(data.id, req)
          confirmedRef.current = res.watched_episodes
          const have = new Set(res.watched_episodes.map((w) => watchKey(w.season, w.episode)))
          // Mirrors the server: the title is "watched" once every aired episode is.
          let all: boolean | null = null
          if (req.action === 'unmark') all = false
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
          setStatus(watchedMessage(req))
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
          setStatus(failureMessage(err))
          return false
        } finally {
          if (req.scope === 'show') setBusy(null)
        }
      }
      const task = markQueue.current.then(run)
      markQueue.current = task
      return task
    },
    [aired, data.id, isSeries, setStatus, signedIn],
  )

  const toggleCollection = async (list: UserList) => {
    const exists = collectionIds.includes(list.id)
    setBusy(`collection-${list.id}`)
    setStatus('')
    try {
      if (exists) {
        await removeUserListItem(list.id, data.id)
        setCollectionIds((prev) => prev.filter((id) => id !== list.id))
        setStatus(`${list.name} koleksiyonundan çıkarıldı.`)
      } else {
        await putUserListItem(list.id, listItem)
        setCollectionIds((prev) => (prev.includes(list.id) ? prev : [...prev, list.id]))
        setStatus(`${list.name} koleksiyonuna eklendi.`)
      }
    } catch {
      setStatus('Koleksiyon güncellenemedi.')
    } finally {
      setBusy(null)
    }
  }

  /** Resolves true once the collection exists, so the form knows to clear itself. */
  const createCollection = async (name: string): Promise<boolean> => {
    setBusy('collection-create')
    setStatus('')
    try {
      const created = await createUserList(name)
      await putUserListItem(created.id, listItem)
      setCollections((prev) => [...prev, created])
      setCollectionIds((prev) => [...prev, created.id])
      setStatus(`${created.name} koleksiyonu oluşturuldu ve eklendi.`)
      return true
    } catch {
      setStatus('Koleksiyon oluşturulamadı.')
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
