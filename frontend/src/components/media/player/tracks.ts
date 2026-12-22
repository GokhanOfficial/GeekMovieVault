import type { SubtitleTrack } from '../../../api/media'
import { compare, languageDisplayName } from '../../../i18n/format'
import { getLanguage, t } from '../../../i18n/core'
import { LANGUAGE_IDS, TRACK_LANGUAGES } from '../../../lib/trackLanguages'

export interface AudioTrackItem {
  id: number
  name: string
  /** Language id, see `trackLanguage`. */
  lang: string
}

export interface HlsSubtitleItem {
  id: number
  name: string
  /** The track's language tag and label as the stream declares them. */
  lang?: string
  label?: string
}

const codeOf = (lang?: string) => (lang ?? '').trim().toLowerCase()

function nameOfId(id: string): string {
  if (id === 'und') return t('player.unknownLanguage')
  return languageDisplayName(id) ?? id.toUpperCase()
}

export function languageName(lang?: string): string {
  const raw = codeOf(lang)
  const id = LANGUAGE_IDS[raw]
  return id ? nameOfId(id) : raw.toUpperCase()
}

/** Loose comparison for language names written by different sources. */
const foldLanguage = (value: string) => value.toLocaleLowerCase('tr').replace(/ı/g, 'i')

function intlName(locale: string, id: string): string {
  return id === 'und' ? '' : (new Intl.DisplayNames([locale], { type: 'language' }).of(id) ?? '')
}

/** A stream that names a language in words but gives no usable code. */
function idFromName(name: string): string | undefined {
  const wanted = foldLanguage(name)
  return [...TRACK_LANGUAGES, 'und'].find((id) =>
    [nameOfId(id), intlName('tr', id), intlName(id, id)].some((known) => foldLanguage(known) === wanted),
  )
}

let namesToId: Map<string, string> | undefined

/** Language names as streams write them: in English, in Turkish and in the language itself. */
function knownNames(): Map<string, string> {
  namesToId ??= new Map(
    TRACK_LANGUAGES.flatMap((id) => ['en', 'tr', id].map((locale) => [foldLanguage(intlName(locale, id)), id] as const)),
  )
  return namesToId
}

/**
 * The language a track is in, for comparing tracks: a known id ('pt' for
 * "pt-BR", "por" or a track named "Portuguese 5.1"), else the stream's own code,
 * '' when it says nothing. Does not depend on the UI language.
 */
export function trackLanguage(track: { lang?: string; name?: string }): string {
  const code = codeOf(track.lang)
  const known = LANGUAGE_IDS[code] ?? LANGUAGE_IDS[code.split(/[-_]/)[0]] ?? knownNames().get(foldLanguage(code))
  if (known && known !== 'und') return known
  for (const word of foldLanguage(track.name ?? '').split(/[^\p{L}]+/u)) {
    const id = knownNames().get(word)
    if (id) return id
  }
  return known ? '' : code
}

/** The same for an add-on's subtitle: the server's id, or the add-on's own tag when it could not tell. */
export function externalLanguage(track: SubtitleTrack): string {
  return trackLanguage({ lang: track.srclang }) || trackLanguage({ lang: track.lang })
}

export function formatTrackLabel(
  track: { name?: string; lang?: string },
  idx: number,
  kind: 'audio' | 'subtitle',
): string {
  const mappedLang = languageName(track.lang)
  const rawName = (track.name ?? '').trim()
  if (rawName && mappedLang && !rawName.toLowerCase().includes(mappedLang.toLowerCase())) {
    return `${rawName} (${mappedLang})`
  }
  if (rawName || mappedLang) return rawName || mappedLang
  return t(kind === 'audio' ? 'player.audioTrackNumber' : 'player.subtitleTrackNumber', { number: idx + 1 })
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
function describe(label: string, group: SubtitleGroup): Pick<SubtitleChoice, 'label' | 'detail'> {
  const parts = label
    .split(' · ')
    .map((part) => part.trim().replace(/^\[(.+)\]$/, '$1'))
    .filter(Boolean)
  // The server writes the leading language name in Turkish, whatever the UI shows.
  const leading = [group.name, LANGUAGE_IDS[group.id] ? intlName('tr', group.id) : '']
  if (parts.length > 1 && leading.some((name) => foldLanguage(name) === foldLanguage(parts[0]))) parts.shift()
  const main = parts.pop() ?? label
  return parts.length > 0 ? { label: main, detail: parts.join(', ') } : { label: main }
}

/**
 * One group per language id: Turkish, English, then the rest by name. A language
 * with no known id is grouped by its displayed name. Inside a group the film's
 * own tracks come first (they are timed to this exact cut), then the addons' in
 * the server's order.
 */
export function groupSubtitles(embedded: HlsSubtitleItem[], external: SubtitleTrack[]): SubtitleGroup[] {
  const byLanguage = new Map<string, SubtitleGroup>()
  const groupFor = (id: string, name: string) => {
    let group = byLanguage.get(id)
    if (!group) {
      group = { id, name, choices: [] }
      byLanguage.set(id, group)
    }
    return group
  }
  // A track with neither a code nor a label: its group id must not depend on the UI language.
  const ownGroup = (own: string) => (own ? groupFor(own, own) : groupFor('other', t('player.otherLanguage')))

  for (const track of embedded) {
    const code = codeOf(track.lang)
    const label = track.label?.trim()
    // An unmapped code ("st") reads worse than the stream's own label ("Sesotho").
    const own = label || code.toUpperCase()
    const id = LANGUAGE_IDS[code] ?? (own ? idFromName(own) : undefined)
    const group = id ? groupFor(id, nameOfId(id)) : ownGroup(own)
    group.choices.push({
      key: `hls:${track.id}`,
      label: t('player.ownSubtitle'),
      detail: label && foldLanguage(label) !== foldLanguage(group.name) ? label : undefined,
    })
  }
  for (const track of external) {
    // `srclang` is the server's language id; the addon's raw tag backs it up when
    // the server could not tell ('und').
    const known = codeOf(track.srclang) === 'und' ? undefined : LANGUAGE_IDS[codeOf(track.srclang)]
    const id = known ?? LANGUAGE_IDS[codeOf(track.lang || track.srclang)]
    const own = codeOf(track.lang || track.srclang).toUpperCase()
    const group = id ? groupFor(id, nameOfId(id)) : ownGroup(own)
    group.choices.push({ key: track.id, ...describe(track.label, group) })
  }

  // The viewer's own language leads, then English.
  const own = getLanguage().split('-')[0]
  const rank = (id: string) => (id === own ? 0 : id === 'en' ? 1 : 2)
  return [...byLanguage.values()].sort((a, b) => rank(a.id) - rank(b.id) || compare(a.name, b.name))
}

export type SubtitleSize = 'small' | 'medium' | 'large' | 'huge'
export type SubtitleBackground = 'shadow' | 'box'
export interface SubtitleLook {
  size: SubtitleSize
  background: SubtitleBackground
}

export const SUBTITLE_SIZES = [
  { key: 'small', label: 'player.panel.sizeSmall' },
  { key: 'medium', label: 'player.panel.sizeMedium' },
  { key: 'large', label: 'player.panel.sizeLarge' },
  { key: 'huge', label: 'player.panel.sizeHuge' },
] as const satisfies ReadonlyArray<{ key: SubtitleSize; label: string }>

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
