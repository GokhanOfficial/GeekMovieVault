import type { CrewMember, Season } from '../../api/media'
import { formatRuntime } from '../../lib/utils'

/** The words and measures of the detail page, kept pure so they can be tested alone. */

/** TMDB's status strings. Anything new is shown as sent rather than hidden. */
const STATUS_TR: Record<string, string> = {
  Released: 'Yayında',
  'Returning Series': 'Devam ediyor',
  Ended: 'Tamamlandı',
  Canceled: 'İptal edildi',
  Cancelled: 'İptal edildi',
  'In Production': 'Yapım aşamasında',
  'Post Production': 'Kurgu aşamasında',
  Planned: 'Planlandı',
  Pilot: 'Pilot bölüm',
  Rumored: 'Söylenti',
}

export function statusLabel(status: string): string {
  return STATUS_TR[status] ?? status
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

/** "1s 12dk kaldı", or '' when the player never learned the length. */
export function remainingLabel(position: number, duration: number): string {
  const minutes = Math.round((duration - position) / 60)
  return minutes > 0 ? `${formatRuntime(minutes)} kaldı` : ''
}

/**
 * "2009-03-08" → "8 Mart 2009". Pinned to UTC: the value is a calendar day, and
 * a local timezone west of Greenwich would print the day before.
 */
export function formatAirDate(value: string): string {
  if (!/^\d{4}-\d{2}-\d{2}/.test(value)) return value
  const date = new Date(`${value.slice(0, 10)}T00:00:00Z`)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat('tr-TR', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' }).format(date)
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
  return `S${season} B${episode}`
}

/** "2. sezon 5. bölüm: Ad", for headings and the player's title bar. */
export function episodeTitle(season: number, episode: number, name?: string): string {
  const place = `${season}. sezon ${episode}. bölüm`
  return name && !isGenericEpisodeName(name) ? `${place}: ${name}` : place
}

/** TMDB's filler for an untranslated episode: printing it beside its number says it twice. */
export function isGenericEpisodeName(name: string): boolean {
  return /^(\d+\.\s*bölüm|bölüm\s*\d+|episode\s*\d+)$/i.test(name.trim())
}

export function seasonLabel(season: Pick<Season, 'season_number'>): string {
  return season.season_number === 0 ? 'Özel bölümler' : `Sezon ${season.season_number}`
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

/** Job titles worth a line in the credit block, in billing order. */
const CREDIT_JOBS: [label: string, jobs: string[]][] = [
  ['Yönetmen', ['Director', 'Series Director', 'Chief Director']],
  ['Yaratıcı', ['Creator']],
  ['Senaryo', ['Screenplay', 'Writer', 'Teleplay', 'Series Composition']],
  ['Özgün eser', ['Novel', 'Book', 'Comic Book', 'Original Story', 'Original Concept', 'Story', 'Characters']],
  ['Yapımcı', ['Producer']],
  ['Yürütücü yapımcı', ['Executive Producer']],
  ['Ortak yürütücü yapımcı', ['Co-Executive Producer']],
  ['Görüntü yönetmeni', ['Director of Photography', 'Cinematography']],
  ['Kurgu', ['Editor']],
  ['Müzik', ['Original Music Composer', 'Music']],
  ['Yapım tasarımı', ['Production Design']],
  ['Karakter tasarımı', ['Character Designer']],
  ['Sanat yönetimi', ['Art Direction', 'Art Designer']],
  ['Kostüm tasarımı', ['Costume Design']],
  ['Ses yönetmeni', ['Sound Director']],
  ['Oyuncu seçimi', ['Casting']],
]

export interface Credit {
  label: string
  names: string[]
}

/** The crew as a poster prints it: a few roles, a few names each. */
export function creditLines(crew: CrewMember[], maxLines = 9, maxNames = 3): Credit[] {
  const lines: Credit[] = []
  for (const [label, jobs] of CREDIT_JOBS) {
    const names = [...new Set(crew.filter((c) => jobs.includes(c.job)).map((c) => c.name))]
    if (names.length > 0) lines.push({ label, names: names.slice(0, maxNames) })
  }
  return lines.slice(0, maxLines)
}

/** TMDB marks animation roles "(voice)"; a Turkish page says it in Turkish. */
export function characterLabel(character: string): string {
  return character.replace(/\(voice\)/gi, '(ses)').replace(/\(uncredited\)/gi, '').trim()
}
