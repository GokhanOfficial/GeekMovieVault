import type { Season } from '../../api/media'
import type { MediaTrackingStatus, ProgressItem, WatchedEpisode, WatchedRequest } from '../../api/tracking'
import { isUpcoming } from './detailCopy'

export interface EpisodeRef {
  season: number
  episode: number
}

export const watchKey = (season: number, episode: number): string => `${season}:${episode}`

function airedWhere(seasons: Season[], now: Date, wanted: (season: number) => boolean): EpisodeRef[] {
  const aired: EpisodeRef[] = []
  for (const s of seasons) {
    if (!wanted(s.season_number)) continue
    for (const ep of s.episodes ?? []) {
      if (ep.episode_number <= 0 || !/^\d{4}-\d{2}-\d{2}$/.test(ep.air_date) || isUpcoming(ep.air_date, now)) continue
      aired.push({ season: s.season_number, episode: ep.episode_number })
    }
  }
  return aired
}

/**
 * The run of the series: real seasons (not specials), a known air date, and not
 * in the future. Mirrors the server's own filter so the optimistic guess matches
 * the answer that replaces it.
 */
export function airedEpisodes(seasons: Season[], now: Date = new Date()): EpisodeRef[] {
  return airedWhere(seasons, now, (season) => season > 0)
}

/** The specials that can be marked. They are never part of the run. */
export function airedSpecials(seasons: Season[], now: Date = new Date()): EpisodeRef[] {
  return airedWhere(seasons, now, (season) => season === 0)
}

const before = (a: EpisodeRef, b: EpisodeRef) => a.season < b.season || (a.season === b.season && a.episode <= b.episode)

/** The aired episodes a request touches. */
export function expandScope(aired: EpisodeRef[], req: WatchedRequest): EpisodeRef[] {
  switch (req.scope) {
    case 'show':
      return aired
    case 'season':
      return aired.filter((k) => k.season === req.season)
    case 'episode':
      return aired.filter((k) => k.season === req.season && k.episode === req.episode)
    case 'through':
      return aired.filter((k) => before(k, { season: req.season ?? 0, episode: req.episode ?? 0 }))
  }
}

/** What the list looks like once `keys` are marked or unmarked. */
export function applyWatch(
  list: WatchedEpisode[],
  keys: EpisodeRef[],
  action: WatchedRequest['action'],
  now: string = new Date().toISOString(),
): WatchedEpisode[] {
  const touched = new Set(keys.map((k) => watchKey(k.season, k.episode)))
  if (action === 'unmark') return list.filter((w) => !touched.has(watchKey(w.season, w.episode)))
  const have = new Set(list.map((w) => watchKey(w.season, w.episode)))
  const added = keys.filter((k) => !have.has(watchKey(k.season, k.episode)))
  return [...list, ...added.map((k) => ({ season: k.season, episode: k.episode, watched_at: now }))]
}

/** Puts `keys` back the way `snapshot` had them, leaving every other episode as it is now. */
export function restoreKeys(current: WatchedEpisode[], snapshot: WatchedEpisode[], keys: EpisodeRef[]): WatchedEpisode[] {
  const touched = new Set(keys.map((k) => watchKey(k.season, k.episode)))
  const kept = current.filter((w) => !touched.has(watchKey(w.season, w.episode)))
  return [...kept, ...snapshot.filter((w) => touched.has(watchKey(w.season, w.episode)))]
}

/**
 * Local playback records for `keys`, with `completed` forced off: an unmark also
 * resets it on the server, and the checkmark is the union of both lists.
 */
export function clearCompleted(progress: ProgressItem[], keys: EpisodeRef[]): ProgressItem[] {
  const touched = new Set(keys.map((k) => watchKey(k.season, k.episode)))
  return progress.map((p) => (p.completed && touched.has(watchKey(p.season, p.episode)) ? { ...p, completed: false } : p))
}

/** Turns `completed` back on for `keys`: the undo of `clearCompleted` for the episodes it cleared. */
export function reinstateCompleted(progress: ProgressItem[], keys: EpisodeRef[]): ProgressItem[] {
  const touched = new Set(keys.map((k) => watchKey(k.season, k.episode)))
  return progress.map((p) => (!p.completed && touched.has(watchKey(p.season, p.episode)) ? { ...p, completed: true } : p))
}

/** What counts as watched: the server's list together with finished local playback. */
export function watchedKeySet(tracking: Pick<MediaTrackingStatus, 'watched_episodes' | 'progress'> | null): Set<string> {
  const set = new Set<string>()
  if (!tracking) return set
  for (const w of tracking.watched_episodes ?? []) set.add(watchKey(w.season, w.episode))
  for (const p of tracking.progress) {
    if (p.completed) set.add(watchKey(p.season, p.episode))
  }
  return set
}
