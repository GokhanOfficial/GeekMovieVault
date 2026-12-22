import type { NextUp, ProgressItem } from '../../api/tracking'
import type { MediaType } from '../../api/media'
import { t } from '../../i18n/core'
import { episodeCode, formatAirDate, formatClock, isUpcoming, remainingLabel, watchEpisodeLabel } from './detailCopy'

export interface FlatEpisode {
  seasonNumber: number
  episodeNumber: number
  name: string
  still: string
  /** `YYYY-MM-DD`, '' when unknown. */
  airDate?: string
}

export interface PrimaryAction {
  label: string
  /** Absent for a film. */
  season?: number
  episode?: number
  /** Present while something is half-watched. */
  progress?: { percent: number; remaining: string }
  /** Nothing to play yet: the label is information, not a button. */
  disabled?: boolean
}

interface Input {
  type: MediaType
  episodes: FlatEpisode[]
  latest: ProgressItem | null
  progressMap: Map<string, ProgressItem>
  /** The episode the link named, if any: it outranks whatever was watched last. */
  wanted?: { season: number; episode: number }
  /** The backend's verdict on what to watch next. Absent or null: decide from progress alone. */
  nextUp?: NextUp | null
}

const isOpen = (item: ProgressItem): boolean => !item.completed && item.position_seconds > 5

function progressOf(item: ProgressItem) {
  return {
    percent: Math.min(100, Math.max(1, Math.round(item.progress_percent))),
    remaining: remainingLabel(item.position_seconds, item.duration_seconds),
  }
}

/** What the one amber button does next, and what it says. */
export function primaryAction({ type, episodes, latest, progressMap, wanted, nextUp }: Input): PrimaryAction {
  if (type === 'movie') {
    if (latest && isOpen(latest)) return { label: t('detail.action.resumeAt', { time: formatClock(latest.position_seconds) }), progress: progressOf(latest) }
    return { label: latest?.completed ? t('detail.action.rewatch') : t('detail.action.watch') }
  }

  const find = (season: number, episode: number) =>
    episodes.findIndex((ep) => ep.seasonNumber === season && ep.episodeNumber === episode)

  const open = (season: number, episode: number): PrimaryAction => {
    const item = progressMap.get(`${season}:${episode}`)
    if (item && isOpen(item)) {
      return {
        label: t('detail.action.resumeEpisodeAt', {
          code: episodeCode(season, episode),
          time: formatClock(item.position_seconds),
        }),
        season,
        episode,
        progress: progressOf(item),
      }
    }
    return { label: watchEpisodeLabel(season, episode), season, episode }
  }

  if (wanted && find(wanted.season, wanted.episode) >= 0) return open(wanted.season, wanted.episode)

  // A verdict that names an episode this page does not list (stale catalogue) would
  // open an empty sources sheet: decide locally instead.
  const namesAnEpisode = nextUp?.reason === 'resume' || nextUp?.reason === 'next' || nextUp?.reason === 'start'
  if (nextUp && (!namesAnEpisode || find(nextUp.season, nextUp.episode) >= 0)) {
    switch (nextUp.reason) {
      case 'resume': {
        const resumed = open(nextUp.season, nextUp.episode)
        // Half-watched on another device: no local position to quote.
        return resumed.progress
          ? resumed
          : {
              label: t('detail.action.resumeEpisode', { code: episodeCode(nextUp.season, nextUp.episode) }),
              season: nextUp.season,
              episode: nextUp.episode,
            }
      }
      case 'next':
      case 'start':
        return open(nextUp.season, nextUp.episode)
      case 'upcoming':
        return {
          label: nextUp.air_date
            ? t('detail.action.newEpisodeOn', { date: formatAirDate(nextUp.air_date) })
            : t('detail.action.newEpisodeSoon'),
          disabled: true,
        }
      case 'completed': {
        // Specials never open a series, and an unaired episode has nothing to play.
        const first =
          episodes.find((ep) => ep.seasonNumber > 0 && ep.airDate && !isUpcoming(ep.airDate)) ??
          episodes.find((ep) => ep.seasonNumber > 0) ??
          episodes[0]
        return first
          ? { label: t('detail.action.completedRestart'), season: first.seasonNumber, episode: first.episodeNumber }
          : { label: t('detail.action.completed'), disabled: true }
      }
    }
  }

  if (latest) {
    // Started but too early to have a resume point: still the episode being
    // watched, not a reason to send the viewer back to the pilot.
    if (!latest.completed && find(latest.season, latest.episode) >= 0) return open(latest.season, latest.episode)
    if (latest.completed) {
      if (latest.next_season != null && latest.next_episode != null) return open(latest.next_season, latest.next_episode)
      const idx = find(latest.season, latest.episode)
      if (idx >= 0 && idx < episodes.length - 1) {
        return open(episodes[idx + 1].seasonNumber, episodes[idx + 1].episodeNumber)
      }
    }
  }

  // Specials are listed first by number but are never where a series begins.
  const first = episodes.find((ep) => ep.seasonNumber > 0) ?? episodes[0]
  return first ? open(first.seasonNumber, first.episodeNumber) : { label: t('detail.action.watch') }
}
