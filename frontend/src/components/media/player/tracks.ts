import type { SubtitleTrack } from '../../../api/media'

export interface AudioTrackItem {
  id: number
  name: string
}

export interface HlsSubtitleItem {
  id: number
  name: string
  /** The track's language tag and label as the stream declares them. */
  lang?: string
  label?: string
}

export const LANGUAGE_LABELS: Record<string, string> = {
  tr: 'Türkçe',
  tur: 'Türkçe',
  en: 'İngilizce',
  eng: 'İngilizce',
  de: 'Almanca',
  deu: 'Almanca',
  ger: 'Almanca',
  fr: 'Fransızca',
  fra: 'Fransızca',
  fre: 'Fransızca',
  es: 'İspanyolca',
  spa: 'İspanyolca',
  ja: 'Japonca',
  jpn: 'Japonca',
  ko: 'Korece',
  kor: 'Korece',
  ru: 'Rusça',
  rus: 'Rusça',
  it: 'İtalyanca',
  ita: 'İtalyanca',
  ar: 'Arapça',
  ara: 'Arapça',
  pt: 'Portekizce',
  por: 'Portekizce',
  und: 'Bilinmeyen',
}

export function languageName(lang?: string): string {
  const raw = (lang ?? '').trim().toLowerCase()
  return LANGUAGE_LABELS[raw] ?? (raw ? raw.toUpperCase() : '')
}

export function formatTrackLabel(
  track: { name?: string; lang?: string },
  idx: number,
  fallbackPrefix: string,
): string {
  const mappedLang = languageName(track.lang)
  const rawName = (track.name ?? '').trim()
  if (rawName && mappedLang && !rawName.toLowerCase().includes(mappedLang.toLowerCase())) {
    return `${rawName} (${mappedLang})`
  }
  return rawName || mappedLang || `${fallbackPrefix} ${idx + 1}`
}

export interface SubtitleChoice {
  /** '' is "off", `hls:<n>` is a track inside the stream, anything else an addon track id. */
  key: string
  label: string
  /** Where it comes from, when the label says more than that. */
  detail?: string
}

export interface SubtitleGroup {
  id: string
  name: string
  choices: SubtitleChoice[]
}

/**
 * Addon labels read "Türkçe · [OpenSubtitles] · Official · Film.2026.1080p.WEB".
 * The language is the group's name already; the release is what tells two rows
 * apart (it has to match the cut being watched), so it leads and the rest
 * becomes the second line.
 */
function describe(label: string, language: string): Pick<SubtitleChoice, 'label' | 'detail'> {
  const parts = label
    .split(' · ')
    .map((part) => part.trim().replace(/^\[(.+)\]$/, '$1'))
    .filter(Boolean)
  const fold = (value: string) => value.toLocaleLowerCase('tr')
  if (parts.length > 1 && fold(parts[0]) === fold(language)) parts.shift()
  const main = parts.pop() ?? label
  return parts.length > 0 ? { label: main, detail: parts.join(', ') } : { label: main }
}

/**
 * One group per language: Turkish, English, then the rest by name. Inside a
 * group the film's own tracks come first (they are timed to this exact cut),
 * then the addons' in the server's order.
 */
export function groupSubtitles(embedded: HlsSubtitleItem[], external: SubtitleTrack[]): SubtitleGroup[] {
  const byLanguage = new Map<string, SubtitleGroup>()
  const groupFor = (name: string) => {
    let group = byLanguage.get(name)
    if (!group) {
      group = { id: name, name, choices: [] }
      byLanguage.set(name, group)
    }
    return group
  }

  for (const track of embedded) {
    const code = (track.lang ?? '').trim().toLowerCase()
    // An unmapped code ("st") reads worse than the stream's own label ("Sesotho").
    const name = LANGUAGE_LABELS[code] ?? (track.label?.trim() || languageName(code) || 'Diğer')
    const label = track.label?.trim()
    groupFor(name).choices.push({
      key: `hls:${track.id}`,
      label: 'Filmin kendi altyazısı',
      detail: label && label.toLocaleLowerCase('tr') !== name.toLocaleLowerCase('tr') ? label : undefined,
    })
  }
  for (const track of external) {
    const name = languageName(track.lang || track.srclang) || 'Diğer'
    groupFor(name).choices.push({ key: track.id, ...describe(track.label, name) })
  }

  const rank = (name: string) => (name === 'Türkçe' ? 0 : name === 'İngilizce' ? 1 : 2)
  return [...byLanguage.values()].sort((a, b) => rank(a.name) - rank(b.name) || a.name.localeCompare(b.name, 'tr'))
}

export type SubtitleSize = 'small' | 'medium' | 'large' | 'huge'
export type SubtitleBackground = 'shadow' | 'box'
export interface SubtitleLook {
  size: SubtitleSize
  background: SubtitleBackground
}

export const SUBTITLE_SIZES: Array<{ key: SubtitleSize; label: string }> = [
  { key: 'small', label: 'Küçük' },
  { key: 'medium', label: 'Orta' },
  { key: 'large', label: 'Büyük' },
  { key: 'huge', label: 'Çok büyük' },
]

const LOOK_KEY = 'movie-archive:subtitle-look'
const DEFAULT_LOOK: SubtitleLook = { size: 'medium', background: 'shadow' }

export function readSubtitleLook(): SubtitleLook {
  try {
    const raw = JSON.parse(localStorage.getItem(LOOK_KEY) ?? '{}') as Partial<SubtitleLook>
    return {
      size: SUBTITLE_SIZES.some((entry) => entry.key === raw.size) ? raw.size! : DEFAULT_LOOK.size,
      background: raw.background === 'box' ? 'box' : 'shadow',
    }
  } catch {
    return DEFAULT_LOOK
  }
}

export function writeSubtitleLook(look: SubtitleLook): void {
  try {
    localStorage.setItem(LOOK_KEY, JSON.stringify(look))
  } catch {
    // Private mode: the choice simply lasts for this session.
  }
}
