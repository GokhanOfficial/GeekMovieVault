// Turning what a provider bundle emits into what this service promises.
//
// Independently written extension bundles share a return *convention* rather
// than a strict schema. Observed differences that this file absorbs:
//
//   - Some bundles push entries with no `url` at all (e.g. an external-id-only
//     result).
//   - Some bundles append a player hint as a fragment:
//     `https://host/x.m3u8#.m3u8`. The fragment is not part of the resource, and
//     leaving it on makes the Go side's `SourceID` hash differ between two
//     requests for the same stream — so the same source would look like two.
//   - A handful return `http://` URLs. The Go side's policy is https-only
//     (`config.ValidateMediaURL`), so an http candidate is not "slightly worse",
//     it is unusable; dropping it here means the provider shows up in `failed`
//     instead of the UI offering a stream that can never play.
//   - `format` is sometimes absent, sometimes `"HLS"`, sometimes `"m3u8"`, and
//     some bundles signal it only with `isHls: true`.
//   - Headers live in `headers` for most bundles and in
//     `behaviorHints.proxyHeaders.request` for the Stremio-style ones.
//
// Header filtering is a security boundary, not tidying: these headers are
// replayed by the Go proxy on a request it makes from *its* network position.
// Letting a bundle set `Host`, `X-Forwarded-For` or an arbitrary header would
// let third-party scraped content shape a request the server sends. The
// allow-list is the set a media CDN can legitimately require.

import net from 'node:net'
import { INTERNAL_HOSTS, isPublicAddress } from './fetch-guard.js'

export const HEADER_ALLOW_LIST = [
  'user-agent',
  'referer',
  'origin',
  'cookie',
  'accept',
  'accept-language',
]

// Canonical spelling for the headers we keep. HTTP header names are
// case-insensitive, but the Go side copies these into `http.Header` and a
// consumer reading them with `Header.Get` is fine either way — this exists so
// the wire contract shows one spelling instead of whatever the bundle typed.
const HEADER_CANONICAL = {
  'user-agent': 'User-Agent',
  referer: 'Referer',
  origin: 'Origin',
  cookie: 'Cookie',
  accept: 'Accept',
  'accept-language': 'Accept-Language',
}

// MAX_CANDIDATES bounds what one provider may contribute. A bundle that
// accidentally returns its whole scrape (a few thousand rows) would otherwise
// blow past the 8-result early-stop on its own and produce a JSON body measured
// in megabytes, plus a source list the UI cannot sensibly present.
const MAX_CANDIDATES = 40

/**
 * normaliseCandidate returns a wire candidate, or null if the entry is unusable.
 *
 * @param {unknown} raw        one element of a bundle's getStreams() result
 * @param {string} providerId  the bundle id — NOT whatever the bundle calls itself
 * @param {string} [providerName] the manifest's human name for it ("Provider A"). Sent as
 *        `provider_name` and NOT used as `provider`: the latter is the namespaced
 *        working key that SourceID, the cache and provider_stats all key on, and
 *        using a display name there would change an id every time a manifest
 *        rewrote its label.
 * @returns {null | {provider:string,provider_name:string,url:string,
 *                   headers:Object<string,string>,quality:string,
 *                   format:'hls'|'mp4',lang:string}}
 */
export function normaliseCandidate(raw, providerId, providerName) {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null

  if (typeof raw.url !== 'string') return null
  const trimmed = raw.url.trim()
  if (trimmed === '') return null

  let url
  try {
    url = new URL(trimmed)
  } catch {
    return null
  }
  // https only: the Go side refuses anything else, so keeping an http URL would
  // only move the failure to playback time, where it is harder to explain.
  if (url.protocol !== 'https:') return null
  if (!url.hostname) return null

  // Embedded credentials are refused for the same reason the fetch guard refuses
  // them: `https://user:pass@cdn.example/x.m3u8` is not something a provider page
  // emits, and the string ends up in our logs and in an error message. Measured
  // before this check: it came back as a valid candidate.
  if (url.username || url.password) return null

  // A candidate is a URL the GO server will later fetch, so it must clear the
  // same address policy — a private address, loopback or the metadata service
  // would otherwise reach the proxy by the back door, listed as a stream for a
  // viewer to click. The check is on the literal host only (no DNS): a bundle
  // that names `169.254.169.254` or `127.0.0.1` directly is the case this
  // catches, and a public CDN name never needs a lookup for that. DNS-based
  // refusal stays in fetch-guard.js where the bundles' own requests pass.
  if (url.hostname.startsWith('[') || net.isIP(url.hostname)) {
    const literal = url.hostname.startsWith('[') && url.hostname.endsWith(']')
      ? url.hostname.slice(1, -1)
      : url.hostname
    const version = net.isIP(literal)
    if (version && !isPublicAddress(literal, version)) return null
  }
  const bareHost = url.hostname.toLowerCase().replace(/\.$/, '')
  // A single-label name ("intranet", "metadata") has no public meaning: it
  // resolves through the container's search domains. The colon exemption keeps
  // an IPv6 literal out of this branch — those are already IP-checked above.
  if (INTERNAL_HOSTS.has(bareHost) || (!bareHost.includes('.') && !bareHost.includes(':'))) return null

  // Drop the fragment (the `#.m3u8` player hint) but keep the query: a provider
  // URL can carry an `md5=` token that is part of the signature.
  url.hash = ''

  const format = normaliseFormat(raw, url)

  return {
    provider: providerId,
    // Always a string, never absent: Go decodes it into Display and falls back to
    // Provider only when it is empty, so an entry without a name would otherwise
    // render the namespaced key to a viewer.
    provider_name: typeof providerName === 'string' ? providerName.trim().slice(0, 80) : '',
    url: url.toString(),
    headers: collectHeaders(raw),
    quality: normaliseQuality(raw.quality),
    format,
    lang: normaliseLang(raw),
  }
}

function normaliseFormat(raw, url) {
  // `isHls` is the Stremio-convention flag and is the most trustworthy signal
  // when present: a bundle that sets it knows what it resolved.
  if (raw.isHls === true) return 'hls'

  const declared = typeof raw.format === 'string' ? raw.format.trim().toLowerCase() : ''
  if (declared === 'hls' || declared === 'm3u8' || declared === 'application/vnd.apple.mpegurl') {
    return 'hls'
  }
  if (declared === 'mp4' || declared === 'video/mp4') return 'mp4'

  // Absent or unrecognised: go by the path, with the fragment already removed.
  // A signed URL path may not end in .m3u8 but its *query* often names the type,
  // so both are checked before falling back to mp4.
  const hint = `${url.pathname}${url.search}`.toLowerCase()
  if (hint.includes('.m3u8') || hint.includes('mpegurl') || hint.includes('format=m3u8')) {
    return 'hls'
  }
  return 'mp4'
}

function dimensionToTier(width, height) {
  if (width >= 3600 || height >= 2000) return '4K'
  if (width >= 2400 || height >= 1400) return '1440p'
  if (width >= 1700 || height >= 1000) return '1080p'
  if (width >= 1150 || height >= 680) return '720p'
  if (width >= 700 || height >= 460) return '480p'
  return '360p'
}

function normaliseQuality(value) {
  if (typeof value === 'number' && Number.isFinite(value)) return `${value}p`
  if (typeof value !== 'string') return ''
  const trimmed = value.trim()
  if (trimmed === '') return ''
  // "1080" and "1080p" both arrive; the Go side sorts by the leading number, so
  // a bare number is normalised into the same shape to keep the ordering code
  // with one case to handle rather than two.
  if (/^\d{3,4}$/.test(trimmed)) return `${trimmed}p`

  // Raw WxH pixel dimensions (e.g. "1918×802", "1920x800", "1280×536") map to
  // their canonical resolution tier so Go's qualityRank never treats width as height.
  const bareDim = /^(\d{3,4})\s*[×xX]\s*(\d{3,4})$/.exec(trimmed)
  if (bareDim) {
    const w = Number(bareDim[1])
    const h = Number(bareDim[2])
    if (w >= 200 && h >= 140) return dimensionToTier(w, h)
  }

  // Compound labels that append redundant exact pixel dimensions to an explicit
  // tier (e.g. "1080p · 1918×802", "1080p · 1920×800") collapse to the tier.
  const compoundWithDim = /^(4k(?:\s*uhd)?|2160p?|1440p?|2k(?:\s*qhd)?|1080p?|720p?|576p?|540p?|480p?|360p?|240p?)\s*[·•|/\-–—]\s*\d{3,4}\s*[×xX]\s*\d{3,4}$/i.exec(trimmed)
  if (compoundWithDim) {
    const token = compoundWithDim[1].trim()
    if (/^4k/i.test(token) || /^2160p?$/i.test(token)) return '4K'
    if (/^2k/i.test(token)) return '1440p'
    return /^\d+$/.test(token) ? `${token}p` : token.toLowerCase()
  }

  // Rich multiline labels (e.g. "Ses: 🇹🇷 / 🇬🇧 • Altyazı: 🇹🇷\n1080p • H.264")
  // would otherwise be sliced at 32 chars mid-emoji, losing the resolution and
  // inverting qualityRank on the Go side. Extract the resolution token cleanly.
  const looksRich = /[\r\n•|]/.test(trimmed) || /(?:ses|altyaz[ıi])\s*:/i.test(trimmed) || trimmed.length > 32
  if (looksRich) {
    const resMatch = trimmed.match(/\b(4k(?:\s*uhd)?|2160p?|1440p?|2k(?:\s*qhd)?|1080p?|720p?|576p?|540p?|480p?|360p?|240p?)\b/i)
    if (resMatch) {
      const token = resMatch[1].trim()
      if (/^4k/i.test(token)) return token.toUpperCase()
      if (/^2k/i.test(token)) return token.toUpperCase()
      return /^\d+$/.test(token) ? `${token}p` : token.toLowerCase()
    }
    const richDim = /\b(\d{3,4})\s*[×xX]\s*(\d{3,4})\b/.exec(trimmed)
    if (richDim) {
      const w = Number(richDim[1])
      const h = Number(richDim[2])
      if (w >= 200 && h >= 140) return dimensionToTier(w, h)
    }
    if (/\b(?:full\s*hd|fhd)\b/i.test(trimmed)) return '1080p'
    if (/\buhd\b/i.test(trimmed)) return '4K'
    if (/\bqhd\b/i.test(trimmed)) return '2K'
    if (/\bhd\b/i.test(trimmed)) return '720p'
    if (/\bsd\b/i.test(trimmed)) return '480p'
    // Fall back to the last non-empty line, sliced safely by Unicode code points.
    const lastLine = trimmed.split(/[\r\n]+/).map((s) => s.trim()).filter(Boolean).pop() || trimmed
    return Array.from(lastLine).slice(0, 32).join('')
  }

  return Array.from(trimmed).slice(0, 32).join('')
}

function normaliseLang(raw) {
  if (typeof raw.lang === 'string' && raw.lang.trim() !== '') {
    return Array.from(raw.lang.trim()).slice(0, 24).join('')
  }
  const meta = [raw.quality, raw.title, raw.name]
    .filter((v) => typeof v === 'string' && v.trim() !== '')
    .join(' ')
  if (!meta) return ''

  const audioMatch = meta.match(/ses\s*:\s*([^\n•]+)/i)
  const subMatch = meta.match(/altyaz[ıi]\s*:\s*([^\n•]+)/i)
  if (audioMatch || subMatch) {
    const audio = audioMatch ? audioMatch[1] : ''
    const sub = subMatch ? subMatch[1] : ''
    const hasTrAudio = /🇹🇷|\btr\b|türkçe|turkce/i.test(audio)
    const hasEnAudio = /🇬🇧|🇺🇸|\ben\b|ingilizce|english/i.test(audio)
    const hasTrSub = /🇹🇷|\btr\b|türkçe|turkce/i.test(sub)
    if (hasTrAudio && hasTrSub) return 'TR Dublaj / Altyazı'
    if (hasTrAudio && hasEnAudio) return 'TR / EN'
    if (hasTrAudio) return 'TR Dublaj'
    if (hasTrSub) return 'TR Altyazı'
    if (hasEnAudio) return 'EN'
  }
  if (/dublaj/i.test(meta) && /altyaz[ıi]/i.test(meta)) return 'TR Dublaj / Altyazı'
  if (/dublaj/i.test(meta)) return 'TR Dublaj'
  if (/altyaz[ıi]/i.test(meta)) return 'TR Altyazı'
  return ''
}

function collectHeaders(raw) {
  const out = {}
  // `behaviorHints.proxyHeaders.request` first so the explicit `headers` field
  // wins where a bundle sets both — the dedicated field is the newer convention
  // and is the one the same bundle uses for the request it made itself.
  const stremio = raw.behaviorHints && raw.behaviorHints.proxyHeaders
  if (stremio && stremio.request && typeof stremio.request === 'object') {
    copyAllowedHeaders(stremio.request, out)
  }
  if (raw.headers && typeof raw.headers === 'object') {
    copyAllowedHeaders(raw.headers, out)
  }
  return out
}

function copyAllowedHeaders(source, into) {
  for (const [name, value] of Object.entries(source)) {
    if (typeof value !== 'string') continue
    const lower = name.toLowerCase()
    if (!HEADER_ALLOW_LIST.includes(lower)) continue
    // A header value containing CR or LF is header injection into a request the
    // Go proxy sends upstream. The Go side rejects it too; refusing it here too
    // means a malicious page cannot even get the value into our response.
    if (/[\r\n]/.test(value)) continue
    into[HEADER_CANONICAL[lower]] = value.slice(0, 1024)
  }
}

/**
 * normaliseStreams applies normaliseCandidate across one provider's result,
 * dedupes by URL, and caps the count.
 */
export function normaliseStreams(rawList, providerId, providerName) {
  if (!Array.isArray(rawList)) return []
  const seen = new Set()
  const out = []
  for (const raw of rawList) {
    const candidate = normaliseCandidate(raw, providerId, providerName)
    if (!candidate) continue
    if (seen.has(candidate.url)) continue
    seen.add(candidate.url)
    out.push(candidate)
    if (out.length >= MAX_CANDIDATES) break
  }
  return out
}

/**
 * sanitise turns a bundle's meta object into something JSON.stringify cannot
 * fail on.
 *
 * The bundle's metas come from scraping HTML, and some carry cheerio nodes,
 * functions or `undefined`-heavy structures. json.stringify already drops
 * functions and undefined properties, but it throws on a BigInt and on a cycle,
 * and a throw here would turn a successful scrape into a 500. Depth is capped
 * because a cycle otherwise recurses until the stack dies.
 */
export function sanitise(value, depth = 0, seen = new WeakSet()) {
  if (depth > 12) return null
  if (value === null) return null

  const type = typeof value
  if (type === 'string' || type === 'boolean') return value
  if (type === 'number') return Number.isFinite(value) ? value : null
  if (type === 'bigint') return value.toString()
  if (type === 'function' || type === 'symbol' || type === 'undefined') return undefined

  if (value instanceof Date) return value.toISOString()

  if (Array.isArray(value)) {
    const out = []
    for (const item of value) {
      const clean = sanitise(item, depth + 1, seen)
      // Array holes become null rather than shifting indices.
      out.push(clean === undefined ? null : clean)
    }
    return out
  }

  if (type === 'object') {
    if (seen.has(value)) return null
    seen.add(value)
    const out = {}
    for (const key of Object.keys(value)) {
      const clean = sanitise(value[key], depth + 1, seen)
      // `out[key] = clean` would be a prototype write for a scraped key named
      // `__proto__`: the assignment changes this object's prototype instead of
      // adding a property, which silently drops the value and can make
      // `JSON.stringify` emit nothing for it. defineProperty always creates an
      // own property, whatever the key spells.
      if (clean !== undefined) {
        Object.defineProperty(out, key, { value: clean, enumerable: true, writable: true, configurable: true })
      }
    }
    seen.delete(value)
    return out
  }

  return undefined
}
