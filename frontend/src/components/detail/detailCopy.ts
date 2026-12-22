import type { CrewMember, Season } from '../../api/media'
import { getLanguage, t } from '../../i18n/core'
import { formatDate } from '../../i18n/format'
import { formatRuntime } from '../../lib/utils'

/** The words and measures of the detail page, kept pure so they can be tested alone. */

/** TMDB's status values. Anything new is shown as sent rather than hidden. */
const STATUS_KEYS = {
  Released: 'released',
  'Returning Series': 'returning',
  Ended: 'ended',
  Canceled: 'canceled',
  Cancelled: 'canceled',
  'In Production': 'inProduction',
  'Post Production': 'postProduction',
  Planned: 'planned',
  Pilot: 'pilot',
  Rumored: 'rumored',
} as const

export function statusLabel(status: string): string {
  if (!Object.prototype.hasOwnProperty.call(STATUS_KEYS, status)) return status
  return t(`detail.productionStatus.${STATUS_KEYS[status as keyof typeof STATUS_KEYS]}`)
}

/** Seconds as "1:02:03" / "23:10". */
export function formatClock(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds))
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
}

/** Time left, or '' when the player never learned the length. */
export function remainingLabel(position: number, duration: number): string {
  const minutes = Math.round((duration - position) / 60)
  return minutes > 0 ? t('detail.remaining', { time: formatRuntime(minutes) }) : ''
}

/**
 * "2009-03-08" → "8 Mart 2009". Pinned to UTC: the value is a calendar day, and
 * a local timezone west of Greenwich would print the day before.
 */
export function formatAirDate(value: string): string {
  if (!/^\d{4}-\d{2}-\d{2}/.test(value)) return value
  const date = new Date(`${value.slice(0, 10)}T00:00:00Z`)
  if (Number.isNaN(date.getTime())) return value
  return formatDate(date, { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' })
}

/** A day that has not come yet. Calendar strings compare correctly as text. */
export function isUpcoming(value: string, now: Date = new Date()): boolean {
  return /^\d{4}-\d{2}-\d{2}$/.test(value) && value > now.toISOString().slice(0, 10)
}

/**
 * The accusative ending a numeral takes when it is read aloud ("B4'ü izle").
 * Vowel harmony follows the last spoken word, so 40 is decided by "kırk".
 */
export function accusative(n: number): string {
  const ones = ['', 'i', 'yi', 'ü', 'ü', 'i', 'yı', 'yi', 'i', 'u']
  const tens = ['', 'u', 'yi', 'u', 'ı', 'yi', 'ı', 'i', 'i', 'ı']
  if (n % 10 !== 0) return `${n}'${ones[n % 10]}`
  if (n % 100 !== 0) return `${n}'${tens[(n % 100) / 10]}`
  if (n === 0) return "0'ı"
  return n % 1000 !== 0 ? `${n}'ü` : `${n}'i`
}

export function episodeCode(season: number, episode: number): string {
  return t('detail.episode.code', { season, episode })
}

/**
 * "Watch S1 B4". Turkish inflects the number after its spoken form; every other
 * language gets the bare number.
 */
export function watchEpisodeLabel(season: number, episode: number): string {
  return t('detail.action.watchEpisode', { season, episode: getLanguage() === 'tr' ? accusative(episode) : episode })
}

/** "2. sezon 5. bölüm: Ad", for headings and the player's title bar. */
export function episodeTitle(season: number, episode: number, name?: string): string {
  return name && !isGenericEpisodeName(name)
    ? t('detail.episode.titleNamed', { season, episode, name })
    : t('detail.episode.title', { season, episode })
}

/** TMDB's filler for an untranslated episode: printing it beside its number says it twice. */
export function isGenericEpisodeName(name: string): boolean {
  return /^(\d+\.\s*bölüm|bölüm\s*\d+|episode\s*\d+)$/i.test(name.trim())
}

export function seasonLabel(season: Pick<Season, 'season_number'>): string {
  return season.season_number === 0 ? t('detail.season.specials') : t('detail.season.label', { season: season.season_number })
}

/** A season's own name, when it has one ("Kitap bir: Su"). */
export function seasonSubtitle(season: Season): string {
  const name = season.name?.trim() ?? ''
  return /^(sezon|season)\s*\d+$|^\d+\.\s*sezon$/i.test(name) ? '' : name
}

/**
 * Poster titles are set to fill their line: a short one is huge, a sentence-long
 * one steps down so it never eats the artwork it sits on.
 */
export function titleSizeClass(title: string): string {
  const n = title.length
  if (n <= 12) return 'text-[clamp(4.5rem,11vw,11rem)]'
  if (n <= 22) return 'text-[clamp(3.75rem,8.5vw,8.5rem)]'
  if (n <= 40) return 'text-[clamp(3rem,6.2vw,6.25rem)]'
  return 'text-[clamp(2.5rem,4.6vw,4.75rem)]'
}

/** TMDB job names worth a line in the credit block, in billing order. */
const CREDIT_JOBS = [
  ['director', ['Director', 'Series Director', 'Chief Director']],
  ['creator', ['Creator']],
  ['screenplay', ['Screenplay', 'Writer', 'Teleplay', 'Series Composition']],
  ['sourceMaterial', ['Novel', 'Book', 'Comic Book', 'Original Story', 'Original Concept', 'Story', 'Characters']],
  ['producer', ['Producer']],
  ['executiveProducer', ['Executive Producer']],
  ['coExecutiveProducer', ['Co-Executive Producer']],
  ['photography', ['Director of Photography', 'Cinematography']],
  ['editor', ['Editor']],
  ['music', ['Original Music Composer', 'Music']],
  ['productionDesign', ['Production Design']],
  ['characterDesign', ['Character Designer']],
  ['artDirection', ['Art Direction', 'Art Designer']],
  ['costumeDesign', ['Costume Design']],
  ['soundDirector', ['Sound Director']],
  ['casting', ['Casting']],
] as const

export interface Credit {
  label: string
  names: string[]
}

/** The crew as a poster prints it: a few roles, a few names each. */
export function creditLines(crew: CrewMember[], maxLines = 9, maxNames = 3): Credit[] {
  const lines: Credit[] = []
  for (const [role, jobs] of CREDIT_JOBS) {
    const wanted: readonly string[] = jobs
    const names = [...new Set(crew.filter((c) => wanted.includes(c.job)).map((c) => c.name))]
    if (names.length > 0) lines.push({ label: t(`detail.credit.${role}`), names: names.slice(0, maxNames) })
  }
  return lines.slice(0, maxLines)
}

/** TMDB marks animation roles "(voice)"; the page says it in the UI language. */
export function characterLabel(character: string): string {
  return character.replace(/\(voice\)/gi, () => `(${t('detail.voice')})`).replace(/\(uncredited\)/gi, '').trim()
}
