import type { SkipSegment } from '../../../api/media'
import { t } from '../../../i18n/core'

export interface SkipAction {
  label: string
  action: 'seek' | 'next'
  /** Seconds to seek to; only for `action: 'seek'`. */
  target?: number
}

export interface SkipPrefs {
  autoSkipIntro: boolean
  autoSkipRecap: boolean
  autoSkipOutro: boolean
}

export const SKIP_PREFS_KEY = 'gmv_skip_prefs'
export const DEFAULT_SKIP_PREFS: SkipPrefs = { autoSkipIntro: false, autoSkipRecap: false, autoSkipOutro: false }

/** A scene after the credits is worth a "skip credits" seek rather than the next episode. */
const POST_CREDITS_GAP = 8

/** Open-ended segments (`end: null`) run to the end of the video. */
function effectiveEnd(segment: SkipSegment, duration: number): number {
  if (segment.end != null) return segment.end
  return duration > 0 ? duration : Number.POSITIVE_INFINITY
}

export function findActiveSegment(
  segments: readonly SkipSegment[],
  currentTime: number,
  duration: number,
): SkipSegment | null {
  if (!Number.isFinite(currentTime)) return null
  for (const segment of segments) {
    if (currentTime >= segment.start && currentTime < effectiveEnd(segment, duration)) return segment
  }
  return null
}

export function resolveSkipAction(
  segment: SkipSegment,
  allSegments: readonly SkipSegment[],
  duration: number,
  hasNext: boolean,
): SkipAction {
  const end = effectiveEnd(segment, duration)
  switch (segment.type) {
    case 'intro':
      return { label: t('player.skip.intro'), action: 'seek', target: end }
    case 'recap':
      return { label: t('player.skip.recap'), action: 'seek', target: end }
    case 'preview':
      return { label: t('player.skip.preview'), action: 'seek', target: end }
    case 'outro': {
      const post = allSegments.find((s) => s.type === 'post_credits' && s.start > segment.start)
      if (post) return { label: t('player.skip.toPostCredits'), action: 'seek', target: post.start }
      if (segment.end != null && duration > 0 && duration - segment.end >= POST_CREDITS_GAP) {
        return { label: t('player.skip.credits'), action: 'seek', target: segment.end }
      }
      if (hasNext) return { label: t('player.skip.nextEpisode'), action: 'next' }
      return { label: t('player.skip.credits'), action: 'seek', target: end }
    }
    case 'post_credits':
      if (hasNext) return { label: t('player.skip.nextEpisode'), action: 'next' }
      return { label: t('player.skip.postCredits'), action: 'seek', target: end }
  }
}

/** Whether the viewer asked for this segment to be skipped without a click. */
export function shouldAutoSkip(segment: SkipSegment, prefs: SkipPrefs): boolean {
  switch (segment.type) {
    case 'intro':
      return prefs.autoSkipIntro
    case 'recap':
      return prefs.autoSkipRecap
    case 'outro':
      return prefs.autoSkipOutro
    default:
      return false
  }
}

export function readSkipPrefs(): SkipPrefs {
  try {
    const raw = JSON.parse(localStorage.getItem(SKIP_PREFS_KEY) ?? '{}') as Partial<SkipPrefs>
    return {
      autoSkipIntro: raw.autoSkipIntro === true,
      autoSkipRecap: raw.autoSkipRecap === true,
      autoSkipOutro: raw.autoSkipOutro === true,
    }
  } catch {
    return DEFAULT_SKIP_PREFS
  }
}

export function writeSkipPrefs(prefs: SkipPrefs): void {
  try {
    localStorage.setItem(SKIP_PREFS_KEY, JSON.stringify(prefs))
  } catch {
    // Private mode: the choice simply lasts for this session.
  }
}
