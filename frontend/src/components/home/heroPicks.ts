import type { HomeData, HomeHero, MediaItem } from '../../api/media'
import { foldName, isReadableTitle } from './text'

const MAX_PICKS = 5
const MIN_VOTE = 7

/**
 * The payload has an average but no vote count, and TMDB lets one enthusiast
 * score a film 9.0. Votes come in half points, so an average that is exactly a
 * fraction of a handful of votes most likely *is* a handful of votes.
 */
function looksThinlyVoted(vote: number, recent: boolean): boolean {
  // Nothing holds above 8.6 in its first year once the crowd has arrived.
  if (recent && vote > 8.6) return true
  for (let count = 1; count <= 10; count += 1) {
    const halves = vote * 2 * count
    if (Math.abs(halves - Math.round(halves)) <= 0.001 * count + 1e-9) return true
  }
  return false
}

function canLead(item: MediaItem): boolean {
  return Boolean(item.backdrop && item.overview) && isReadableTitle(item.title)
}

function score(item: MediaItem, position: number, thisYear: number): number {
  const recent = Number(item.year) >= thisYear - 1
  const thin = looksThinlyVoted(item.vote_average, recent)
  // Shelves are ordered by popularity, the only proxy for "people know it".
  return item.vote_average + (recent ? 0.5 : 0) - position * 0.12 - (thin ? 2 : 0)
}

/**
 * What the room opens with: the server's hero when its title is readable here,
 * then the best title of each shelf. One per shelf, so five picks are five
 * different moods and not one franchise.
 */
export function pickHeroes(data: HomeData, thisYear = new Date().getFullYear()): HomeHero[] {
  const picks: HomeHero[] = []
  const seen = new Set<string>()
  const add = (hero: HomeHero) => {
    seen.add(hero.item.id)
    seen.add(foldName(hero.item.title))
    picks.push(hero)
  }

  if (data.hero && isReadableTitle(data.hero.item.title)) add(data.hero)

  const best: Array<{ item: MediaItem; score: number }> = []
  for (const shelf of data.shelves ?? []) {
    const ranked = (shelf.items ?? [])
      .map((item, position) => ({ item, score: score(item, position, thisYear) }))
      .filter(
        ({ item }) =>
          canLead(item) &&
          item.vote_average >= MIN_VOTE &&
          !seen.has(item.id) &&
          !seen.has(foldName(item.title)),
      )
      .sort((a, b) => b.score - a.score)
    if (ranked.length === 0) continue
    seen.add(ranked[0].item.id)
    seen.add(foldName(ranked[0].item.title))
    best.push(ranked[0])
  }

  best.sort((a, b) => b.score - a.score)
  for (const { item } of best) {
    if (picks.length >= MAX_PICKS) break
    picks.push({ item, backdrop: item.backdrop })
  }

  // Nothing readable to show instead: an untranslated hero beats an empty room.
  if (picks.length === 0 && data.hero) picks.push(data.hero)
  return picks
}
