import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { Season } from '../../api/media'
import type { ProgressItem, WatchedRequest } from '../../api/tracking'
import { cn } from '../../lib/utils'
import EpisodeRow from './EpisodeRow'
import { isUpcoming, seasonLabel, seasonSubtitle } from './detailCopy'
import { watchKey } from './watchedState'
import { useT } from '../../i18n'

/** Past this a season is split into ranges; a thousand rows is not a list, it is a wait. */
const RANGE_SIZE = 50
const SPLIT_ABOVE = 60

interface EpisodeBrowserProps {
  seasons: Season[]
  selectedSeason: number
  onSelectSeason: (index: number) => void
  progressMap: Map<string, ProgressItem>
  /** `season:episode` of everything counted as watched. */
  watchedKeys: Set<string>
  /** Absent when marking is unavailable (signed out, or the watched list has not loaded). */
  onMark?: (request: WatchedRequest) => void
  playing?: { season: number; episode: number }
  wanted?: { season: number; episode: number }
  /** Where the viewer left off, so a long season opens on the right range. */
  current?: { season: number; episode: number }
  onOpen: (season: number, episode: number) => void
}

export default function EpisodeBrowser({
  seasons,
  selectedSeason,
  onSelectSeason,
  progressMap,
  watchedKeys,
  onMark,
  playing,
  wanted,
  current,
  onOpen,
}: EpisodeBrowserProps) {
  const t = useT()
  const season = seasons[selectedSeason]
  const switcherRef = useRef<HTMLDivElement>(null)
  const [rangeChoice, setRangeChoice] = useState<{ season: number; index: number } | null>(null)

  const episodes = useMemo(() => season?.episodes ?? [], [season])
  const ranges = useMemo(() => {
    if (episodes.length <= SPLIT_ABOVE) return []
    const result: { from: number; to: number; label: string }[] = []
    for (let i = 0; i < episodes.length; i += RANGE_SIZE) {
      const end = Math.min(i + RANGE_SIZE, episodes.length)
      result.push({
        from: i,
        to: end,
        label: `${episodes[i].episode_number}–${episodes[end - 1].episode_number}`,
      })
    }
    return result
  }, [episodes])

  const seasonNumber = season?.season_number ?? 0
  const defaultRange = useMemo(() => {
    const focus = [playing, wanted, current].find((target) => target?.season === seasonNumber)
    const at = focus ? episodes.findIndex((ep) => ep.episode_number === focus.episode) : -1
    return at >= 0 ? Math.floor(at / RANGE_SIZE) : 0
  }, [current, episodes, playing, seasonNumber, wanted])
  const rangeIndex = rangeChoice?.season === seasonNumber ? rangeChoice.index : defaultRange
  const range = ranges[rangeIndex]
  const visible = range ? episodes.slice(range.from, range.to) : episodes

  // Keeps the chosen season in view inside the switcher without moving the page.
  useEffect(() => {
    const rail = switcherRef.current
    const active = rail?.querySelector<HTMLElement>('[aria-pressed="true"]')
    if (!rail || !active) return
    rail.scrollTo?.({ left: active.offsetLeft - rail.clientWidth / 2 + active.clientWidth / 2 })
  }, [selectedSeason])

  const wantedKey = wanted ? `${wanted.season}:${wanted.episode}` : ''
  const shownRef = useRef('')
  // A ref callback rather than an effect: it fires whenever the row actually mounts
  // (late season switch, range change, a slow first render), so no timing can miss it.
  const wantedRow = useCallback(
    (node: HTMLLIElement | null) => {
      // Once per link: coming back to the season later must not yank the page.
      if (!node || wantedKey === '' || shownRef.current === wantedKey) return
      shownRef.current = wantedKey
      node.scrollIntoView?.({ block: 'center', behavior: 'instant' })
    },
    [wantedKey],
  )

  if (!season) return null

  // Without overviews a row is mostly empty width, so the stills become the list.
  const stacked = episodes.filter((ep) => ep.overview).length * 2 < episodes.length
  const year = episodes.find((ep) => ep.air_date)?.air_date.slice(0, 4)
  const subtitle = seasonSubtitle(season)
  // Same rule the server applies: a real season, a known date, already aired.
  const aired = seasonNumber > 0 ? episodes.filter((ep) => ep.episode_number > 0 && /^\d{4}-\d{2}-\d{2}$/.test(ep.air_date) && !isUpcoming(ep.air_date)) : []
  const watchedAired = aired.filter((ep) => watchedKeys.has(watchKey(seasonNumber, ep.episode_number))).length

  return (
    <section aria-labelledby="episodes-title" className="gutter scroll-mt-28">
      <div className="mb-5 flex flex-wrap items-end gap-x-5 gap-y-1">
        <h2 id="episodes-title" className="section-title">
          {t('detail.episodes.heading')}
        </h2>
        <p className="text-muted-foreground">
          {[subtitle, t('detail.episodes.count', { count: episodes.length }), year].filter(Boolean).join(', ')}
        </p>
      </div>

      {seasons.length > 1 && (
        <div
          ref={switcherRef}
          role="group"
          aria-label={t('detail.episodes.seasons')}
          className="no-scrollbar relative -mx-[var(--gutter)] mb-6 flex gap-2 overflow-x-auto overscroll-x-contain px-[var(--gutter)] py-1"
        >
          {seasons.map((s, index) => (
            <button
              key={s.season_number}
              type="button"
              onClick={() => onSelectSeason(index)}
              aria-pressed={selectedSeason === index}
              className="chip min-h-11 shrink-0 whitespace-nowrap"
            >
              {seasonLabel(s)}
            </button>
          ))}
        </div>
      )}

      {onMark && aired.length > 0 && (
        <div role="group" aria-label={
          seasonNumber === 0
            ? t('detail.episodes.specialsActions')
            : t('detail.episodes.seasonActions', { season: seasonNumber })
        } className="-ml-3 mb-4 flex flex-wrap gap-1">
          <button
            type="button"
            disabled={watchedAired === aired.length}
            onClick={() => onMark({ action: 'mark', scope: 'season', season: seasonNumber })}
            className="min-h-11 rounded-md px-3 text-sm text-muted-foreground transition-colors hover:text-foreground disabled:opacity-40 disabled:hover:text-muted-foreground"
          >
            {t('detail.episodes.markSeason')}
          </button>
          <button
            type="button"
            disabled={watchedAired === 0}
            onClick={() => onMark({ action: 'unmark', scope: 'season', season: seasonNumber })}
            className="min-h-11 rounded-md px-3 text-sm text-muted-foreground transition-colors hover:text-foreground disabled:opacity-40 disabled:hover:text-muted-foreground"
          >
            {t('detail.episodes.unmarkSeason')}
          </button>
        </div>
      )}

      {ranges.length > 0 && (
        <div role="group" aria-label={t('detail.episodes.ranges')} className="-ml-3 mb-6 flex flex-wrap gap-1">
          {ranges.map((r, index) => (
            <button
              key={r.from}
              type="button"
              aria-pressed={rangeIndex === index}
              onClick={() => setRangeChoice({ season: seasonNumber, index })}
              className={cn(
                'min-h-11 rounded-md px-3 text-sm transition-colors',
                rangeIndex === index
                  ? 'font-semibold text-foreground underline decoration-primary decoration-2 underline-offset-8'
                  : 'text-muted-foreground hover:text-foreground',
              )}
            >
              {r.label}
            </button>
          ))}
        </div>
      )}

      {episodes.length === 0 ? (
        <p className="text-muted-foreground">{t('detail.episodes.empty')}</p>
      ) : (
        <ol
          className={cn(
            'grid',
            stacked
              ? 'gap-x-5 gap-y-1 sm:grid-cols-[repeat(auto-fill,minmax(14rem,1fr))] sm:gap-y-7'
              : 'gap-x-12 gap-y-1 xl:grid-cols-2',
          )}
          aria-label={
            seasonNumber === 0
              ? t('detail.episodes.specialsList')
              : t('detail.episodes.seasonList', { season: seasonNumber })
          }>
          {visible.map((ep) => {
            const isWanted = wanted?.season === seasonNumber && wanted.episode === ep.episode_number
            const isWatched = watchedKeys.has(watchKey(seasonNumber, ep.episode_number))
            return (
              <EpisodeRow
                key={ep.episode_number}
                ref={isWanted ? wantedRow : undefined}
                episode={ep}
                stacked={stacked}
                seasonNumber={seasonNumber}
                playing={playing?.season === seasonNumber && playing.episode === ep.episode_number}
                wanted={isWanted}
                progress={progressMap.get(`${seasonNumber}:${ep.episode_number}`)}
                watched={isWatched}
                onToggleWatched={
                  onMark
                    ? () =>
                        onMark({
                          action: isWatched ? 'unmark' : 'mark',
                          scope: 'episode',
                          season: seasonNumber,
                          episode: ep.episode_number,
                        })
                    : undefined
                }
                onWatchedThrough={
                  onMark
                    ? () => onMark({ action: 'mark', scope: 'through', season: seasonNumber, episode: ep.episode_number })
                    : undefined
                }
                onOpen={() => onOpen(seasonNumber, ep.episode_number)}
              />
            )
          })}
        </ol>
      )}
    </section>
  )
}
