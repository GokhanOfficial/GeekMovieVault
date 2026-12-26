import { useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { Play, X } from 'lucide-react'
import { deleteProgress, getContinueWatching, type ProgressItem } from '../../api/tracking'
import { MEDIA_TYPE_LABEL } from '../../api/media'
import { useRevalidateOnFocus } from '../../hooks/useRevalidateOnFocus'
import { tmdbSize } from '../../lib/image'
import { cn } from '../../lib/utils'
import Rail, { RailItem, SLOT } from '../home/Rail'
import { episodeLabel } from '../home/text'
import { t as translate } from '../../i18n/core'
import { useT } from '../../i18n/react'
import CardImage from './CardImage'

/** Builds the detail/player deep link for a Continue Watching entry. */
export function progressHref(item: ProgressItem): string {
  const base = `/media/${item.media_id}?type=${item.media_type}`
  if (item.completed && item.next_season && item.next_episode) {
    return `${base}&season=${item.next_season}&ep=${item.next_episode}`
  }
  // Season 0 is the specials; a film has no episode number.
  if (item.episode > 0) {
    return `${base}&season=${item.season}&ep=${item.episode}`
  }
  return base
}

/** Formats remaining playback time (in Turkish e.g. "24 dk kaldı", "1 sa 15 dk kaldı"). */
export function formatRemainingTime(item: ProgressItem): string {
  if (item.completed && item.next_season && item.next_episode) {
    return translate('media.continueWatching.nextEpisode')
  }
  if (item.completed) {
    return translate('media.continueWatching.completed')
  }
  if (item.duration_seconds > 0) {
    const remainingSeconds = Math.max(0, item.duration_seconds - item.position_seconds)
    if (remainingSeconds < 60) {
      return translate('media.continueWatching.underMinute')
    }
    const totalMinutes = Math.max(1, Math.round(remainingSeconds / 60))
    const hours = Math.floor(totalMinutes / 60)
    const minutes = totalMinutes % 60
    if (hours > 0) {
      return minutes > 0
        ? translate('media.continueWatching.hoursMinutesLeft', { hours, minutes })
        : translate('media.continueWatching.hoursLeft', { count: hours })
    }
    return translate('media.continueWatching.minutesLeft', { count: totalMinutes })
  }
  if (item.progress_percent > 0) {
    return translate('media.continueWatching.watched', { percent: Math.round(clampPercent(item.progress_percent)) })
  }
  return translate('media.continueWatching.title')
}

export function progressBadgeLabel(item: ProgressItem): string {
  if (item.completed && item.next_season && item.next_episode) {
    return episodeLabel(item.next_season, item.next_episode)
  }
  if (item.episode > 0) {
    return episodeLabel(item.season, item.episode)
  }
  return MEDIA_TYPE_LABEL[item.media_type] ?? item.media_type
}

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0
  return Math.max(0, Math.min(100, value))
}

interface ContinueWatchingCardProps {
  item: ProgressItem
  onRemove?: (item: ProgressItem) => void
  removing?: boolean
  className?: string
}

/**
 * Single Continue Watching card.
 *
 * The remove button is rendered as a sibling of the `<Link>`, never nested
 * inside it, keeping keyboard activation and screen reader semantics valid.
 */
export function ContinueWatchingCard({ item, onRemove, removing = false, className }: ContinueWatchingCardProps) {
  const t = useT()
  const image = item.backdrop || item.poster
  const title = item.title || item.media_id
  const badgeText = progressBadgeLabel(item)
  const isNextEpisode = Boolean(item.completed && item.next_season && item.next_episode)
  // A finished episode with another one waiting is at the start of something,
  // not at the end: a full bar there would say the opposite.
  const percent = clampPercent(item.completed ? 100 : item.progress_percent)
  const remainingText = formatRemainingTime(item)
  const hasEpisode = isNextEpisode || item.episode > 0

  return (
    <div className={cn('group relative w-full', removing && 'opacity-50', className)}>
      <Link
        to={progressHref(item)}
        state={{ autoResume: true }}
        className="block rounded-art"
        aria-label={`${title}, ${badgeText}, ${remainingText}`}
      >
        <div className="relative aspect-backdrop w-full overflow-hidden rounded-art bg-muted">
          {image ? (
            <CardImage
              src={tmdbSize(image, 'w780')}
              alt=""
              width={780}
              height={439}
              className="h-full w-full object-cover transition-[filter] duration-200 group-hover:brightness-110"
            />
          ) : (
            <div className="flex h-full w-full items-end bg-accent p-3 text-2xs text-muted-foreground">{t('media.noImage')}</div>
          )}

          <Play
            className="absolute bottom-3.5 left-3 h-7 w-7 fill-white text-white drop-shadow-[0_1px_6px_rgb(0_0_0/0.8)]"
            aria-hidden="true"
          />

          {!isNextEpisode && (
            <div
              className="absolute inset-x-0 bottom-0 h-1 bg-black/60"
              role="progressbar"
              aria-label={t('media.continueWatching.progress', { title })}
              aria-valuenow={Math.round(percent)}
              aria-valuemin={0}
              aria-valuemax={100}
            >
              <div className="h-full bg-primary" style={{ width: `${percent}%` }} />
            </div>
          )}
        </div>

        <div className="pt-2.5">
          <div className="line-clamp-1 font-semibold leading-tight transition-colors group-hover:text-primary">{title}</div>
          <div className="mt-0.5 flex gap-2.5 text-sm text-muted-foreground">
            {hasEpisode && <span className="shrink-0 font-medium tabular-nums text-foreground">{badgeText}</span>}
            <span className={cn('truncate', isNextEpisode && 'text-primary')}>{remainingText}</span>
          </div>
        </div>
      </Link>

      {onRemove && (
        <button
          type="button"
          onClick={() => onRemove(item)}
          disabled={removing}
          aria-label={t('media.continueWatching.removeAria', { title })}
          title={t('media.continueWatching.remove')}
          className="absolute right-0 top-0 z-10 flex h-11 w-11 items-center justify-center text-white transition-opacity disabled:opacity-50 [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:focus-visible:opacity-100 [@media(hover:hover)]:group-focus-within:opacity-100 [@media(hover:hover)]:group-hover:opacity-100"
        >
          <span className="flex h-8 w-8 items-center justify-center rounded-full bg-black/70 transition-colors hover:bg-black">
            <X className="h-4 w-4" aria-hidden="true" />
          </span>
        </button>
      )}
    </div>
  )
}

interface ContinueWatchingRowProps {
  limit?: number
  className?: string
}

/**
 * Self-contained horizontal Continue Watching shelf for HomePage.
 *
 * Gracefully returns `null` while loading, when empty, or if the API errors
 * (e.g. unauthenticated visitor or backend outage) so it never breaks Home.
 */
export default function ContinueWatchingRow({ limit = 12, className }: ContinueWatchingRowProps) {
  const t = useT()
  const [items, setItems] = useState<ProgressItem[]>([])
  const [initialLoaded, setInitialLoaded] = useState(false)
  const [removingKey, setRemovingKey] = useState<string | null>(null)
  const controllerRef = useRef<AbortController | null>(null)
  const requestSeqRef = useRef(0)
  const pendingMutationsRef = useRef(0)

  const invalidateReads = useCallback(() => {
    requestSeqRef.current += 1
    controllerRef.current?.abort()
    controllerRef.current = null
  }, [])

  const refresh = useCallback(
    (background: boolean) => {
      if (background && pendingMutationsRef.current > 0) return
      controllerRef.current?.abort()
      const controller = new AbortController()
      controllerRef.current = controller
      const seq = ++requestSeqRef.current
      getContinueWatching(limit, controller.signal, { background })
        .then((list) => {
          if (controller.signal.aborted || controllerRef.current !== controller || requestSeqRef.current !== seq) {
            return
          }
          setItems(list)
        })
        .catch(() => {
          // Intentionally silent: HomePage must remain usable if tracking fails or user is logged out.
        })
        .finally(() => {
          if (!controller.signal.aborted && controllerRef.current === controller) {
            setInitialLoaded(true)
          }
        })
    },
    [limit],
  )

  useEffect(() => {
    refresh(false)
    return () => controllerRef.current?.abort()
  }, [refresh])

  useRevalidateOnFocus(() => refresh(true), { enabled: initialLoaded && removingKey === null })

  const handleRemove = useCallback(async (target: ProgressItem) => {
    const key = `${target.media_id}:${target.season}:${target.episode}`
    setRemovingKey(key)
    pendingMutationsRef.current += 1
    invalidateReads()
    try {
      await deleteProgress(target.media_id)
      invalidateReads()
      setItems((prev) => prev.filter((row) => row.media_id !== target.media_id))
    } catch (err) {
      console.error('Devam et öğesi kaldırılamadı', err)
    } finally {
      pendingMutationsRef.current = Math.max(0, pendingMutationsRef.current - 1)
      setRemovingKey((current) => (current === key ? null : current))
    }
  }, [invalidateReads])

  if (items.length === 0) return null

  return (
    <Rail
      title={t('media.continueWatching.title')}
      className={className}
      action={
        <Link to="/library" className="inline-flex min-h-11 items-center text-sm font-medium text-foreground/90 transition-colors hover:text-primary">
          {t('media.continueWatching.openLibrary')}
        </Link>
      }
    >
      {items.map((item) => {
        const key = `${item.media_id}:${item.season}:${item.episode}`
        return (
          <RailItem key={key} className={SLOT.still}>
            <ContinueWatchingCard item={item} onRemove={(row) => void handleRemove(row)} removing={removingKey === key} />
          </RailItem>
        )
      })}
    </Rail>
  )
}
