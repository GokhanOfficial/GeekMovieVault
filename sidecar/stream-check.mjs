// Proves the NDJSON stream route: lines arrive one provider at a time, in the
// order the providers resolve, and every path ends with `done`.
//
// Run as its own process (`node sidecar/stream-check.mjs`), the same PASS/FAIL
// style as the other checks, no network beyond a fixture server on 127.0.0.1.
//
// Driven through `createApp` and a real HTTP request, because the properties that
// matter here are about the SOCKET: that bytes are written before the fan-out
// finishes, that a provider that answers nothing removes a row instead of
// leaving it hanging, and that `done` arrives even when the client goes away. A
// probe that called `fanOutStreaming` directly would test none of those.

import http from 'node:http'
import { fanOutStreams } from './src/fanout.js'
import { fanOutStreaming } from './src/fanout-stream.js'

import { installFetchGuard, runWithConnectExemption } from './src/fetch-guard.js'
import { createApp } from './src/server.js'
import { buildRegistry } from './src/sync.js'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const quiet = { warn() {}, log() {}, info() {}, error() {} }

/**
 * bundle builds a CommonJS fixture bundle whose getStreams body is `body`.
 *
 * Kept local to this file rather than shared with registry-check.mjs: the two
 * differ in what they return (this one must accept an async body so a provider
 * can be made slow), and a shared helper with a one-line difference is worse than
 * a duplicated ten.
 */
function bundle(name, body) {
  return `
module.exports = {
  getStreams: async () => {
    const rows = await (async () => { ${body} })()
    return rows.map((r) => ({ provider: ${JSON.stringify(name)}, ...r }))
  }
}
`
}

const probes = {}

probes['disconnect releases workers waiting on a stalled bundle'] = async () => {
  const controller = new AbortController()
  const run = fanOutStreaming({
    signal: controller.signal, pool: [{ id: 'slow' }], call: () => new Promise(() => {}),
    perProviderMs: 20000, totalMs: 30000, onEvent: () => true,
  })
  controller.abort()
  const result = await Promise.race([run, new Promise(resolve => setTimeout(resolve, 200))])
  if (!result || result.failed.length) return 'disconnect delayed or reported as a failure'
}

probes['budget reports every in-flight provider once before returning partial results'] = async () => {
  const events = []
  let finish
  const pending = new Promise((resolve) => { finish = resolve })
  const timer = setTimeout(() => finish([]), 1000)
  const result = await fanOutStreaming({
    pool: [{ id: 'a' }, { id: 'b' }],
    call: () => pending,
    totalMs: 15,
    perProviderMs: 500,
    onEvent: (event) => events.push(event),
  })
  clearTimeout(timer)
  const failures = events.filter((e) => e.t === 'failed' && e.error === 'cut off: budget')
  const count = events.length
  finish([])
  await new Promise((resolve) => setImmediate(resolve))
  if (result.cutOff !== 'budget' || result.failed.length !== 2 ||
      failures.map((e) => e.provider).sort().join() !== 'a,b' || events.length !== count) {
    return 'incomplete or late budget events: ' + JSON.stringify(events)
  }
}

installFetchGuard()

const rootDir = await mkdtemp(join(tmpdir(), 'stream-check-'))
const configPath = join(rootDir, 'config.json')
await writeFile(configPath, JSON.stringify({ api_keys: { tmdb: 'fixture-not-a-real-key' } }))

/**
 * startApp builds a registry from inline bundle sources and serves the real route
 * table. Returns the URL and a stop function.
 */
async function startApp(providers, routes) {
  const built = await buildRegistry({
    manifests: [
      {
        id: '70',
        base_url: 'http://127.0.0.1:1/', // never fetched: every bundle is already routed
        enabled: true,
        providers,
      },
    ],
    source: 'panel',
    allowHosts: new Set(['127.0.0.1']),
    rootDir,
    configPath,
    log: quiet,
    fetchImpl: async (url) => {
      const hit = routes.get(url.replace(/^http:\/\/127\.0\.0\.1:1/, ''))
      if (!hit) return new Response('missing', { status: 404 })
      return new Response(hit, { status: 200, headers: { 'content-type': 'text/javascript' } })
    },
  })

  const app = createApp({ registry: built.registry, log: quiet, configPath, rootDir })
  const server = http.createServer((req, res) => {
    app(req, res).catch(() => res.destroy())
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    stop: () => new Promise((resolve) => server.close(resolve)),
    registry: built.registry,
  }
}

/**
 * collect streams the NDJSON response, recording the wall time each line arrived.
 *
 * The timings are the point: comparing the parsed events as a list at the end
 * would pass against an implementation that buffered the whole body and wrote it
 * once, which is exactly the failure the phase exists to prevent.
 */
function collect(url, body, { onEvent } = {}) {
  return runWithConnectExemption(['127.0.0.1'], () =>
    new Promise((resolve, reject) => {
      const started = Date.now()
      const events = []
      const payload = JSON.stringify(body)
      const req = http.request(
        `${url}/streams/stream`,
        {
          method: 'POST',
          headers: { 'content-type': 'application/json', 'content-length': Buffer.byteLength(payload) },
        },
        (res) => {
          let buffer = ''
          res.setEncoding('utf8')
          res.on('data', (chunk) => {
            buffer += chunk
            let index
            while ((index = buffer.indexOf('\n')) >= 0) {
              const line = buffer.slice(0, index)
              buffer = buffer.slice(index + 1)
              if (line.trim() === '') continue
              const event = JSON.parse(line)
              event._at = Date.now() - started
              events.push(event)
              if (onEvent) onEvent(event, req)
            }
          })
          res.on('end', () => resolve({ status: res.statusCode, headers: res.headers, events }))
          res.on('error', reject)
        }
      )
      req.on('error', reject)
      req.end(payload)
    })
  )
}

// --- 1. `ready` is first, and it carries the pool ---

probes['the first line is ready and it describes the pool'] = async () => {
  const routes = new Map()
  routes.set('/a.js', bundle('alpha', "await new Promise(r=>setTimeout(r,150)); return [{ quality:'1080p', url:'https://cdn.example/a.m3u8' }]"))
  routes.set('/b.js', bundle('beta', "return [{ quality:'720p', url:'https://cdn.example/b.mp4' }]"))
  const app = await startApp(
    [
      { id: 'alpha', filename: 'a.js', categories: ['movie'], name: 'Alpha' },
      { id: 'beta', filename: 'b.js', categories: ['movie'], name: 'Beta' },
    ],
    routes
  )
  try {
    const { status, headers, events } = await collect(app.url, { id: '603', type: 'movie' })
    if (status !== 200) return `HTTP ${status}`
    if (!String(headers['content-type']).startsWith('application/x-ndjson')) {
      return `Content-Type is ${headers['content-type']}`
    }
    if (headers['x-accel-buffering'] !== 'no') return `X-Accel-Buffering is ${headers['x-accel-buffering']}`
    if (headers['cache-control'] !== 'no-store') return `Cache-Control is ${headers['cache-control']}`

    const ready = events[0]
    if (!ready || ready.t !== 'ready') return `the first event is ${JSON.stringify(ready)}`
    if (!ready.request_id) return 'ready carries no request_id'
    if (ready.total !== 2) return `ready.total is ${ready.total}`
    const keys = ready.providers.map((p) => p.key)
    if (!keys.includes('70-alpha') || !keys.includes('70-beta')) return `providers are ${keys}`
    const filtered = await collect(app.url, { id: '603', type: 'movie', exclude: ['70-alpha'] })
    if (filtered.events[0].total !== 1 || filtered.events.some(e => e.provider === '70-alpha')) return 'quarantined provider ran'
    const display = Object.fromEntries(ready.providers.map((p) => [p.key, p.display]))
    if (display['70-alpha'] !== 'Alpha') return `the display name is ${display['70-alpha']}`
    return null
  } finally {
    await app.stop()
  }
}

// --- 2. lines arrive as providers settle, and `done` closes the stream ---

probes['each provider is announced and answered separately, and done closes'] = async () => {
  const routes = new Map()
  // Slow first in POOL order, fast second: if the route waited for the whole pool
  // the fast one's `source` would arrive at the same instant as everything else.
  routes.set('/slow.js', bundle('slow', "await new Promise(r=>setTimeout(r,400)); return [{ quality:'1080p', url:'https://cdn.example/slow.m3u8' }]"))
  routes.set('/fast.js', bundle('fast', "return [{ quality:'720p', url:'https://cdn.example/fast.mp4' }]"))
  const app = await startApp(
    [
      { id: 'slow', filename: 'slow.js', categories: ['movie'], name: 'Slow' },
      { id: 'fast', filename: 'fast.js', categories: ['movie'], name: 'Fast' },
    ],
    routes
  )
  try {
    const { events } = await collect(app.url, { id: '603', type: 'movie' })

    const kinds = events.map((e) => e.t)
    if (kinds[0] !== 'ready') return `the first event is ${kinds[0]}`
    if (kinds[kinds.length - 1] !== 'done') return `the last event is ${kinds[kinds.length - 1]}`

    const started = events.filter((e) => e.t === 'started').map((e) => e.provider)
    if (started.length !== 2) return `started events: ${started}`

    const sources = events.filter((e) => e.t === 'source')
    if (sources.length !== 2) return `source events: ${sources.length}`
    const fast = sources.find((e) => e.provider === '70-fast')
    const slow = sources.find((e) => e.provider === '70-slow')
    if (!fast || !slow) return `sources are ${sources.map((s) => s.provider)}`

    // The progressive property, measured: the fast provider's row must arrive
    // substantially before the slow one's, not in one batch at the end.
    const gap = slow._at - fast._at
    if (gap < 200) {
      return `the fast source arrived ${gap}ms before the slow one, so the body was buffered`
    }
    // And a `source` event carries the display name the UI renders.
    if (fast.provider_name !== 'Fast') return `provider_name is ${fast.provider_name}`
    // The URL and headers are present because Go is this route's only client.
    if (!fast.url) return 'a source event carries no url, so Go cannot build a candidate'

    const done = events[events.length - 1]
    if (done.count !== 2) return `done.count is ${done.count}`
    // elapsed_ms is the scan's own duration, and the slow provider takes 400 ms.
    // A hard-coded 0 would pass every other assertion here while telling the UI
    // every scan was instant.
    if (!(done.elapsed_ms >= 350)) return `done.elapsed_ms is ${done.elapsed_ms}, want the scan's real duration`
    if (done.providers_with_sources !== 2) return `done.providers_with_sources is ${done.providers_with_sources}`
    if (done.cut_off !== null) return `done.cut_off is ${done.cut_off}`
    return null
  } finally {
    await app.stop()
  }
}

// --- 3. a provider that answers nothing emits `empty`, not a hanging row ---

probes['a provider with no candidates emits empty and is removed from the map'] = async () => {
  const routes = new Map()
  routes.set('/none.js', bundle('none', 'return []'))
  routes.set('/some.js', bundle('some', "return [{ quality:'1080p', url:'https://cdn.example/some.m3u8' }]"))
  const app = await startApp(
    [
      { id: 'none', filename: 'none.js', categories: ['movie'], name: 'None' },
      { id: 'some', filename: 'some.js', categories: ['movie'], name: 'Some' },
    ],
    routes
  )
  try {
    const { events } = await collect(app.url, { id: '603', type: 'movie' })
    const empty = events.filter((e) => e.t === 'empty').map((e) => e.provider)
    if (empty.length !== 1) return `empty events: ${JSON.stringify(empty)}`
    if (empty[0] !== '70-none') return `empty named ${empty[0]}`
    // The provider that answered with nothing must NOT also appear as a source.
    if (events.some((e) => e.t === 'source' && e.provider === '70-none')) {
      return 'a provider with no candidates still emitted a source'
    }
    const done = events[events.length - 1]
    if (done.count !== 1) return `done.count is ${done.count}`
    if (done.providers_with_sources !== 1) return `done.providers_with_sources is ${done.providers_with_sources}`
    return null
  } finally {
    await app.stop()
  }
}

// --- 4. a bundle that throws is one `failed` event with a fixed string ---

probes['a throwing bundle is one failed event whose text is one of the constants'] = async () => {
  const routes = new Map()
  routes.set('/boom.js', "module.exports = { getStreams: async () => { throw new Error('could not fetch https://cdn.example/x.m3u8?token=LEAKED-SECRET') } }")
  const app = await startApp([{ id: 'boom', filename: 'boom.js', categories: ['movie'] }], routes)
  try {
    const { events } = await collect(app.url, { id: '603', type: 'movie' })
    const wire = JSON.stringify(events)
    if (wire.includes('LEAKED-SECRET')) return 'the stream leaked a bundle error message'
    const failed = events.filter((e) => e.t === 'failed')
    if (failed.length !== 1) return `failed events: ${JSON.stringify(failed)}`
    if (failed[0].error !== 'provider failed') return `the error text is ${JSON.stringify(failed[0].error)}`
    if (failed[0].provider !== '70-boom') return `the failed provider is ${failed[0].provider}`
    const done = events[events.length - 1]
    if (done.partial !== true) return `done.partial is ${done.partial}`
    return null
  } finally {
    await app.stop()
  }
}

// --- 5. a body that fails validation answers JSON with a real status ---

probes['an invalid body answers a JSON error before any bytes of stream'] = async () => {
  const routes = new Map()
  routes.set('/a.js', bundle('alpha', 'return []'))
  const app = await startApp([{ id: 'alpha', filename: 'a.js', categories: ['movie'] }], routes)
  try {
    const { status, headers, events } = await collect(app.url, { id: 'tmdb:movie:603', type: 'movie' })
    // The rule: never "200 then close", which the client cannot tell from an
    // empty pool. The status has to be a real error.
    if (status !== 400) return `HTTP ${status}, want 400`
    if (String(headers['content-type']).startsWith('application/x-ndjson')) {
      return `Content-Type is ${headers['content-type']}, so headers were already committed`
    }
    if (events.length !== 0) return `it wrote ${events.length} NDJSON events anyway`
    return null
  } finally {
    await app.stop()
  }
}

// --- 6. a client that goes away still gets `done` semantics on the server ---

probes['a closed client stops new providers without wedging the route'] = async () => {
  const routes = new Map()
  // Five slow providers: with concurrency 6 the first wave starts at once, so the
  // observable claim is only that the route finishes and does not throw.
  for (let i = 0; i < 5; i++) {
    routes.set(`/p${i}.js`, bundle(`p${i}`, "await new Promise(r=>setTimeout(r,300)); return []"))
  }
  const providers = Array.from({ length: 5 }, (_, i) => ({
    id: `p${i}`,
    filename: `p${i}.js`,
    categories: ['movie'],
  }))
  const app = await startApp(providers, routes)
  try {
    // Abort as soon as `ready` arrives, which is the moment the pool is announced.
    let req
    await collect(app.url, { id: '603', type: 'movie' }, {
      onEvent: (event, request) => {
        req = request
        if (event.t === 'ready') request.destroy()
      },
    }).catch(() => {})
    if (req) req.destroy()

    // The route must still be serving other requests afterwards: a handler that
    // wrote to a destroyed socket without checking would have thrown past the
    // route's catch and taken the process down.
    const after = await collect(app.url, { id: '603', type: 'movie' })
    if (after.status !== 200) return `a later request answered ${after.status}`
    if (after.events[after.events.length - 1].t !== 'done') return 'a later stream did not end with done'
    return null
  } finally {
    await app.stop()
  }
}

// --- 7. two providers returning the same URL both emit their own source -----

probes['two providers returning the same URL both emit sources instead of empty'] = async () => {
  const routes = new Map()
  routes.set('/p1.js', bundle('provider-a', "return [{ quality:'1080p', url:'https://cdn1.example/shared.m3u8', headers:{ Referer:'https://a.example/' } }]"))
  routes.set('/p2.js', bundle('provider-b', "return [{ quality:'1080p', url:'https://cdn1.example/shared.m3u8', headers:{ Referer:'https://b.example/' } }]"))
  const app = await startApp(
    [
      { id: 'provider-a', filename: 'p1.js', categories: ['movie'], name: 'Provider A' },
      { id: 'provider-b', filename: 'p2.js', categories: ['movie'], name: 'Provider B' },
    ],
    routes
  )
  try {
    const { events } = await collect(app.url, { id: '569094', type: 'movie' })
    const sources = events.filter((e) => e.t === 'source')
    if (sources.length !== 2) return `expected 2 sources, got ${sources.length}`
    if (!sources.some((s) => s.provider === '70-provider-b')) return 'provider-b was suppressed instead of emitting its own source'
    if (events.some((e) => e.t === 'empty' && e.provider === '70-provider-b')) return 'provider-b was wrongly marked empty'
    return null
  } finally {
    await app.stop()
  }
}

probes['fanOutStreams handles timeout, non-array return, URL-dedup earlyStop, and secret-free error reporting'] = async () => {
  const pool = [
    { id: '1-dup1', name: 'Dup1' },
    { id: '1-dup2', name: 'Dup2' },
    { id: '1-bad', name: 'Bad' },
    { id: '1-throw', name: 'Throw' },
    { id: '1-slow', name: 'Slow' },
  ]
  const res = await fanOutStreams({
    pool,
    call: async (p) => {
      if (p.id === '1-dup1') return [{ url: 'https://cdn.example.com/same.m3u8', quality: '1080p' }]
      if (p.id === '1-dup2') return [
        { url: 'https://cdn.example.com/same.m3u8', quality: '1080p' },
        { url: 'https://cdn.example.com/second.m3u8', quality: '720p' },
      ]
      if (p.id === '1-bad') return 'not-an-array'
      if (p.id === '1-throw') throw new Error('failed at https://secret.example.com/token=xyz')
      return await new Promise((resolve) => setTimeout(() => resolve([]), 400))
    },
    nameOf: (p) => p.name,
    perProviderMs: 60,
    totalMs: 250,
    earlyStop: 2,
    concurrency: 5,
    log: () => {},
  })

  const uniqueUrls = new Set(res.streams.map((s) => s.url))
  if (uniqueUrls.size !== 2 || res.streams.length < 2) {
    return `expected 2 unique stream URLs, got ${uniqueUrls.size} (${res.streams.length} total)`
  }
  const byProv = Object.fromEntries(res.failed.map((f) => [f.provider, f.error]))
  if (byProv['1-bad'] && byProv['1-bad'] !== 'returned no stream list' && !byProv['1-bad'].startsWith('cut off:')) {
    return `unexpected error for non-array: ${byProv['1-bad']}`
  }
  if (byProv['1-throw'] && byProv['1-throw'].includes('secret.example.com')) {
    return `secret URL leaked into failed error: ${byProv['1-throw']}`
  }
  if (!byProv['1-slow']) return `slow provider missing from failed: ${JSON.stringify(res.failed)}`
  return null
}

// --- run --------------------------------------------------------------------

let failed = 0
// --- only the episode that was asked for ------------------------------------

probes['a file or label naming another episode is never listed'] = async () => {
  // Invented answers in the two shapes that carry names: a season package's file
  // list, and labelled links.
  const rows = [
    { url: 'https://media.example/pack/Sample.Show.S02E02.1080p.mkv' },
    { url: 'https://media.example/pack/Sample.Show.S02E03.1080p.mkv' },
    { url: 'https://media.example/a', title: 'Sample Show S01-S03', behaviorHints: { filename: 'Sample.Show.S02E04.mkv' } },
    { url: 'https://media.example/b', title: 'Sample Show S01E03' },
    { url: 'https://media.example/c', title: 'Sample Show S02', behaviorHints: { filename: 'Sample.Show.2x03.mkv' } },
    { url: 'https://media.example/Sample.Show.S01.mkv' },
    { url: 'https://media.example/Sample_Show_S01E03.mkv' },
    { url: 'https://media.example/d', name: 'Mirror S1' },
    { url: 'https://media.example/e/index.m3u8' },
    { url: 'https://media.example/f', title: 'Sample Show S02E01-E04' },
    { url: 'https://media.example/g', title: 'Sample Show Special S00E03' },
  ]
  const app = await startApp(
    [{ id: 'a', filename: 'a.js', categories: ['series'] }],
    new Map([['/a.js', bundle('a', `return ${JSON.stringify(rows)}`)]])
  )
  const listed = async (season, episode) => {
    const out = await collect(app.url, { id: '1', type: 'series', season, episode })
    return out.events.filter((e) => e.t === 'source').map((e) => new URL(e.url).pathname).sort().join()
  }
  try {
    const regular = await listed(2, 3)
    const want = ['/c', '/d', '/e/index.m3u8', '/f', '/pack/Sample.Show.S02E03.1080p.mkv'].join()
    if (regular !== want) return `S02E03 listed ${regular}`
    const special = await listed(0, 3)
    if (special !== ['/d', '/e/index.m3u8', '/g'].join()) return `S00E03 listed ${special}`
  } finally {
    await app.stop()
  }
}

probes['an anime file with a running episode number is kept'] = async () => {
  // Anime releases often count through all seasons: the 27th episode is S02E03.
  const rows = [
    { url: 'https://media.example/Sample.Show.S01E27.mkv' },
    { url: 'https://media.example/Sample.Show.S01E03.mkv' },
    { url: 'https://media.example/Sample.Show.S02E04.mkv' },
    { url: 'https://media.example/Sample.Show.S03E27.mkv' },
  ]
  const app = await startApp(
    [{ id: 'a', filename: 'a.js', categories: ['series', 'anime'] }],
    new Map([['/a.js', bundle('a', `return ${JSON.stringify(rows)}`)]])
  )
  const listed = async (type) => {
    const out = await collect(app.url, { id: '1', type, season: 2, episode: 3 })
    return out.events.filter((e) => e.t === 'source').map((e) => new URL(e.url).pathname).sort().join()
  }
  try {
    const anime = await listed('anime')
    if (anime !== '/Sample.Show.S01E27.mkv') return `anime S02E03 listed ${anime}`
    const series = await listed('series')
    if (series !== '') return `series S02E03 listed ${series}`
  } finally {
    await app.stop()
  }
}

probes['an episode without its season is refused'] = async () => {
  const app = await startApp(
    [{ id: 'a', filename: 'a.js', categories: ['series'] }],
    new Map([['/a.js', bundle('a', 'return []')]])
  )
  try {
    const out = await collect(app.url, { id: '1', type: 'series', episode: 3 })
    if (out.status !== 400) return `status ${out.status}`
  } finally {
    await app.stop()
  }
}

for (const [name, probe] of Object.entries(probes)) {
  let problem
  try {
    problem = await probe()
  } catch (e) {
    problem = `threw: ${e && e.message ? e.message : e}`
  }
  if (problem) {
    failed++
    console.log(`FAIL  stream  ${name}: ${problem}`)
  } else {
    console.log(`PASS  stream  ${name}`)
  }
}

await rm(rootDir, { recursive: true, force: true })
process.exit(failed === 0 ? 0 : 1)
