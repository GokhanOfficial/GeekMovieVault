import { forwardRef, useEffect, useRef, useState } from 'react'
import { Check, MoreHorizontal, Play } from 'lucide-react'
import type { Episode } from '../../api/media'
import type { ProgressItem } from '../../api/tracking'
import { tmdbSize } from '../../lib/image'
import { cn, formatRuntime } from '../../lib/utils'
import { episodeCode, formatAirDate, isGenericEpisodeName, isUpcoming } from './detailCopy'
import { useT } from '../../i18n'
import CardImage from '../media/CardImage'

interface EpisodeRowProps {
  episode: Episode
  seasonNumber: number
  /** Still above the text instead of beside it, once there is room. */
  stacked: boolean
  playing: boolean
  /** The episode the link pointed at. */
  wanted: boolean
  progress?: ProgressItem
  /** Counted as watched: the server's list, not only this episode's own playback record. */
  watched: boolean
  /** Without these the check is only a badge (signed out, or the list has not loaded). */
  onToggleWatched?: () => void
  onWatchedThrough?: () => void
  onOpen: () => void
}

/** The "⋯" menu: what the check alone cannot say. */
function RowMenu({ label, onThrough }: { label: string; onThrough: () => void }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const buttonRef = useRef<HTMLButtonElement>(null)
  const itemRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    if (!open) return
    itemRef.current?.focus()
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

  return (
    <div ref={rootRef} className="relative z-10 shrink-0">
      <button
        ref={buttonRef}
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={t('detail.row.menu', { label })}
        onClick={() => setOpen((value) => !value)}
        className="-mr-1.5 -mt-1.5 flex h-9 w-9 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-foreground/10 hover:text-foreground aria-expanded:bg-foreground/10 aria-expanded:opacity-100 focus-visible:opacity-100 md:opacity-0 md:group-focus-within:opacity-100 md:group-hover:opacity-100 [@media(hover:none)]:opacity-100"
      >
        <MoreHorizontal className="h-5 w-5" aria-hidden="true" />
      </button>
      {open && (
        <div
          role="menu"
          aria-label={t('detail.row.menuList', { label })}
          className="absolute right-0 top-full z-20 mt-1 w-max animate-fade-in rounded-lg bg-popover p-1 shadow-panel"
        >
          <button
            ref={itemRef}
            type="button"
            role="menuitem"
            onClick={() => {
              setOpen(false)
              buttonRef.current?.focus()
              onThrough()
            }}
            className="flex min-h-11 w-full items-center rounded-md px-3 text-left text-sm font-medium transition-colors hover:bg-foreground/10 focus-visible:bg-foreground/10"
          >
            {t('detail.row.watchedThrough')}
          </button>
        </div>
      )}
    </div>
  )
}

/**
 * One episode, one action. The button is a sibling laid over the row rather than
 * a wrapper around it, so the heading and overview stay ordinary readable text.
 */
const EpisodeRow = forwardRef<HTMLLIElement, EpisodeRowProps>(function EpisodeRow(
  { episode, seasonNumber, stacked, playing, wanted, progress, watched, onToggleWatched, onWatchedThrough, onOpen },
  ref,
) {
  const t = useT()
  const percent = progress ? Math.min(100, Math.max(0, Math.round(progress.progress_percent))) : 0
  // TMDB names repeat or are empty, so the code is what says which episode this is.
  const code = episodeCode(seasonNumber, episode.episode_number)
  const label = episode.name ? t('detail.episode.codeNamed', { code, name: episode.name }) : code
  const started = !watched && !progress?.completed && percent > 0
  const generic = isGenericEpisodeName(episode.name)
  const upcoming = isUpcoming(episode.air_date)
  // The server only marks aired episodes, so only those get a control.
  const markable =
    onToggleWatched != null && /^\d{4}-\d{2}-\d{2}$/.test(episode.air_date) && !upcoming
  const runtime = formatRuntime(episode.runtime)

  return (
    <li
      ref={ref}
      className={cn(
        'group relative -mx-3 flex scroll-mt-28 gap-4 rounded-lg p-3 transition-colors hover:bg-foreground/[0.06] md:gap-5',
        stacked && 'sm:mx-0 sm:flex-col sm:gap-2.5 sm:p-0 md:gap-2.5 sm:hover:bg-transparent',
        (playing || wanted) && 'bg-foreground/[0.07]',
        (playing || wanted) && stacked && 'sm:bg-transparent',
      )}
    >
      <div
        className={cn(
          'relative aspect-video w-32 shrink-0 self-start overflow-hidden rounded-art bg-foreground/[0.07] sm:w-44',
          stacked && 'sm:w-full',
          (playing || wanted) && 'outline outline-2 outline-offset-2 outline-primary',
        )}
      >
        {episode.still ? (
          <CardImage
            src={episode.still}
            srcSet={`${tmdbSize(episode.still, 'w300')} 300w, ${tmdbSize(episode.still, 'w780')} 780w`}
            sizes={stacked ? '18rem' : '11rem'}
            alt=""
            width={176}
            height={99}
            className={cn('h-full w-full object-cover', (watched || upcoming) && 'brightness-50')}
          />
        ) : (
          <span
            aria-hidden="true"
            className="flex h-full items-end p-2.5 font-display text-5xl font-bold leading-[0.8] text-foreground/25"
          >
            {episode.episode_number}
          </span>
        )}

        <span
          aria-hidden="true"
          className="absolute inset-0 flex items-center justify-center text-white opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100"
        >
          <span className="flex h-10 w-10 items-center justify-center rounded-full bg-black/60">
            <Play className="h-4 w-4 translate-x-px fill-current" />
          </span>
        </span>
        {markable ? (
          <button
            type="button"
            aria-pressed={watched}
            aria-label={t('detail.row.watchedToggle', { label })}
            onClick={onToggleWatched}
            className={cn(
              'absolute right-1.5 top-1.5 z-10 flex h-6 w-6 items-center justify-center rounded-full transition-opacity after:absolute after:-inset-2.5 after:content-[""]',
              watched
                ? 'bg-primary text-primary-foreground'
                : 'bg-black/60 text-white/80 ring-1 ring-white/40 hover:text-white md:opacity-0 md:group-focus-within:opacity-100 md:group-hover:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100',
            )}
          >
            <Check className="h-3.5 w-3.5" strokeWidth={3} aria-hidden="true" />
          </button>
        ) : (
          watched && (
            <span className="pointer-events-none absolute right-1.5 top-1.5 flex h-6 w-6 items-center justify-center rounded-full bg-primary text-primary-foreground">
              <Check className="h-3.5 w-3.5" strokeWidth={3} aria-hidden="true" />
            </span>
          )
        )}
        {started && (
          <div
            className="pointer-events-none absolute inset-x-0 bottom-0 h-1 bg-black/60"
            role="progressbar"
            aria-valuenow={percent}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-label={t('detail.row.progress', { name: episode.name })}
          >
            <div className="h-full bg-primary" style={{ width: `${percent}%` }} />
          </div>
        )}
      </div>

      <div className="min-w-0 flex-1">
        <div className="flex items-start justify-between gap-2">
          <h3 className="font-semibold leading-snug">
            <span className="sr-only">
              {t('detail.row.position', { season: seasonNumber, episode: episode.episode_number })}{' '}
            </span>
            {!generic && (
              <span className="mr-2 font-display text-xl font-bold leading-none text-foreground/60" aria-hidden="true">
                {episode.episode_number}
              </span>
            )}
            <span>{episode.name}</span>
          </h3>
          {/* The specials are not part of the run, so nothing is "up to" one. */}
          {markable && seasonNumber > 0 && onWatchedThrough && <RowMenu label={label} onThrough={onWatchedThrough} />}
        </div>
        <p className="mt-0.5 flex flex-wrap gap-x-4 text-sm text-muted-foreground">
          {playing && <span className="font-semibold text-primary">{t('detail.row.playing')}</span>}
          {watched && !playing && <span>{t('detail.row.watched')}</span>}
          {episode.air_date && (
            <span>
              {upcoming
                ? t('detail.row.upcoming', { date: formatAirDate(episode.air_date) })
                : formatAirDate(episode.air_date)}
            </span>
          )}
          {runtime && <span>{runtime}</span>}
        </p>
        {episode.overview && (
          <p className="mt-1.5 line-clamp-2 max-w-[62ch] text-sm text-foreground/75">{episode.overview}</p>
        )}
      </div>

      <button
        type="button"
        onClick={onOpen}
        aria-label={t('detail.row.play', { label })}
        className="absolute inset-0 rounded-lg"
      />
    </li>
  )
})

export default EpisodeRow
