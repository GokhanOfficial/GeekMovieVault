/**
 * Does a stream say, in words, that it is some other episode?
 *
 * A source may answer a request for one episode with a whole-season package or a
 * list of files, and nothing downstream can tell them apart: only the URL and a
 * quality label survive normalisation. So the check happens here, on the names,
 * and only explicit markers count. A stream that names nothing is kept.
 */

// S01E02, S01E02E03, S01E02-E04; 1x02; Season 1 Episode 2; 1. Sezon 2. Bölüm.
const EPISODE_MARKERS = [
  /\bs(\d{1,2})[\s._]?ep?(\d{1,3})(?!\d)(?:(?:-e?|[\s._]?e)(\d{1,3})(?![\dpib]))*/i,
  /\b(\d{1,2})x(?!26[456])(\d{2,3})\b/i,
  /\bseason[\s._]?(\d{1,2})[\s._,-]*episode[\s._]?(\d{1,3})\b/i,
  /\b(\d{1,2})[\s._]*sezon[\s._,-]*(\d{1,3})[\s._]*b[öo]l[üu]m/i,
]

// S01, S01-S03, Season 1. Read from file names only: in a label "S2" is as often
// the second mirror as the second season.
const SEASON_MARKER = /\b(?:s|season[\s._]?)(\d{1,2})(?:-(?:s|season[\s._]?)?(\d{1,2}))?\b/i

const VIDEO_FILE = /\.(mkv|mp4|m4v|avi|mov|ts|webm)$/i

const within = (value, from, to) => value >= from && value <= Math.max(from, to ?? from)

/** true / false when `text` names an episode, null when it names none. */
function episodeVerdict(text, season, episode, anime) {
  for (const pattern of EPISODE_MARKERS) {
    const match = pattern.exec(text)
    if (!match) continue
    const [, s, from, to] = match.map((v) => (v === undefined ? undefined : Number(v)))
    // Anime releases often count through all seasons: S01E27 can be S02E03.
    if (anime && s === 1 && season > 1 && from > episode) return null
    return !(s === season && within(episode, from, to))
  }
  return null
}

function fileNames(raw) {
  const names = []
  const declared = raw?.behaviorHints?.filename ?? raw?.filename
  if (typeof declared === 'string') names.push(declared)
  try {
    const last = decodeURIComponent(new URL(raw.url).pathname.split('/').pop())
    if (VIDEO_FILE.test(last)) names.push(last)
  } catch {
    // Not a URL, or a badly escaped one: the normaliser deals with it.
  }
  return names
}

/**
 * @param {object} raw a candidate as the provider returned it
 * @param {number} season 0 is the specials
 * @param {number} episode 0 for a film, which names no episode
 * @param {boolean} anime accept running episode numbers
 */
export function namesOtherEpisode(raw, season, episode, anime = false) {
  if (!(episode > 0) || !raw || typeof raw !== 'object') return false
  const files = fileNames(raw)
  const labels = [raw.title, raw.name, raw.description]
    .filter((v) => typeof v === 'string')
    .flatMap((v) => v.split('\n'))
  // "_" is a word character, which would hide a marker from `\b`.
  const spaced = (text) => text.replaceAll('_', ' ')
  // The file outranks the label: a package's title describes the whole package.
  for (const text of [...files, ...labels].map(spaced)) {
    const verdict = episodeVerdict(text, season, episode, anime)
    if (verdict !== null) return verdict
  }
  return files.map(spaced).some((name) => {
    const match = SEASON_MARKER.exec(name)
    return match !== null && !within(season, Number(match[1]), match[2] && Number(match[2]))
  })
}
