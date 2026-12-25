// The second way a manifest can supply streams.
//
// A bundle is a file this process requires and calls. A standard Stremio addon
// is an HTTP route that answers JSON:
//
//   GET {base}/stream/{type}/{id}.json -> {streams:[{url, name?, title?, behaviorHints?}]}
//
// with `type` being movie|series and a series id spelled `tt123:1:2`. Some
// manifests advertise `resources:["stream"]` while serving only extension
// bundles and answering 403/404 on `/stream/...`. This module handles live
// HTTP addons and marks dead advertised routes as inactive until the next sync.
//
// Everything here is bounded and guarded exactly like bundle-loader.js, because
// the URL comes from an operator-supplied manifest: every redirect hop is
// re-checked by the policy, the exchange runs inside the socket exemption for the
// allow-listed host, and the body is read under a cap.

import { assertFetchable, runWithConnectExemption } from './fetch-guard.js'

/** MAX_ADAPTER_BYTES caps one stream answer. Forty candidates is a few KiB. */
const MAX_ADAPTER_BYTES = 1024 * 1024

/** MAX_REDIRECTS mirrors bundle-loader.js and fetch-guard.js. */
const MAX_REDIRECTS = 5

const REDIRECT_STATUSES = new Set([301, 302, 303, 307, 308])

/**
 * ADAPTER_TIMEOUT_MS bounds one addon request.
 *
 * The fan-out's own deadline races the promise, but a race does not close the
 * socket: the fetch would keep the connection (and the memory behind it) until
 * the remote side gave up. An AbortSignal is what actually ends it, and it has to
 * be shorter than the fan-out's 20 s per-provider deadline so this path reports
 * a timeout through the same machinery as a bundle.
 */
const ADAPTER_TIMEOUT_MS = 15 * 1000

/**
 * addonStreamType maps this project's media type onto a Stremio addon's.
 *
 * Anime has no Stremio equivalent — it is TV in TMDB's model, exactly as
 * BUNDLE_MEDIA_TYPE treats it in server.js.
 */
export function addonStreamType(mediaType) {
  return mediaType === 'movie' ? 'movie' : 'series'
}

/**
 * addonStreamID spells the id an addon expects.
 *
 * A film is the bare imdb id; a series episode appends `:season:episode`. The
 * episode numbers are required, not optional: `tt123:1:2` is the documented form
 * and an addon that receives `tt123` for a series answers a whole-show list, which
 * would be reported against the wrong episode.
 *
 * Season 0 is the specials and stays 0; only a request with no numbers at all
 * reads as the first episode.
 *
 * Returns '' when there is no imdb id, and the caller must then not ask at all.
 * Resolving a TMDB id to an imdb one is P7's `/find` mapping; doing it here would
 * put a TMDB round trip on the stream path, once per provider per fan-out.
 */
export function addonStreamID(imdb, mediaType, season, episode) {
  const bare = String(imdb || '').trim()
  if (!/^tt[0-9]+$/.test(bare)) return ''
  if (mediaType === 'movie') return bare
  const specials = (season | 0) === 0 && (episode | 0) > 0
  return `${bare}:${specials ? 0 : Math.max(1, season | 0)}:${Math.max(1, episode | 0)}`
}

/**
 * stremioStreamURL builds one addon route under a manifest's base_url.
 *
 * The base is the manifest's own directory with the manifest file removed — what
 * internal/manifests.BaseURL produces — so `{base}/stream/…` is joined as a
 * relative path. A base that ends in the manifest filename would otherwise
 * produce `…/manifest.json/stream/movie/tt1.json`, which no addon serves.
 *
 * Returns `{error}` rather than throwing: one malformed manifest must cost one
 * provider, not the whole fan-out.
 */
export function stremioStreamURL(baseURL, type, id) {
  const base = String(baseURL || '').trim()
  if (!base) return { error: 'invalid addon base URL' }
  if (!id) return { error: 'no imdb id for this title' }

  let joined
  try {
    const root = new URL(base.endsWith('/') ? base : `${base}/`)
    joined = new URL(`stream/${type}/${encodeURIComponent(id)}.json`, root)
    if (joined.origin !== root.origin || !joined.pathname.startsWith(root.pathname)) {
      // The id is already `encodeURIComponent`-ed, so a literal "../" cannot be
      // built from it; this check is what catches a base whose path is odd.
      return { error: 'invalid addon base URL' }
    }
  } catch {
    return { error: 'invalid addon base URL' }
  }
  return { url: joined.href }
}

/**
 * extractQuality pulls a pixel label out of an addon's free-text stream name.
 *
 * A Stremio stream carries no quality field: `name` and `title` are prose, often
 * "1080p" and often "Turkish Subtitled | 1080p | HLS". The Go side ranks on the
 * LEADING number of `quality` (qualityRank), so handing it the whole label would
 * rank "Turkish 1080p" below every measured quality — the exact failure the
 * "4K UHD" measurement produced on the bundle path. The labelled token is
 * therefore extracted rather than the string passed through.
 *
 * No label and no recognised token means '', which the ranking treats as "the
 * provider made no promise" — never a guess.
 */
export function extractQuality(stream) {
  for (const field of [stream?.name, stream?.title]) {
    if (typeof field !== 'string') continue
    const match = /\b(\d{3,4})p\b/i.exec(field) || /\b(4K|2K|UHD|QHD)\b/i.exec(field)
    if (match) return match[0]
  }
  return ''
}

/**
 * adaptStremioStreams converts an addon's streams[] into the shape the existing
 * normaliser already understands.
 *
 * Two kinds of entry are REFUSED rather than converted:
 *
 *   - `infoHash` (a torrent) and `ytId` (a YouTube reference). Neither is a media
 *     URL this server may fetch, and a torrent would need a peer client we do not
 *     have. The addon is not broken — it answered — so this is reported as
 *     `empty`, never as `failed`: a healthy addon that offers torrents would
 *     otherwise appear broken on the operator's panel and stop being trusted.
 *   - anything with no `url` at all, for the same reason (an external player
 *     reference we cannot proxy).
 *
 * `refused` counts what was dropped, so the caller can log one line and a check
 * can prove the drop happened rather than never having been reached.
 *
 * @returns {{raws: object[], refused: number}}
 */
export function adaptStremioStreams(list) {
  const raws = []
  let refused = 0
  for (const stream of Array.isArray(list) ? list : []) {
    if (!stream || typeof stream !== 'object' || Array.isArray(stream)) {
      refused++
      continue
    }
    if (typeof stream.infoHash === 'string' || typeof stream.ytId === 'string') {
      refused++
      continue
    }
    if (typeof stream.url !== 'string' || stream.url.trim() === '') {
      refused++
      continue
    }
    // Spread first so `behaviorHints` (where an addon puts required request
    // headers) survives to the normaliser, which reads it. `quality` is set last
    // so an addon's own bogus `quality` field cannot outrank the extracted label.
    raws.push({ ...stream, quality: extractQuality(stream) })
  }
  return { raws, refused }
}

/**
 * fetchAddonStreams performs one addon request and returns adapted raw candidates.
 *
 * Returns one of:
 *   `{raws, refused}`      — the addon answered
 *   `{notAsked}`           — no imdb id, so this addon cannot be addressed
 *   `{dead: true}`         — 404/410: the manifest advertises a route it does not
 *                            serve. The caller disables the adapter for this
 *                            manifest until the next registry sync, because
 *                            retrying it on every fan-out is a guaranteed-failing
 *                            round trip per title.
 *   `{error}`              — transport, status or parse failure. A fixed string,
 *                            never the URL or the body: both can carry tokens.
 *
 * The full text goes to `log`, which is where it belongs and where this service's
 * other diagnostics live.
 */
export async function fetchAddonStreams({
  baseURL,
  mediaType,
  imdb,
  season,
  episode,
  allowHosts,
  fetchImpl,
  log = console,
  timeoutMs = ADAPTER_TIMEOUT_MS,
}) {
  const id = addonStreamID(imdb, mediaType, season, episode)
  if (!id) return { notAsked: true }

  const built = stremioStreamURL(baseURL, addonStreamType(mediaType), id)
  if (built.error) return { error: 'stream request failed' }

  const hosts = allowHosts || new Set()
  const fetchFn = fetchImpl || globalThis.fetch
  const signal = AbortSignal.timeout(timeoutMs)

  return runWithConnectExemption(hosts, async () => {
    let current = built.url
    for (let hop = 0; hop <= MAX_REDIRECTS; hop++) {
      try {
        await assertFetchable(current, { allowHosts: hosts })
      } catch (e) {
        log.warn(`addon request refused by the fetch policy at hop ${hop}: ${e && e.message}`)
        return { error: 'stream request failed' }
      }

      let response
      try {
        response = await fetchFn(current, {
          redirect: 'manual',
          signal,
          headers: { accept: 'application/json' },
        })
      } catch (e) {
        log.warn(`addon request failed at hop ${hop}: ${e && e.message}`)
        return { error: 'stream request failed' }
      }

      if (REDIRECT_STATUSES.has(response.status)) {
        const location = response.headers.get('location')
        await response.body?.cancel().catch(() => {})
        if (!location) return { error: 'stream request failed' }
        try {
          current = new URL(location, current).href
        } catch {
          return { error: 'stream request failed' }
        }
        continue
      }

      // 404/410/403 mean "this manifest does not serve this route" (e.g. a
      // manifest declaring `resources:["stream"]` whose /stream path returns
      // 404 or 403 HTML), not a transient transport failure.
      if (response.status === 404 || response.status === 410 || response.status === 403) {
        await response.body?.cancel().catch(() => {})
        return { dead: true }
      }
      if (response.status < 200 || response.status >= 300) {
        await response.body?.cancel().catch(() => {})
        log.warn(`addon request answered HTTP ${response.status}`)
        return { error: 'stream request failed' }
      }

      const read = await readCapped(response, MAX_ADAPTER_BYTES)
      if (read.error) {
        log.warn(`addon answer too large or unreadable: ${read.error}`)
        return { error: 'stream request failed' }
      }

      let parsed
      try {
        parsed = JSON.parse(Buffer.from(read.bytes).toString('utf8'))
      } catch (e) {
        // `e.message` from JSON.parse quotes a fragment of the body, not the URL;
        // still logged rather than returned, so no body content reaches a response.
        log.warn(`addon answer was not JSON: ${e && e.message}`)
        return { error: 'stream request failed' }
      }
      const streams = parsed && Array.isArray(parsed.streams) ? parsed.streams : []
      return adaptStremioStreams(streams)
    }
    log.warn(`addon request exceeded ${MAX_REDIRECTS} redirects`)
    return { error: 'stream request failed' }
  })
}

/**
 * readCapped reads a response body under a hard limit, enforced WHILE reading.
 *
 * Same shape as bundle-loader.js's, and deliberately not shared with it: that one
 * is tuned for a bundle download and this one for a JSON answer, and a shared
 * helper with two callers and two size limits would need a parameter for the only
 * thing that differs. Duplicating eleven lines beats a parameter that exists to
 * serve one caller.
 */
async function readCapped(response, limit) {
  const declared = Number(response.headers.get('content-length'))
  if (Number.isFinite(declared) && declared > limit) {
    await response.body?.cancel().catch(() => {})
    return { error: `declared ${declared} bytes exceeds ${limit}` }
  }
  if (!response.body || typeof response.body.getReader !== 'function') {
    const buf = Buffer.from(await response.arrayBuffer())
    if (buf.length > limit) return { error: `body is ${buf.length} bytes, over ${limit}` }
    return { bytes: buf }
  }
  const reader = response.body.getReader()
  const chunks = []
  let total = 0
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      total += value.length
      if (total > limit) {
        await reader.cancel().catch(() => {})
        return { error: `body exceeded ${limit} bytes` }
      }
      chunks.push(Buffer.from(value))
    }
  } catch (e) {
    return { error: e && e.message ? e.message : String(e) }
  }
  return { bytes: Buffer.concat(chunks) }
}
