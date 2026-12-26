import { useCallback, useEffect, useRef, useState } from 'react'
import type { MediaItem } from '../../api/media'
import { useT } from '../../i18n'
import MediaCard, { episodeHref } from '../media/MediaCard'
import { Skeleton } from '../ui/skeleton'
import FeatureCard from './FeatureCard'
import Rail, { RailItem, SLOT } from './Rail'
import RankedSlot from './RankedSlot'
import { EMPTY, type HomeRow } from './homeRows'
import { episodeLabel } from './text'

const TOP = 10

/** One TMDB shelf, paged as the viewer nears its end. */
export default function MediaRow({ title, initialItems, look, fetchMore, isEpisode }: Omit<HomeRow, 'id'>) {
  const [items, setItems] = useState<MediaItem[]>(initialItems)
  const [apiPage, setApiPage] = useState(1)
  const [loading, setLoading] = useState(false)
  const [hasMore, setHasMore] = useState(true)

  // Without an in-flight guard the "prefetch on approach" branch fired again on
  // every render while a request was open, requesting the same page N times.
  const inFlight = useRef(false)
  const controllerRef = useRef<AbortController | null>(null)

  // A new payload from the parent (first load, or a refresh) resets the row and
  // cancels any in-flight paging for the previous set.
  useEffect(() => {
    controllerRef.current?.abort()
    controllerRef.current = null
    inFlight.current = false
    setLoading(false)
    setItems(initialItems)
    setApiPage(1)
    setHasMore(initialItems.length > 0)
  }, [initialItems])

  useEffect(() => () => controllerRef.current?.abort(), [])

  const loadMore = useCallback(async () => {
    if (inFlight.current || !fetchMore) return

    const controller = new AbortController()
    controllerRef.current = controller
    inFlight.current = true
    setLoading(true)
    const nextPage = apiPage + 1

    try {
      const res = await fetchMore(nextPage, controller.signal)
      if (controller.signal.aborted || controllerRef.current !== controller) return
      const incoming = res.data.items ?? EMPTY
      if (incoming.length === 0) {
        setHasMore(false)
        return
      }
      setItems((prev) => {
        const merged = Array.from(new Map([...prev, ...incoming].map((item) => [item.id, item])).values())
        // Overlapping pages: when nothing new survives the dedup, asking for the
        // next page would return the same rows forever.
        if (merged.length === prev.length) setHasMore(false)
        return merged
      })
      setApiPage(nextPage)
    } catch (err) {
      if (controller.signal.aborted || controllerRef.current !== controller) return
      console.error('Raf yüklenemedi', err)
      setHasMore(false)
    } finally {
      if (controllerRef.current === controller) {
        controllerRef.current = null
        inFlight.current = false
        setLoading(false)
      }
    }
  }, [apiPage, fetchMore])

  if (items.length === 0) return null

  if (look === 'ranked') {
    return (
      <Rail title={title} ordered>
        {items.slice(0, TOP).map((item, position) => (
          <RankedSlot key={`${item.id}-${item.type}`} rank={position + 1}>
            <MediaCard item={item} />
          </RankedSlot>
        ))}
      </Rail>
    )
  }

  const slot = isEpisode ? SLOT.still : SLOT[look]

  return (
    <Rail
      title={title}
      hasMore={hasMore && Boolean(fetchMore)}
      loading={loading}
      onNearEnd={() => void loadMore()}
    >
      {items.map((item) => {
        // S1E1 and S2E1 share an episode number, so the season has to be part
        // of the key or React reuses the wrong card while paging.
        const key = isEpisode
          ? `${item.id}-${item.type}-${item.season_number ?? 0}-${item.episode_number ?? 0}`
          : `${item.id}-${item.type}`
        return (
          <RailItem key={key} className={slot}>
            {isEpisode ? (
              <EpisodeCard item={item} />
            ) : look === 'feature' ? (
              <FeatureCard item={item} />
            ) : (
              <MediaCard item={item} variant={look === 'still' ? 'backdrop' : 'poster'} />
            )}
          </RailItem>
        )
      })}
      {loading &&
        [0, 1, 2].map((n) => (
          <li key={`loading-${n}`} className={`shrink-0 ${slot}`} aria-hidden="true">
            <Skeleton className={look === 'poster' ? 'aspect-poster' : 'aspect-backdrop'} />
          </li>
        ))}
    </Rail>
  )
}

function EpisodeCard({ item }: { item: MediaItem }) {
  const t = useT()
  // Season 0 is the specials; a card without a season is not an episode.
  const numbered = item.season_number != null && Boolean(item.episode_number)
  const name = item.episode_name || (numbered ? t('home.episodeName', { episode: item.episode_number! }) : '')
  return (
    <MediaCard
      item={item}
      variant="backdrop"
      to={numbered ? episodeHref(item, item.season_number!, item.episode_number!) : undefined}
      caption={
        numbered ? (
          <span className="flex gap-2.5">
            <span className="shrink-0 font-medium tabular-nums text-foreground">
              {episodeLabel(item.season_number!, item.episode_number!)}
            </span>
            <span className="truncate">{name}</span>
          </span>
        ) : (
          name
        )
      }
    />
  )
}
