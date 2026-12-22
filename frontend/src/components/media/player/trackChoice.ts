import type { StreamSource, SubtitleTrack } from '../../../api/media'
import type { AudioChoice, LanguagePair, SubtitleChoice } from '../../../api/preferences'
import { LANGUAGE_IDS } from '../../../lib/trackLanguages'
import { externalLanguage, trackLanguage } from './tracks'

/**
 * Which audio and subtitle a title opens with. Pure: no React, no network.
 * A choice is a track, '' for "subtitles off", or null for "nothing to apply":
 * no track fits, or the answer depends on a list that is still loading.
 */

/** A track inside the stream. */
export interface StreamTrack {
  id: number
  /** From `trackLanguage`; '' when unknown. */
  lang: string
  /** As the stream names it. */
  name: string
  /** Declared by the stream as foreign-parts-only. */
  forced?: boolean
}

/** What is playing, for matching external subtitles to it. */
export interface PlayingInfo {
  /** Everything known about the source's release, e.g. "1080p hevc". */
  name: string
  /** The language of a stream that lists no audio tracks; '' when unknown. */
  audioLang: string
  season?: number
  episode?: number
}

export interface SubtitleInput {
  defaults: LanguagePair
  saved?: SubtitleChoice
  embedded: StreamTrack[]
  external: SubtitleTrack[]
  /** The external list has loaded, or failed to. */
  settled: boolean
  /** The language now heard; '' when unknown. */
  audioLang: string
  playing: PlayingInfo
}

export const embeddedKey = (track: StreamTrack) => `hls:${track.id}`

/** The first of the highest scores, so equals keep their order. */
function best<T>(items: readonly T[], score: (item: T) => number): T | undefined {
  let top: T | undefined
  let topScore = -Infinity
  for (const item of items) {
    const value = score(item)
    if (value > topScore) {
      top = item
      topScore = value
    }
  }
  return top
}

// --- Track names -----------------------------------------------------------

const wordsOf = (text: string) => text.toLowerCase().split(/[^\p{L}\p{N}]+/u).filter(Boolean)

const FULL_WORDS = new Set(['full', 'dialogue', 'dialogues', 'dialog'])
const PARTIAL_WORDS = new Set(['forced', 'sign', 'signs', 'song', 'songs', 'karaoke', 'zorunlu'])
const COMMENTARY_WORDS = new Set([
  'commentary', 'commentaries', 'comment', 'comments', 'yorum', 'yorumlu', 'kommentar', 'commentaire', 'comentario',
  'commento', 'description', 'descriptive', 'described', 'betimleme',
])

/** A track that does not carry the whole dialogue: foreign parts only, or people talking over the film. */
type Special = 'partial' | 'commentary' | ''

function specialOf(words: readonly string[]): Special {
  if (words.some((word) => COMMENTARY_WORDS.has(word))) return 'commentary'
  if (words.some((word) => FULL_WORDS.has(word))) return ''
  return words.some((word) => PARTIAL_WORDS.has(word)) ? 'partial' : ''
}

const trackSpecial = (track: StreamTrack): Special => (track.forced ? 'partial' : specialOf(wordsOf(track.name)))

/** Share of words two lists have in common, 0 to 1. */
function overlap(a: Iterable<string>, b: Iterable<string>): number {
  const left = new Set(a)
  const right = new Set(b)
  if (left.size + right.size === 0) return 0
  return (2 * [...left].filter((word) => right.has(word)).length) / (left.size + right.size)
}

function closestName(tracks: readonly StreamTrack[], name: string): StreamTrack | undefined {
  const words = wordsOf(name)
  const special = specialOf(words)
  return best(tracks, (track) => overlap(words, wordsOf(track.name)) - (trackSpecial(track) === special ? 0 : 2))
}

// --- Release names ---------------------------------------------------------

export interface Release {
  group: string
  source: string
  resolution: string
  codec: string
  tenBit: boolean
  hdr: string[]
  edition: string[]
  /** The rest of the technical part: audio format, languages, tags. */
  other: string[]
  special: Special
}

/** Points for what two release names share. Group and source type decide whether the timing fits. */
const WEIGHTS = {
  group: 40,
  source: 30,
  /** WEB-DL and WEBRip of one title nearly always share their timing. */
  sourceFamily: 20,
  sourceClash: -15,
  edition: 10,
  editionClash: -12,
  resolution: 8,
  codec: 6,
  tenBit: 6,
  hdr: 5,
  other: 5,
  specialClash: -100,
} as const

/** Spellings written with a separator, joined so that one word is one fact. */
const COMPOUNDS: ReadonlyArray<[RegExp, string]> = [
  [/\bweb[\s.-]?dl(?:rip)?\b/g, 'webdl'],
  [/\bweb[\s.-]?rip\b/g, 'webrip'],
  [/\bblu[\s.-]?ray\b/g, 'bluray'],
  [/\b(bd|br|dvd|tv)[\s.-]rip\b/g, '$1rip'],
  // Also straight after the channels: DDP5.1x265.
  [/[hx][\s.]?(26[45])\b/g, ' x$1'],
  [/\bhi10p?\b/g, '10bit'],
  [/\b(8|10|12)[\s.-]?bits?\b/g, '$1bit'],
  [/\bdolby[\s.-]?vision\b/g, 'dv'],
  [/\bhdr[\s.]?10(?:[\s.]?plus\b|\+|\b)/g, 'hdr'],
  [/\bdirector'?s?[\s.-]?cut\b/g, 'directorscut'],
  [/\bfinal[\s.-]cut\b/g, 'finalcut'],
]

const SOURCES = new Map(Object.entries({
  webdl: 'webdl', webrip: 'webrip', web: 'web',
  bluray: 'bluray', bdrip: 'bluray', brrip: 'bluray', bdremux: 'bluray', bd: 'bluray',
  hdtv: 'tv', pdtv: 'tv', tvrip: 'tv', dsr: 'tv',
  dvd: 'dvd', dvdrip: 'dvd', dvdr: 'dvd',
  cam: 'cam', hdcam: 'cam', hdts: 'cam', telesync: 'cam',
}))
const RESOLUTIONS = new Map(Object.entries({
  '4320p': '4320p', '8k': '4320p', '2160p': '2160p', '4k': '2160p', uhd: '2160p', '1440p': '1440p',
  '1080p': '1080p', '1080i': '1080p', '720p': '720p', '576p': '576p', '480p': '480p',
}))
const CODECS = new Map(Object.entries({
  x264: 'x264', avc: 'x264', x265: 'x265', hevc: 'x265', av1: 'av1', vp9: 'vp9', xvid: 'xvid', divx: 'xvid',
}))
const HDR = new Map(Object.entries({ hdr: 'hdr', dv: 'dv', dovi: 'dv', hlg: 'hlg'
}))
const EDITIONS = new Set([
  'extended', 'uncut', 'unrated', 'uncensored', 'theatrical', 'remastered', 'imax', 'criterion', 'directorscut', 'finalcut',
])
const DEPTHS = new Set(['8bit', '10bit', '12bit'])

const isTechnical = (word: string) =>
  SOURCES.has(word) ||
  RESOLUTIONS.has(word) ||
  CODECS.has(word) ||
  HDR.has(word) ||
  DEPTHS.has(word)

/** Words that can end a name without being a release group. */
const NOT_A_GROUP =
  /^(?:\d+|aac\d*|e?ac3|dd[pa]?\d*|dts|truehd|atmos|flac|opus|mp3|hd|ma|remux|multi|dual|audio|subs?|proper|repack|complete|internal)$/
const FILE_EXTENSION = /\.(?:srt|vtt|ass|ssa|sub|smi|mkv|mp4|avi)$/
/** What subtitle sites append after the release: "….x264-GROUP.HI.en". */
const TRAILING_TAG = /[\s.]([a-z]{2,8})$/
/** A corrected version of the same release: "… [GROUP] v2". */
const REVISION = /[\s.]v\d$/
const TAGS = new Set(['hi', 'sdh', 'cc', 'forced', 'turkish', 'english'])

const plainText = (name: string) => name.toLowerCase().replace(/_/g, ' ').trim()

function findGroup(text: string, words: readonly string[], firstTechnical: number): string {
  const usable = (word: string | undefined): word is string =>
    word != null && !isTechnical(word) && !EDITIONS.has(word) && !NOT_A_GROUP.test(word)
  if (firstTechnical >= 0) {
    const trailing = /[^\s-]-([a-z0-9]+)\s*(?:[[(][^\])]*[\])]\s*)*$/.exec(text)?.[1]
    if (usable(trailing)) return trailing
  }
  const leading = /^\[([^\]]+)\]/.exec(text)?.[1]
  if (leading && !wordsOf(leading).some(isTechnical)) return wordsOf(leading).join('')
  const last = words[words.length - 1]
  return firstTechnical >= 0 && words.length - 1 > firstTechnical && usable(last) ? last : ''
}

export function parseRelease(name: string): Release {
  let text = plainText(name).replace(FILE_EXTENSION, '')
  const forced = /\bforced\b/.test(text)
  for (let tag = TRAILING_TAG.exec(text); tag && (TAGS.has(tag[1]) || LANGUAGE_IDS[tag[1]]); tag = TRAILING_TAG.exec(text)) {
    text = text.slice(0, tag.index)
  }
  text = text.replace(REVISION, '')
  for (const [pattern, joined] of COMPOUNDS) text = text.replace(pattern, joined)
  for (const { pattern } of EPISODE_MARKERS) text = text.replace(pattern, ' ')
  text = text.trim()

  const words = wordsOf(text)
  // Everything before the first technical word is the title and the episode's name.
  const firstTechnical = words.findIndex(isTechnical)
  const tail = firstTechnical < 0 ? [] : words.slice(firstTechnical)
  const group = findGroup(text, words, firstTechnical)
  const pick = (table: ReadonlyMap<string, string>) => words.flatMap((word) => table.get(word) ?? [])
  const sources = pick(SOURCES)
  return {
    group,
    source: sources.filter((source) => source !== 'web').pop() ?? sources[0] ?? '',
    resolution: pick(RESOLUTIONS)[0] ?? '',
    codec: pick(CODECS)[0] ?? '',
    tenBit: words.includes('10bit'),
    hdr: pick(HDR),
    edition: words.filter((word) => EDITIONS.has(word)),
    other: tail.filter((word) => !isTechnical(word) && !EDITIONS.has(word) && word !== group),
    special: forced ? 'partial' : specialOf(tail),
  }
}

const isWeb = (source: string) => source.startsWith('web')

export function releaseSimilarity(a: Release, b: Release): number {
  let score = 0
  if (a.group && a.group === b.group) score += WEIGHTS.group
  if (a.source && b.source) {
    if (a.source === b.source) score += WEIGHTS.source
    else score += isWeb(a.source) && isWeb(b.source) ? WEIGHTS.sourceFamily : WEIGHTS.sourceClash
  }
  if (a.edition.length + b.edition.length > 0) {
    score += overlap(a.edition, b.edition) === 1 ? WEIGHTS.edition : WEIGHTS.editionClash
  }
  if (a.resolution && a.resolution === b.resolution) score += WEIGHTS.resolution
  if (a.codec && a.codec === b.codec) score += WEIGHTS.codec
  if (a.tenBit && b.tenBit) score += WEIGHTS.tenBit
  score += WEIGHTS.hdr * overlap(a.hdr, b.hdr)
  score += WEIGHTS.other * overlap(a.other, b.other)
  if (a.special !== b.special) score += WEIGHTS.specialClash
  return score
}

// --- Episode markers -------------------------------------------------------

interface Marker {
  season?: number
  /** Last season of a pack. */
  seasonEnd?: number
  episode?: number
  episodeEnd?: number
}

const num = (value: string | undefined) => (value === undefined ? undefined : Number(value))

/** Most explicit first; the first that matches decides. */
const EPISODE_MARKERS: ReadonlyArray<{ pattern: RegExp; read: (match: RegExpExecArray) => Marker }> = [
  {
    // S01E02, S01.E02, S01E02E03, S01E02-E04, S01E02-04 (but not S01E02-1080p).
    pattern: /\bs(\d{1,2})[\s.]?ep?(\d{1,3})(?!\d)(?:(?:-e?|[\s.]?e)(\d{1,3})(?![\dpib]))*/g,
    read: (m) => ({ season: num(m[1]), episode: num(m[2]), episodeEnd: num(m[3]) }),
  },
  {
    // 1x02, but not DDP5.1x265.
    pattern: /\b(\d{1,2})x(?!26[456])(\d{2,3})\b/g,
    read: (m) => ({ season: num(m[1]), episode: num(m[2]) }),
  },
  {
    pattern: /\bseason[\s.]?(\d{1,2})[\s.,-]*episode[\s.]?(\d{1,3})\b/g,
    read: (m) => ({ season: num(m[1]), episode: num(m[2]) }),
  },
  {
    // The Turkish form, "2. Sezon 5. ...", with or without its dotted letters.
    pattern: /\b(\d{1,2})[\s.]*sezon[\s.,-]*(\d{1,3})[\s.]*b[\u00f6o]l[\u00fcu]m/g,
    read: (m) => ({ season: num(m[1]), episode: num(m[2]) }),
  },
  {
    // A fansub's "Title S2 - 05".
    pattern: /\bs(\d{1,2})\s-\s(\d{2,3})(?:v\d)?\b/g,
    read: (m) => ({ season: num(m[1]), episode: num(m[2]) }),
  },
  {
    // A whole season or several: S01, S01-S03, Season 1.
    pattern: /\b(?:s|season[\s.]?)(\d{1,2})(?:-(?:s|season[\s.]?)?(\d{1,2}))?\b/g,
    read: (m) => ({ season: num(m[1]), seasonEnd: num(m[2]) }),
  },
  {
    // E05, Ep 05, Episode 5, or a fansub's "Title - 05".
    pattern: /\b(?:e|ep|episode)[\s.]?(\d{1,3})\b|\s-\s(\d{2,3})(?:v\d)?(?=\s*(?:[[(]|$))/g,
    read: (m) => ({ episode: num(m[1] ?? m[2]) }),
  },
]

const outside = (value: number, from: number, to = from) => value < from || value > Math.max(from, to)

/** True when a release name says it is for a different season or episode. */
export function namesOtherEpisode(name: string, season?: number, episode?: number): boolean {
  if (season == null || episode == null) return false
  const text = plainText(name).replace(FILE_EXTENSION, '')
  for (const { pattern, read } of EPISODE_MARKERS) {
    pattern.lastIndex = 0
    const match = pattern.exec(text)
    if (!match) continue
    const marker = read(match)
    if (marker.season != null && outside(season, marker.season, marker.seasonEnd)) return true
    if (marker.episode == null) return false
    // A bare number counts from the start of the show, which later seasons do not.
    if (marker.season == null && season > 1) return false
    return outside(episode, marker.episode, marker.episodeEnd)
  }
  return false
}

// --- Choosing --------------------------------------------------------------

const wanted = (pair: LanguagePair) => pair.filter((lang) => lang !== '')

export function chooseAudio(input: {
  defaults: LanguagePair
  saved?: AudioChoice
  tracks: StreamTrack[]
}): number | null {
  const { saved, tracks } = input
  if (saved) {
    const track = closestName(tracks.filter((entry) => entry.lang === saved.lang), saved.name)
    if (track) return track.id
  }
  for (const lang of wanted(input.defaults)) {
    const spoken = tracks.filter((entry) => entry.lang === lang)
    const track = spoken.find((entry) => !trackSpecial(entry)) ?? spoken[0]
    if (track) return track.id
  }
  return null
}

/** Older servers send no release; the label ends with a shortened one. */
const releaseName = (track: SubtitleTrack) => track.release || (track.label.split(' · ').pop() ?? '')

export function chooseSubtitle(input: SubtitleInput): string | null {
  const { saved, settled, playing } = input
  if (saved?.kind === 'off') return ''

  const embeddedIn = (lang: string) => input.embedded.filter((track) => track.lang === lang)
  const externalIn = (lang: string) =>
    input.external
      .filter((track) => externalLanguage(track) === lang)
      .map((track) => ({ id: track.id, name: releaseName(track) }))
      .filter((track) => !namesOtherEpisode(track.name, playing.season, playing.episode))
      .map((track) => ({ id: track.id, release: parseRelease(track.name) }))
  const closestRelease = (lang: string, name: string) => {
    const reference = parseRelease(name)
    return best(externalIn(lang), (track) => releaseSimilarity(reference, track.release))
  }

  /** Signs in the picked language: only when the defaults have nothing either. */
  let signs: string | null = null
  if (saved) {
    const embedded = saved.kind === 'embedded'
    const name = embedded ? playing.name : saved.release || saved.name
    // A signs-only track does not stand in for a full one that was picked.
    const special = embedded ? specialOf(wordsOf(saved.name)) : parseRelease(name).special
    const own = closestName(embeddedIn(saved.lang), saved.name)
    const ownFits = own && (special || !trackSpecial(own))
    if (embedded && ownFits) return embeddedKey(own)
    if (!settled) return null
    const external = closestRelease(saved.lang, name)
    if (external && (special || !external.release.special)) return external.id
    if (ownFits) return embeddedKey(own)
    signs = own ? embeddedKey(own) : (external?.id ?? null)
  }

  const languages = wanted(input.defaults)
  for (const lang of languages) {
    // What is heard already needs no translation, not even into the second language.
    if (lang === input.audioLang) return ''
    const own = embeddedIn(lang).find((track) => !trackSpecial(track))
    if (own) return embeddedKey(own)
    if (!settled) return null
    const external = closestRelease(lang, playing.name)
    if (external && !external.release.special) return external.id
  }
  // No full subtitle in either language: signs and foreign parts are better than nothing.
  for (const lang of languages) {
    const own = embeddedIn(lang)[0]
    const external = closestRelease(lang, playing.name)
    if (own) return embeddedKey(own)
    if (external) return external.id
  }
  return signs
}

/** What to remember about a track the viewer picked. */
export const rememberAudio = (track: StreamTrack): AudioChoice => ({ lang: track.lang, name: track.name })

export const rememberEmbedded = (track: StreamTrack): SubtitleChoice => ({
  kind: 'embedded',
  lang: track.lang,
  // The flag is not part of the name, and is what tells two "Turkish" tracks apart.
  name: track.forced && !specialOf(wordsOf(track.name)) ? `${track.name} forced`.trim() : track.name,
  release: '',
  source: '',
})

export const rememberExternal = (track: SubtitleTrack): SubtitleChoice => ({
  kind: 'external',
  lang: externalLanguage(track),
  name: track.label,
  release: releaseName(track),
  source: track.source,
})

export const SUBTITLES_OFF: SubtitleChoice = { kind: 'off', lang: '', name: '', release: '', source: '' }

/** The language heard in a source whose stream lists no audio tracks, as far as anything says. */
export function sourceAudioLanguage(source: Pick<StreamSource, 'lang' | 'info'>): string {
  const probed = trackLanguage({ lang: source.info?.audioTracks?.[0]?.language })
  if (probed) return probed
  // The sidecar's own tag for a Turkish dub; its other tags do not settle what is heard.
  if (source.lang === 'TR Dublaj') return 'tr'
  const lang = trackLanguage({ lang: source.lang })
  return LANGUAGE_IDS[lang] ? lang : ''
}
