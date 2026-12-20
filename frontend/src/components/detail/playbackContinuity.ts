import type { MediaType, StreamSource } from '../../api/media'
import type { ProgressItem } from '../../api/tracking'
import type { FlatEpisode } from './primaryAction'

/** How long a saved provider choice remains eligible for silent auto-resume (14 days). */
export const RESUME_WINDOW_MS = 14 * 24 * 60 * 60 * 1000

export interface PreferredSourceHint {
  provider: string
  quality?: string
  lang?: string
}

const normalize = (value?: string): string => (value ?? '').trim().toLowerCase()

/**
 * Picks the best matching source from a provider-targeted list:
 * 1. Exact `provider` + `quality` + `lang`
 * 2. Exact `provider` + `quality`
 * 3. Exact `provider` + `lang`
 * 4. First source from `provider` (or first returned source if already filtered)
 */
export function pickPreferredSource(
  sources: readonly StreamSource[],
  preferred: PreferredSourceHint,
): StreamSource | null {
  if (sources.length === 0) return null

  const provider = preferred.provider.trim()
  const quality = normalize(preferred.quality)
  const hasLangPref = preferred.lang !== undefined
  const lang = normalize(preferred.lang)

  const byProvider = provider ? sources.filter((s) => s.provider === provider) : []
  const pool = byProvider.length > 0 ? byProvider : sources

  if (quality && hasLangPref) {
    const exact = pool.find((s) => normalize(s.quality) === quality && normalize(s.lang) === lang)
    if (exact) return exact
  }

  if (quality) {
    const byQuality = pool.find((s) => normalize(s.quality) === quality)
    if (byQuality) return byQuality
  }

  if (lang) {
    const byLang = pool.find((s) => normalize(s.lang) === lang)
    if (byLang) return byLang
  }

  return pool[0] ?? null
}

/**
 * Returns true when `item` has a saved `source_provider` and its source/progress
 * timestamp is valid and within the 14-day resume window.
 */
export function isWithinResumeWindow(
  item: ProgressItem | null | undefined,
  nowMs = Date.now(),
): boolean {
  if (!item || !item.source_provider?.trim()) return false
  const rawTimestamp = item.source_updated_at || item.updated_at
  if (!rawTimestamp) return false
  const parsedMs = Date.parse(rawTimestamp)
  if (!Number.isFinite(parsedMs)) return false
  return nowMs - parsedMs <= RESUME_WINDOW_MS
}

export interface ResumeContext {
  type: MediaType
  latest: ProgressItem | null
  progressMap: Map<string, ProgressItem>
  episodes: readonly FlatEpisode[]
  nowMs?: number
}

/**
 * Resolves the saved progress entry whose `source_provider` should be reused
 * for auto-resuming `target`, including carrying a completed episode's provider
 * forward to the immediately following episode.
 */
export function resolveResumeSource(
  target: { season?: number; episode?: number },
  { type, latest, progressMap, episodes, nowMs = Date.now() }: ResumeContext,
): ProgressItem | null {
  if (type === 'movie') {
    const movieProgress = progressMap.get('0:0') ?? latest
    if (!movieProgress || movieProgress.completed) return null
    return isWithinResumeWindow(movieProgress, nowMs) ? movieProgress : null
  }

  if (target.season == null || target.episode == null) return null

  const exact = progressMap.get(`${target.season}:${target.episode}`)
  if (exact && !exact.completed && isWithinResumeWindow(exact, nowMs)) {
    return exact
  }

  if (latest && latest.completed && isWithinResumeWindow(latest, nowMs)) {
    if (latest.next_season === target.season && latest.next_episode === target.episode) {
      return latest
    }
    const latestIdx = episodes.findIndex(
      (ep) => ep.seasonNumber === latest.season && ep.episodeNumber === latest.episode,
    )
    if (latestIdx >= 0 && latestIdx < episodes.length - 1) {
      const next = episodes[latestIdx + 1]
      if (next.seasonNumber === target.season && next.episodeNumber === target.episode) {
        return latest
      }
    }
  }

  return null
}
