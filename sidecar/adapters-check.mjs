// Proves the second stream adapter: a standard Stremio addon answering over HTTP.
//
// Run as its own process (`node sidecar/adapters-check.mjs`), in the style of
// guard-check.mjs and registry-check.mjs: same PASS/FAIL lines, same non-zero
// exit, and no network beyond a fixture server on 127.0.0.1.
//
// Separate from registry-check.mjs by ruling (see the Task 4 pre-dispatch audit):
// that file's fixture serves bundle source and this one serves JSON, so one file
// would need a route-kind switch for no gain.
//
// The guard is installed here for the same reason as in registry-check.mjs: with
// it off, a fixture on 127.0.0.1 is refused by the socket layer, and a check that
// skipped the guard would pass here and fail in the container.

import http from 'node:http'

import {
  adaptStremioStreams,
  addonStreamID,
  extractQuality,
  fetchAddonStreams,
  stremioStreamURL,
} from './src/adapters.js'
import { installFetchGuard } from './src/fetch-guard.js'
import { fanOutStreams } from './src/fanout.js'
import { normaliseStreams } from './src/normalize.js'

const quiet = { warn() {}, log() {}, info() {}, error() {} }

const IMDB = 'tt0133093' // The Matrix, for readability only.

function fixtureServer() {
  const routes = new Map()
  const requests = []
  const server = http.createServer((req, res) => {
    requests.push(req.url)
    const hit = routes.get(req.url)
    if (!hit) {
      res.writeHead(404, { 'content-type': 'text/html' })
      res.end('<html><body>Cloudflare</body></html>')
      return
    }
    res.writeHead(hit.status || 200, { 'content-type': hit.type || 'application/json' })
    res.end(typeof hit.body === 'string' ? hit.body : JSON.stringify(hit.body))
  })
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      resolve({ server, routes, requests, port: server.address().port })
    })
  })
}

const probes = {}

probes['discarded HTTP and oversize responses cancel without buffering'] = async () => {
  for (const status of [200, 302, 403, 404, 410, 500]) {
    let cancelled = 0
    let read = false
    await ask({ fetchImpl: async () => ({
      status,
      headers: new Headers({ 'content-length': '999999999' }),
      body: { async cancel() { cancelled++ } },
      async arrayBuffer() { read = true },
    }) })
    if (cancelled !== 1 || read) return 'unsafe discard for HTTP ' + status
  }
}

const fixture = await fixtureServer()
const base = `http://127.0.0.1:${fixture.port}`
const allowHosts = new Set(['127.0.0.1'])

installFetchGuard()

function ask(extra = {}) {
  return fetchAddonStreams({
    baseURL: base,
    mediaType: 'movie',
    imdb: IMDB,
    allowHosts,
    log: quiet,
    ...extra,
  })
}

// --- 1. a torrent and a YouTube reference are `empty`, not `failed` ----------

probes['an infoHash and a ytId stream are refused, and a url stream survives'] = async () => {
  // The distinction the brief spends a paragraph on: the addon WORKED. A
  // `failed` entry would make a healthy addon look broken on the operator's
  // panel, and an operator who stops trusting that list stops reading it.
  fixture.routes.set(`/stream/movie/${IMDB}.json`, {
    body: {
      streams: [
        { infoHash: 'abcdef0123456789abcdef0123456789abcdef01', name: 'Torrent 1080p' },
        { ytId: 'dQw4w9WgXcQ', name: 'YouTube' },
        // The case only the explicit check catches: a torrent that ALSO carries a
        // url. Without the infoHash check this entry would be adapted and offered
        // as a stream, and playing it would hand the player a torrent we cannot
        // seed. Measured against the naive version: a probe with no url on the
        // torrent entry passed whether or not the infoHash check existed, because
        // the missing-url rule dropped it either way.
        { infoHash: 'fedcba9876543210fedcba9876543210fedcba98', url: 'https://cdn.example/torrent.m3u8' },
        { url: 'https://cdn.example/x.m3u8', name: '1080p', behaviorHints: { notWebReady: true } },
      ],
    },
  })

  const answer = await ask()
  if (answer.error) return `the request failed: ${answer.error}`
  if (answer.dead) return 'a 200 answer was classified as a dead route'
  if (answer.raws.length !== 1) return `kept ${answer.raws.length} candidates, want 1`
  if (answer.refused !== 3) return `refused ${answer.refused}, want 3 (two torrents and the ytId)`
  if (answer.raws[0].url !== 'https://cdn.example/x.m3u8') {
    return `the surviving candidate is ${answer.raws[0].url}`
  }
  // Normalising the adapted entries proves they are shaped like a bundle's, which
  // is what lets one normaliser and one Go contract serve both adapters.
  const normalised = normaliseStreams(answer.raws, '9-stream', 'Addon A')
  if (normalised.length !== 1) return `the normaliser kept ${normalised.length} of 1`
  if (normalised[0].provider_name !== 'Addon A') {
    return `provider_name was ${JSON.stringify(normalised[0].provider_name)}`
  }
  return null
}

// --- 2. a dead route is detected once, and reported as `empty` --------------

probes['a 404 /stream route is reported dead rather than failed'] = async () => {
  // Some manifests advertise "stream" in resources[] while answering 404 HTML
  // on /stream/...; retrying that on every title would waste the request budget.
  fixture.routes.delete(`/stream/movie/${IMDB}.json`)
  const before = fixture.requests.length
  const answer = await ask()
  if (answer.error) return `a 404 was reported as an error: ${answer.error}`
  if (!answer.dead) return 'a 404 was not classified as a dead route'
  if (fixture.requests.length !== before + 1) return 'the dead route was requested more than once'
  return null
}

// --- 3. no imdb id means the adapter is not asked at all ---------------------

probes['a request with no imdb id does not reach the network'] = async () => {
  fixture.routes.set(`/stream/movie/${IMDB}.json`, { body: { streams: [] } })
  const before = fixture.requests.length
  const answer = await ask({ imdb: '' })
  if (!answer.notAsked) return `expected notAsked, got ${JSON.stringify(answer)}`
  if (fixture.requests.length !== before) return 'the adapter made a request it could not address'
  return null
}

// --- 4. the series id shape --------------------------------------------------

probes['a series episode is spelled tt:id:season:episode and a film is bare'] = async () => {
  if (addonStreamID(IMDB, 'movie', 0, 0) !== IMDB) return 'a film id is not the bare imdb id'
  const episode = addonStreamID(IMDB, 'series', 1, 2)
  if (episode !== `${IMDB}:1:2`) return `a series id was ${episode}`
  // A series with no numbers still gets a legal id rather than a bare one: an
  // addon that receives `tt123` for a series answers a whole-show list, which
  // would be reported against the wrong episode.
  if (addonStreamID(IMDB, 'series', 0, 0) !== `${IMDB}:1:1`) {
    return `a series id without numbers was ${addonStreamID(IMDB, 'series', 0, 0)}`
  }
  const special = addonStreamID(IMDB, 'series', 0, 3)
  if (special !== `${IMDB}:0:3`) return `a special was spelled ${special}`
  if (addonStreamID('nope', 'movie', 0, 0) !== '') return 'a non-imdb id was accepted'
  if (addonStreamID('', 'movie', 0, 0) !== '') return 'an empty id was accepted'
  return null
}

// --- 5. the URL is joined under the base, never onto the manifest filename --

probes['the stream URL is joined under the base and cannot escape it'] = async () => {
  const built = stremioStreamURL('https://addon.example', 'movie', IMDB)
  if (built.url !== `https://addon.example/stream/movie/${IMDB}.json`) {
    return `the joined URL was ${built.url}`
  }
  // The measured trap: a base that still ends in the manifest filename produces
  // "…/manifest.json/stream/movie/…", which no addon serves. Go's BaseURL strips
  // it, and this check pins the shape the sidecar expects from that.
  const withSlash = stremioStreamURL('https://h.example/addon/', 'series', `${IMDB}:1:2`)
  if (withSlash.url !== `https://h.example/addon/stream/series/${encodeURIComponent(`${IMDB}:1:2`)}.json`) {
    return `a base with a trailing slash produced ${withSlash.url}`
  }
  if (!stremioStreamURL('', 'movie', IMDB).error) return 'an empty base was accepted'
  return null
}

// --- 6. quality is extracted from free text, not passed through -------------

probes['a quality is extracted from the addon free text rather than passed through'] = async () => {
  // The Go ranking reads the LEADING number of `quality`. An addon's `name` is
  // prose ("Turkish Subtitled | 1080p | HLS"), and handing that through would rank
  // it below every measured quality — the same failure "4K UHD" caused on the
  // bundle path.
  const cases = [
    [{ name: 'Turkish Subtitled | 1080p | HLS' }, '1080p'],
    [{ title: '720p WEB-DL' }, '720p'],
    [{ name: '4K UHD' }, '4K'],
    [{ name: 'Stream' }, ''],
    [{}, ''],
  ]
  for (const [stream, want] of cases) {
    const got = extractQuality(stream)
    if (got !== want) return `${JSON.stringify(stream)} gave ${JSON.stringify(got)}, want ${JSON.stringify(want)}`
  }
  return null
}

// --- 7. an addon that answers junk is an error, and the text is not the URL --

probes['a non-JSON answer is a fixed error string'] = async () => {
  fixture.routes.set(`/stream/movie/${IMDB}.json`, { body: '<html>not json</html>', type: 'text/html' })
  const answer = await ask()
  if (!answer.error) return `a non-JSON answer produced ${JSON.stringify(answer)}`
  if (answer.error !== 'stream request failed') return `the error text was ${JSON.stringify(answer.error)}`
  return null
}

probes['a 500 is an error and a 403 is a dead route'] = async () => {
  fixture.routes.set(`/stream/movie/${IMDB}.json`, { status: 500, body: 'boom' })
  const server = await ask()
  if (server.error !== 'stream request failed') return `a 500 produced ${JSON.stringify(server)}`

  fixture.routes.set(`/stream/movie/${IMDB}.json`, { status: 403, body: 'blocked' })
  const forbidden = await ask()
  if (!forbidden.dead) return `a 403 produced ${JSON.stringify(forbidden)}`
  return null
}

// --- 8. an adapted entry keeps the headers the addon requires ---------------

probes['behaviorHints.proxyHeaders.request survives adaptation'] = async () => {
  // Some addons only answer with a Referer. Losing it here would produce a
  // candidate that looks valid and 403s at the CDN, with nothing to explain it.
  const { raws } = adaptStremioStreams([
    {
      url: 'https://cdn.example/y.m3u8',
      behaviorHints: { proxyHeaders: { request: { Referer: 'https://addon.example/', 'X-Ignored': 'nope' } } },
    },
  ])
  if (raws.length !== 1) return `adapted ${raws.length} of 1`
  const headers = raws[0].behaviorHints?.proxyHeaders?.request || {}
  if (headers.Referer !== 'https://addon.example/') return 'the required Referer was dropped'
  const normalised = normaliseStreams(raws, '9-stream', 'Addon A')
  if (normalised[0]?.headers?.Referer !== 'https://addon.example/') {
    return `the normaliser kept headers ${JSON.stringify(normalised[0]?.headers)}`
  }
  if (normalised[0]?.headers?.['X-Ignored']) return 'a header outside the allow-list survived'
  return null
}

probes['fanOutStreams carries the registry display name onto every candidate'] = async () => {
  // The join that actually ships: server.js passes `nameOf: (p) => p.name`, and a
  // break in that one line would leave Display empty for EVERY row while every
  // other probe here still passed (measured — an earlier version of this file
  // called normaliseStreams directly and could not see the break at all).
  const { streams } = await fanOutStreams({
    pool: [
      { id: '12-provider-a', name: 'Provider A' },
      // No name: the fallback is the render site's job, so an empty string is the
      // correct wire value here.
      { id: '13-provider-b' },
    ],
    // Distinct URLs per provider: fanOutStreams collapses duplicates across the
    // whole pool, so one shared URL would leave only the first provider's row and
    // make this probe unable to see the second one at all.
    call: async (provider) => [{ url: `https://cdn1.example/${provider.id}.m3u8`, quality: '720p' }],
    nameOf: (provider) => provider.name,
    perProviderMs: 1000,
    totalMs: 2000,
    earlyStop: 8,
  })
  const byProvider = Object.fromEntries(streams.map((s) => [s.provider, s]))
  if (byProvider['12-provider-a']?.provider_name !== 'Provider A') {
    return `provider_name = ${JSON.stringify(byProvider['12-provider-a']?.provider_name)}, want "Provider A"`
  }
  if (byProvider['13-provider-b']?.provider_name !== '') {
    return `an unnamed provider got ${JSON.stringify(byProvider['13-provider-b']?.provider_name)}`
  }
  if (byProvider['12-provider-a']?.provider !== '12-provider-a') {
    return `the working key was rewritten to ${byProvider['12-provider-a']?.provider}`
  }
  return null
}

probes['multiline rich quality and language strings normalise cleanly'] = async () => {
  const { normaliseCandidate } = await import('./src/normalize.js')
  const rich = normaliseCandidate(
    {
      url: 'https://cdn1.example/master.m3u8',
      quality: 'Ses: 🇹🇷 / 🇬🇧  •  Altyazı: 🇹🇷\n1080p • H.264 • 5.0 Mbps',
      format: 'hls',
    },
    '3-provider-a',
    'Provider A',
  )
  if (!rich || rich.quality !== '1080p' || rich.lang !== 'TR Dublaj / Altyazı') {
    return `rich multiline quality mis-normalised: ${JSON.stringify(rich)}`
  }
  const rich4k = normaliseCandidate(
    {
      url: 'https://cdn1.example/4k.m3u8',
      quality: 'Ses: 🇬🇧  •  Altyazı: 🇹🇷\n4K • H.265',
      isHls: true,
    },
    '3-provider-b',
    'Provider B',
  )
  if (!rich4k || rich4k.quality !== '4K' || rich4k.lang !== 'TR Altyazı') {
    return `rich 4K quality mis-normalised: ${JSON.stringify(rich4k)}`
  }
  const cases = [
    ['1080p · 1918×802', '1080p'],
    ['1080p · 1920×800', '1080p'],
    ['1918×802', '1080p'],
    ['1280×536', '720p'],
    ['3840x1600', '4K'],
    ['1080p · Otomatik', '1080p · Otomatik'],
  ]
  for (const [input, want] of cases) {
    const got = normaliseCandidate({ url: 'https://cdn1.example/v.m3u8', quality: input, format: 'hls' }, '1-provider-a', 'Provider A')
    if (!got || got.quality !== want) {
      return `quality ${JSON.stringify(input)} normalised to ${JSON.stringify(got?.quality)}, want ${JSON.stringify(want)}`
    }
  }
  return null
}

// --- run --------------------------------------------------------------------

let failed = 0
for (const [name, probe] of Object.entries(probes)) {
  let problem
  try {
    problem = await probe()
  } catch (e) {
    problem = `threw: ${e && e.message ? e.message : e}`
  }
  if (problem) {
    failed++
    console.log(`FAIL  adapters  ${name}: ${problem}`)
  } else {
    console.log(`PASS  adapters  ${name}`)
  }
}

fixture.server.close()
process.exit(failed === 0 ? 0 : 1)
