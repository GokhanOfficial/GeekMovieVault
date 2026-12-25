// The HTTP layer. Plain `node:http`, no framework — see CONTRACT.md for the
// wire contract this implements.
//
// Shape of the service: it holds operator-configured provider bundles in memory
// and answers four kinds of question about them.
// It owns no session, no database and no cache: the Go API above it is the only
// thing that decides what a viewer sees, and a stateless sidecar is one that can
// be restarted at any moment without anyone noticing.
//
// Everything here is bounded on purpose. The bodies it accepts are capped, every
// provider call has a deadline, every response has an explicit status, and a
// provider that misbehaves costs one entry in `failed` rather than a 500. The
// consumer is a Go handler that has its own 25 s budget for the viewer's
// spinner; if this process ever answers "the whole fan-out failed", the handler
// can only conclude the service is down, which is both wrong and unactionable.

import http from 'node:http'
import { randomUUID } from 'node:crypto'
import { realpath } from 'node:fs/promises'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'

import { fetchAddonStreams } from './adapters.js'
import { forgetBundles } from './bundle-loader.js'
import { fanOutStreams } from './fanout.js'
import { fanOutStreaming } from './fanout-stream.js'
import { assertProcessIsolation } from './isolation.js'
import { namesOtherEpisode } from './episode-match.js'
import { normaliseStreams, sanitise } from './normalize.js'
import { loadInitialRegistry, REGISTRY_DIR } from './startup.js'
import { buildRegistry, commitBuild } from './sync.js'

// Config read once, at module load. A value changing at runtime is not
// supported: `docker compose` restarts the container for that, and a service
// whose timeouts silently change under it is one whose latency nobody can
// explain.
const PORT = readInt(process.env.PROVIDER_PORT, 8090)

// The per-provider deadline defaults to 20 s so slow upstream extensions have
// time to resolve under the 25 s total budget without cutting off healthy runs.
const PROVIDER_TIMEOUT_MS = readInt(process.env.PROVIDER_TIMEOUT_SECONDS, 20) * 1000

// Progressive scans may override the standard per-provider timeout.
const STREAM_PROVIDER_TIMEOUT_MS =
  readInt(process.env.PROVIDER_STREAM_PER_PROVIDER_SECONDS, PROVIDER_TIMEOUT_MS / 1000) * 1000

// The total budget stays at 25 s: it is the viewer-facing number the Go handler
// and the plan's risk table are built around, and the measured pool drains inside
// it. PROVIDER_TIMEOUT must stay strictly BELOW it, not above: the per-provider
// deadline can only be the thing that fires if the request outlives it. With the
// comparison the other way round the total budget would always fire first and
// every provider in the pool would be reported as "cut off: budget" instead of
// the handful that actually timed out.
const TOTAL_BUDGET_MS = readInt(process.env.PROVIDER_TOTAL_BUDGET_SECONDS, 25) * 1000

const EARLY_STOP_RESULTS = readInt(process.env.EARLY_STOP_RESULTS, 8)

// FANOUT_CONCURRENCY caps providers in flight. Four is where the measured curve
// bottoms out — see fanout.js for the numbers, and note they are noisy in the
// same direction: the provider sites rate-limit, so a pool that answers in 14 s
// on one run can take 25 s on the next regardless of this number.
const FANOUT_CONCURRENCY = readInt(process.env.FANOUT_CONCURRENCY, 4)

// STREAM_TOTAL_BUDGET_MS is the streaming route's budget: the number the viewer's
// UI advertises while it shows "searching" rows, and what the Go relay's 120 s
// context is sized around.
const STREAM_TOTAL_BUDGET_MS = readInt(process.env.PROVIDER_STREAM_BUDGET_SECONDS, 120) * 1000

// Tune down on hosts where provider rate limits or memory constrain parallelism.
const STREAM_FANOUT_CONCURRENCY = readInt(process.env.STREAM_FANOUT_CONCURRENCY, 16)

// HEARTBEAT_MS: an idle proxy closes a connection it thinks is dead, and the
// client would then see a truncated stream. 15 s is comfortably under nginx's
// 180 s read timeout and under most home routers' idle timeouts.
const HEARTBEAT_MS = 15 * 1000

// How long an addon whose /stream route answered 403/404/410 is left alone. Some of
// those are a passing block or a proxy hiccup, so it is a pause and not a verdict.
const DEAD_ADAPTER_PAUSE_MS = 10 * 60 * 1000

// MAX_BODY_BYTES caps every request body. 64 KiB is well above the largest
// legitimate sync/query payload; past that, reading it into memory risks OOM.
const MAX_BODY_BYTES = 64 * 1024

// MEDIA_TYPES maps this service's media type onto the argument bundles expect.
// Every bundle tests `mediaType === "tv" || mediaType === "series"` and none of
// them knows the word "anime"; anime is TV in TMDB's model, so it travels as
// "tv" and is only a distinct *pool* on our side.
const BUNDLE_MEDIA_TYPE = { movie: 'movie', series: 'tv', anime: 'tv' }

// CATEGORIES are the supported pool names. A request naming anything else is a
// caller bug and gets a 400 rather than an empty pool.
const CATEGORIES = new Set(['movie', 'series', 'anime'])

function readInt(raw, fallback) {
  const n = Number.parseInt(String(raw ?? '').trim(), 10)
  return Number.isFinite(n) && n > 0 ? n : fallback
}

class HttpError extends Error {
  constructor(status, code, detail) {
    super(detail || code)
    this.status = status
    this.code = code
    this.detail = detail
  }
}

function sendJSON(res, status, payload) {
  const body = JSON.stringify(payload)
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(body),
    // The bundles scrape live sites; a cached answer here would be a stale
    // stream URL that fails at playback with no way for the caller to tell why.
    'Cache-Control': 'no-store',
  })
  res.end(body)
}

function sendError(res, status, code, detail) {
  const payload = detail ? { error: code, detail } : { error: code }
  sendJSON(res, status, payload)
}

async function readBody(req) {
  const chunks = []
  let size = 0
  for await (const chunk of req) {
    size += chunk.length
    if (size > MAX_BODY_BYTES) {
      throw new HttpError(413, 'payload_too_large', `body exceeds ${MAX_BODY_BYTES} bytes`)
    }
    chunks.push(chunk)
  }
  return Buffer.concat(chunks).toString('utf8')
}

async function readJSONBody(req) {
  const text = await readBody(req)
  if (text.trim() === '') {
    throw new HttpError(400, 'bad_request', 'request body is required')
  }
  let parsed
  try {
    parsed = JSON.parse(text)
  } catch (e) {
    throw new HttpError(400, 'bad_request', `body is not JSON: ${e.message}`)
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    throw new HttpError(400, 'bad_request', 'body must be a JSON object')
  }
  return parsed
}

function requireString(body, field) {
  const value = body[field]
  if (typeof value !== 'string' || value.trim() === '') {
    throw new HttpError(400, 'bad_request', `"${field}" must be a non-empty string`)
  }
  return value.trim()
}

// describeFailure renders whatever a bundle threw for the SERVER LOG.
//
// It must never be sent to the caller. A scrape error routinely embeds the page
// it was reading, and those pages carry provider URLs with query tokens
// (measured 2026-10-27: "scrape failed: GET https://secret.example/x.m3u8?token=
// abc123 returned 503"). This service's caller is the Go API, which logs what it
// receives and shows it to an operator — so returning the text would move a
// third party's credentials into our logs and our error pages. The wire gets a
// fixed reason; the log keeps the evidence.
function describeFailure(e) {
  if (!e) return 'failed'
  const message = typeof e.message === 'string' && e.message ? e.message : String(e)
  return message.slice(0, 200)
}

// WIRE_PROVIDER_ERROR is the only failure text a caller ever sees for a bundle
// that threw. It is deliberately constant: the caller cannot act on the
// difference between one broken provider and another (the fan-out reports which
// provider failed separately), and enumerating real reasons on the wire is how
// the leak above happened.
const WIRE_PROVIDER_ERROR = 'provider failed'

/**
 * callWithTimeout runs one bundle method under the per-provider deadline.
 *
 * The bundles take no AbortSignal, so this races the promise instead of
 * cancelling it. The `.catch(() => {})` attached first is what stops the loser of
 * that race from later becoming an unhandled rejection and killing the process.
 */
async function callWithTimeout(fn, label) {
  let timer
  const deadline = new Promise((_, reject) => {
    timer = setTimeout(() => {
      const err = new Error(`${label} exceeded ${PROVIDER_TIMEOUT_MS}ms`)
      err.code = 'timeout'
      reject(err)
    }, PROVIDER_TIMEOUT_MS)
    if (typeof timer.unref === 'function') timer.unref()
  })
  const work = Promise.resolve().then(fn)
  work.catch(() => {})
  try {
    return await Promise.race([work, deadline])
  } finally {
    clearTimeout(timer)
  }
}

// getCatalogArgs builds the argument object every bundle variant can read.
//
// Measured reads across the 28 bundles that export getCatalog: `args.search`
// (23), `args.extra.search` (22), `args.query`, `args.q`, `args.extra.skip` and
// `args.type`. A bundle reads exactly one of them, and nothing tells us which —
// so all of them carry the same value. `page` becomes `skip` at the 20-per-page
// offset the Stremio-style bundles use, because that is the only pagination
// vocabulary any of them speak.
function getCatalogArgs({ search, page, type }) {
  const extra = { skip: Math.max(0, (page - 1) * 20) }
  if (search) extra.search = search
  return {
    search,
    query: search,
    q: search,
    extra,
    page,
    type,
  }
}

/**
 * syncRequest validates one /registry/sync body.
 *
 * Returns `{source, allowHosts, manifests, enabledCount}`. `enabledCount` is the
 * number of manifests the request actually asked to load, and it decides the
 * swap rule in runSync: zero is an instruction to empty the pool, not a failed
 * build. Counting it here rather than in runSync keeps the "enabled is missing →
 * enabled" default in exactly one place.
 *
 * A malformed body is a 400 rather than an empty build: silently treating a
 * typo'd field as "no manifests" would empty the pool on a caller's mistake.
 */
function syncRequest(body) {
  if (!body || typeof body !== 'object' || Array.isArray(body)) {
    throw new HttpError(400, 'bad_request', 'body must be an object')
  }
  if (body.source !== undefined && body.source !== 'panel') {
    throw new HttpError(400, 'bad_request', '"source" must be "panel"')
  }
  const source = 'panel'
  const allowHosts = hostSet(body.allow_hosts)

  if (!Array.isArray(body.manifests)) {
    throw new HttpError(400, 'bad_request', '"manifests" must be an array')
  }
  const manifests = body.manifests.filter((m) => m && typeof m === 'object' && !Array.isArray(m))
  const enabledCount = manifests.filter((m) => m.enabled !== false).length
  return { source, allowHosts, manifests, enabledCount }
}

function hostSet(list) {
  return new Set(
    (Array.isArray(list) ? list : [])
      .filter((h) => typeof h === 'string')
      .map((h) => h.trim().toLowerCase())
      .filter(Boolean)
  )
}

export function createApp({ registry, log = console, configPath, rootDir = REGISTRY_DIR, now = Date.now }) {
  // The live registry, behind one binding. A sync never mutates this — it builds
  // a whole new Registry beside it and changes the pointer only if the build
  // produced something usable.
  //
  // `route()` takes one snapshot into a local at the top of every request. That
  // is the whole reason the build-then-swap is safe: an in-flight `getStreams()`
  // holds a live reference to its own module objects and their closures, and
  // finishes against them no matter what a sync does to the pointer meanwhile.
  // Mutating a registry in place would instead hand every in-flight fan-out a
  // half-replaced provider set.
  let current = registry

  // One sync at a time. A second request arriving mid-sync awaits the running
  // one and gets the same answer; it must not queue a second round of downloads.
  let syncing = null
  let lastSyncAt = registry.lastSyncAt ?? null

  // Names this process. A restart serves the snapshot but has lost the host
  // allow-list, which is not kept on disk: bundles can write there, and one could
  // grant itself a LAN host. The API compares this id and sends the list again.
  const bootId = randomUUID()

  // Addons whose /stream route answered 403/404/410: id -> when to ask again.
  // Cleared by every sync, because the operator may have fixed the manifest.
  const deadAdapters = new Map()
  // Addons that have answered since the last sync. Their 404 is about one title,
  // not about the route.
  const answeredAdapters = new Set()
  // Providers already reported as "not asked", so the log says it once rather
  // than once per title.
  const notAskedLogged = new Set()
  // The host allow-list from the last sync, for the adapter's outbound requests.
  // The bundle downloads get theirs from the sync body directly; an addon is
  // fetched later, on the request path, so it has to be kept.
  let activeAllowHosts = new Set()

  async function handleHealthz(res) {
    // Snapshot once. `current` is reassigned by a sync, and this handler reads it
    // four times; without the local, a swap landing between two of those reads
    // produced an answer whose `providers` came from one registry and whose
    // `loaded` count came from another. Nothing here awaits before the reads, so
    // the window is small — and it is exactly the kind of small window that only
    // appears under load.
    const registry = current
    const health = registry.health()
    sendJSON(res, 200, {
      ...health,
      loaded: registry.loaded().length,
      failed: registry.failed().length,
      syncing: syncing !== null,
      last_sync_at: lastSyncAt,
      generation: registry.generation,
      boot_id: bootId,
    })
  }

  function handleProviders(res) {
    sendJSON(res, 200, current.catalogue())
  }

  /** handleRegistry answers the live registry's provider list. */
  function handleRegistry(res) {
    const registry = current
    const catalogue = registry.catalogue()
    sendJSON(res, 200, {
      source: catalogue.source,
      generation: catalogue.generation,
      last_sync_at: lastSyncAt,
      providers: catalogue.providers,
      failed: registry.failed(),
    })
  }

  /**
   * handleSync builds a registry from the panel's manifest list and swaps it in.
   *
   * Answer shapes and the reasoning behind the swap rule are on syncRequest below.
   */
  // Restores the allow-list after a restart. A whole sync would do it too, but it
  // downloads every bundle again and would replace a complete snapshot with whatever
  // a flaky bundle host still serves.
  async function handleAllowHosts(req, res) {
    activeAllowHosts = hostSet((await readJSONBody(req)).allow_hosts)
    sendJSON(res, 200, { boot_id: bootId })
  }

  async function handleSync(req, res) {
    if (syncing) {
      // Deliberately awaited, not rejected: the caller wants a registry to be
      // live when it returns, and the running build delivers exactly that.
      const answer = await syncing
      return sendJSON(res, 200, answer)
    }

    const body = await readJSONBody(req)
    const request = syncRequest(body)

    syncing = (async () => {
      try {
        return await runSync(request)
      } finally {
        syncing = null
      }
    })()

    return sendJSON(res, 200, await syncing)
  }

  async function runSync(request) {
    const build = await buildRegistry({
      manifests: request.manifests,
      source: 'panel',
      allowHosts: request.allowHosts,
      rootDir,
      configPath,
      log,
    })

    // Rule: "the request asked for nothing" OR "something usable loaded".
    //
    // The first half is not a relaxation of the second, it is a different
    // instruction. A build from zero enabled manifests is not a broken build — it
    // is the operator having emptied the pool — and answering `kept` would leave
    // the previous eighty providers serving from a registry that was just
    // emptied, indefinitely, with /healthz still saying ok:true. The
    // `loaded > 0` rule exists to stop a *broken* build replacing a *good* one.
    const usable = build.registry.loaded().some((p) => p.has?.includes('getStreams'))
    const askedForNothing = request.enabledCount === 0
    const swap = askedForNothing || usable

    if (swap) {
      current = build.registry
      lastSyncAt = build.registry.lastSyncAt
      // A new registry means new manifests, so an addon disabled as dead may now
      // answer. Same for the log-once memo.
      deadAdapters.clear()
      answeredAdapters.clear()
      notAskedLogged.clear()
      activeAllowHosts = request.allowHosts
      try {
        // `loaded` carries the metadata a restore needs (categories, display
        // name, manifest id and the file each bundle landed in). The generation
        // directory itself holds only code, and rebuilding that metadata from
        // the filenames is impossible — they are a content hash and a sanitised
        // id. Recording it here is what makes the next boot's snapshot restore
        // serve a real pool rather than an empty one.
        await commitBuild({ rootDir, generation: build.generation, entries: build.loaded, log })
      } catch (e) {
        // The swap already happened and the new registry is serving; only the
        // snapshot on disk is stale, which costs a restart the fast path. Not a
        // reason to report the sync as failed.
        log.warn(`registry: could not record generation ${build.generation}: ${e && e.message}`)
      }
    } else {
      log.warn(`registry: build gen-${build.generation} loaded nothing usable; keeping the live registry`)
    }

    try {
      const root = await realpath(rootDir)
      forgetBundles(root, join(root, `gen-${current.generation}`))
    } catch (e) {
      log.warn(`registry: could not release old bundles: ${e && e.message}`)
    }

    return {
      boot_id: bootId,
      swap: swap ? 'ok' : 'kept',
      generation: build.generation,
      loaded: build.loaded,
      failed: build.failed,
    }
  }

  async function handleCatalog(req, res) {
    const registry = current
    const body = await readJSONBody(req)
    const providerId = requireString(body, 'provider')
    const provider = registry.get(providerId)
    if (!provider || !provider.loaded || !provider.has.includes('getCatalog')) {
      // One status for "no such bundle", "the bundle failed to load" and "the
      // bundle has no getCatalog": the caller's only sensible reaction to all
      // three is to stop asking this provider for catalogues.
      throw new HttpError(404, 'provider_unavailable', `provider ${providerId} cannot list a catalogue`)
    }

    const type = typeof body.type === 'string' ? body.type.trim() : 'movie'
    if (!CATEGORIES.has(type)) {
      throw new HttpError(400, 'bad_request', `"type" must be one of movie, series, anime`)
    }
    const search = typeof body.search === 'string' ? body.search.trim() : ''
    const page = Number.isInteger(body.page) && body.page > 0 ? body.page : 1

    let result
    try {
      result = await callWithTimeout(
        () => provider.module.getCatalog(getCatalogArgs({ search, page, type })),
        `${providerId} getCatalog`
      )
    } catch (e) {
      if (e && e.code === 'timeout') throw new HttpError(504, 'timeout', `${providerId} did not answer in time`)
      log.warn(`catalog ${providerId} failed: ${describeFailure(e)}`)
      throw new HttpError(502, 'provider_error', WIRE_PROVIDER_ERROR)
    }

    // Some bundles answer `{metas:[…]}`, some a bare array (measured: both).
    const metas = Array.isArray(result) ? result : Array.isArray(result?.metas) ? result.metas : []
    sendJSON(res, 200, { metas: sanitise(metas) })
  }

  /**
   * handleLiveStreams answers POST /live/streams: the playable streams of ONE
   * live-TV channel from ONE named provider.
   *
   * It exists because /streams is TMDB-shaped: its `id` must be numeric and it
   * fans out over a category pool. A live channel has neither — its id is the
   * bundle's own (`tv:channel-1`) and only the bundle that listed the channel can
   * resolve it. So the caller names the provider and passes the id verbatim, and
   * the bundle is asked as `getStreams(id, "tv")`.
   *
   * The id is not validated beyond "a bounded string": it is the bundle's own
   * vocabulary. What stops this from being an open "run any bundle on any id"
   * route is the caller — the Go API only sends ids it read out of a signed card
   * token, and this service is reachable only over the compose network.
   */
  async function handleLiveStreams(req, res) {
    const registry = current
    const body = await readJSONBody(req)
    const providerId = requireString(body, 'provider')
    const id = requireString(body, 'id').trim()
    if (id === '' || id.length > 200) {
      throw new HttpError(400, 'bad_request', `"id" must be 1-200 characters`)
    }
    const provider = registry.get(providerId)
    if (
      !provider ||
      !provider.loaded ||
      provider.adapter === 'addon' ||
      !provider.has.includes('getStreams')
    ) {
      throw new HttpError(404, 'provider_unavailable', `provider ${providerId} cannot list streams`)
    }

    let raw
    try {
      raw = await callWithTimeout(() => provider.module.getStreams(id, 'tv'), `${providerId} live getStreams`)
    } catch (e) {
      if (e && e.code === 'timeout') throw new HttpError(504, 'timeout', `${providerId} did not answer in time`)
      log.warn(`live ${providerId} failed: ${describeFailure(e)}`)
      throw new HttpError(502, 'provider_error', WIRE_PROVIDER_ERROR)
    }
    // A bundle that resolves with a non-array answered nothing usable; the same
    // rule /streams applies, reported the same way (a bundle fault, not "empty").
    if (!Array.isArray(raw)) {
      throw new HttpError(502, 'provider_error', WIRE_PROVIDER_ERROR)
    }
    sendJSON(res, 200, { streams: normaliseStreams(raw, providerId, provider.name ?? '') })
  }

  /**
   * handleStreamsStream is the NDJSON variant of /streams.
   *
   * One JSON object per line, written and FLUSHED as each provider settles. This
   * route's only client is the Go server, which relays a client-safe projection
   * to the browser — so the `source` events here carry `url` and `headers`, and
   * that is not a leak. See fanout-stream.js.
   *
   * The ordering rules are stricter than /streams's, because there is nothing to
   * reorder afterwards: the first line is ALWAYS `ready` (the UI builds its
   * "searching" rows from it), and every path ends with `done` (the client's
   * `finally` depends on it). A body that fails validation answers a normal JSON
   * error with a real status BEFORE any bytes are written — never "200 then
   * close", which a client cannot tell from an empty pool.
   */
  function parseStreamRequest(registry, body) {
    const rawId = requireString(body, 'id')
    if (!/^[0-9]+$/.test(rawId)) {
      throw new HttpError(400, 'bad_request', `"id" must be a numeric TMDB id as a string`)
    }
    const type = typeof body.type === 'string' ? body.type.trim() : ''
    if (!CATEGORIES.has(type)) {
      throw new HttpError(400, 'bad_request', `"type" must be one of movie, series, anime`)
    }
    const episode = positiveIntOrZero(body.episode)
    // Season 0 is the specials, so an episode has to say its season: reading a
    // missing one as 0 would answer with a special.
    if (episode > 0 && !(Number.isInteger(body.season) && body.season >= 0)) {
      throw new HttpError(400, 'bad_request', '"season" must be 0 or more when "episode" is given')
    }
    const season = positiveIntOrZero(body.season)
    const pool = registry.poolOrdered(type, {
      order: Array.isArray(body.order) ? body.order : [],
      exclude: Array.isArray(body.exclude) ? body.exclude : [],
      cap: positiveIntOrZero(body.cap),
    })
    return {
      rawId,
      type,
      bundleType: BUNDLE_MEDIA_TYPE[type],
      season,
      episode,
      pool,
      imdb: typeof body.imdb === 'string' ? body.imdb.trim() : '',
      allowHosts: activeAllowHosts,
    }
  }

  function makeStreamProviderCaller({ rawId, type, bundleType, season, episode, imdb, allowHosts }) {
    return async (provider) => {
      if (provider.adapter === 'addon') {
        if (now() < (deadAdapters.get(provider.id) ?? 0)) return []
        const answer = await fetchAddonStreams({
          baseURL: provider.baseURL,
          mediaType: type,
          imdb,
          season,
          episode,
          allowHosts,
          log,
        })
        if (answer.notAsked) {
          if (!notAskedLogged.has(provider.id)) {
            notAskedLogged.add(provider.id)
            log.info(`addon ${provider.id} was not asked: the request carried no imdb id or no episode`)
          }
          return []
        }
        if (answer.dead) {
          if (!answeredAdapters.has(provider.id)) {
            deadAdapters.set(provider.id, now() + DEAD_ADAPTER_PAUSE_MS)
            log.info(`addon ${provider.id} does not serve /stream; not asking again for ${DEAD_ADAPTER_PAUSE_MS / 60000} minutes`)
          }
          return []
        }
        if (answer.error) throw new Error(answer.error)
        answeredAdapters.add(provider.id)
        return sameEpisode(provider.id, answer.raws)
      }
      return sameEpisode(provider.id, await provider.module.getStreams(rawId, bundleType, season, episode))
    }

    function sameEpisode(providerId, raws) {
      if (!Array.isArray(raws)) return raws
      const kept = raws.filter((raw) => !namesOtherEpisode(raw, season, episode, type === 'anime'))
      if (kept.length < raws.length) {
        log.info(`streams ${providerId}: dropped ${raws.length - kept.length} naming another episode`)
      }
      return kept
    }
  }

  async function handleStreamsStream(req, res) {
    const registry = current
    // Read and validate the WHOLE body before touching the response, so every
    // rejection below can still use sendError with its own status.
    const body = await readJSONBody(req)
    const parsed = parseStreamRequest(registry, body)
    const { pool } = parsed

    const requestId = randomUUID()
    // elapsed_ms is measured from the moment the pool was decided, so it is the
    // scan's own duration rather than the exchange's. The Go relay forwards it, and
    // a client that shows "12 s" wants the scan, not the request.
    const startedAt = Date.now()

    // --- headers commit here, and before the first event ---
    res.writeHead(200, {
      'Content-Type': 'application/x-ndjson; charset=utf-8',
      // The events carry live provider URLs. A cached answer would be a stale
      // URL that fails at playback with nothing to explain it.
      'Cache-Control': 'no-store',
      // Belt and braces with nginx's `proxy_buffering off`: if someone later adds
      // a proxy in front that honours this header, the stream still flushes.
      'X-Accel-Buffering': 'no',
      // No Content-Length: the answer's size is unknown until the pool drains.
      Connection: 'keep-alive',
    })
    if (typeof res.flushHeaders === 'function') res.flushHeaders()

    const disconnect = new AbortController()
    let closed = false
    res.on('close', () => {
      closed = true
      disconnect.abort()
    })

    const write = (event) => {
      if (closed || res.writableEnded) return false
      return res.write(`${JSON.stringify(event)}\n`)
    }

    write({
      t: 'ready',
      request_id: requestId,
      providers: pool.map((p) => ({ key: p.id, display: p.name || p.id })),
      total: pool.length,
      budget_ms: STREAM_TOTAL_BUDGET_MS,
      // Always false: this process has no per-title cache, and the request that
      // could have been served from one never reaches it. Go overrides
      // `done.cached` with its own answer — see the comment in its relay.
      cached: false,
    })

    // A heartbeat keeps an idle proxy from closing a connection that is merely
    // waiting on a slow site. Cleared unconditionally below.
    const heartbeat = setInterval(() => {
      write({ t: 'hb' })
    }, HEARTBEAT_MS)
    if (typeof heartbeat.unref === 'function') heartbeat.unref()

    const callProvider = makeStreamProviderCaller(parsed)

    let outcome
    try {
      outcome = await fanOutStreaming({
        pool,
        call: callProvider,
        perProviderMs: STREAM_PROVIDER_TIMEOUT_MS,
        totalMs: STREAM_TOTAL_BUDGET_MS,
        concurrency: STREAM_FANOUT_CONCURRENCY,
        onEvent: write,
        signal: disconnect.signal,
        isStopped: () => closed,
        log: (providerId, message) => log.warn(`streams ${providerId} failed: ${message}`),
      })
    } catch (e) {
      // Nothing below may throw past this point without answering: a stream that
      // ends without `done` is a client that waits forever. The failure is
      // reported as the stream's terminal event rather than as a 500, because the
      // status line is long gone.
      log.error('stream fan-out failed', e)
      write({
        t: 'done',
        count: 0,
        providers_with_sources: 0,
        partial: true,
        cut_off: 'error',
        cached: false,
        elapsed_ms: Date.now() - startedAt,
      })
      clearInterval(heartbeat)
      if (!res.writableEnded) res.end()
      return
    }

    clearInterval(heartbeat)

    const withSources = new Set(outcome.sources.map((s) => s.provider)).size
    write({
      t: 'done',
      count: outcome.sources.length,
      providers_with_sources: withSources,
      partial: outcome.failed.length > 0,
      cut_off: outcome.cutOff,
      // Same reasoning as `ready.cached` — the relay owns this answer.
      cached: false,
      elapsed_ms: Date.now() - startedAt,
    })
    if (!res.writableEnded) res.end()
  }

  async function handleStreams(req, res) {
    // Snapshot once. This is what lets a fan-out survive a concurrent swap: the
    // pool entries below carry `module`, and the promise started from it keeps
    // the old module object and its closures alive to completion.
    const registry = current
    const body = await readJSONBody(req)
    const parsed = parseStreamRequest(registry, body)
    let { pool } = parsed

    if (Array.isArray(body.providers)) {
      const wanted = new Set(body.providers.filter((p) => typeof p === 'string'))
      pool = pool.filter((p) => wanted.has(p.id))
    }

    const requestedIds = Array.isArray(body.providers)
      ? body.providers.filter((p) => typeof p === 'string')
      : []

    const callProvider = makeStreamProviderCaller(parsed)

    const { streams, failed } = await fanOutStreams({
      pool,
      call: callProvider,
      // The display name is the manifest's, carried on the registry entry; the id
      // is the namespaced working key. A candidate without a name falls back to
      // the id at the render site, never here — see normaliseCandidate.
      nameOf: (provider) => provider.name,
      perProviderMs: PROVIDER_TIMEOUT_MS,
      totalMs: TOTAL_BUDGET_MS,
      earlyStop: EARLY_STOP_RESULTS,
      concurrency: FANOUT_CONCURRENCY,
      // The full text goes to the log; the response carries a fixed reason.
      log: (providerId, message) => log.warn(`streams ${providerId} failed: ${message}`),
    })

    // Providers the caller named that this pool does not contain never appear in
    // the fan-out, so they are added here — otherwise the caller is left to
    // infer "unknown provider" from an absent entry.
    const reported = new Set(failed.map((f) => f.provider))
    for (const id of requestedIds) {
      if (reported.has(id)) continue
      if (pool.some((p) => p.id === id)) continue
      failed.push({ provider: id, error: 'provider unavailable for this media type' })
      // Kept current rather than built once: a caller that repeats an id in its
      // own list would otherwise get one `failed` entry per repetition, and the
      // `failed` array is meant to name distinct providers.
      reported.add(id)
    }

    sendJSON(res, 200, {
      streams,
      partial: failed.length > 0,
      failed,
    })
  }

  return async function route(req, res) {
    const started = process.hrtime.bigint()
    let path = '/'
    try {
      // `new URL` on a bare path needs a base; the base is never used for
      // anything else, and only pathname/search are read from the result.
      const url = new URL(req.url || '/', 'http://sidecar.invalid')
      path = url.pathname

      res.on('finish', () => {
        const ms = Number(process.hrtime.bigint() - started) / 1e6
        // Method + path + status only. Provider media URLs never reach this line:
        // they carry per-session signatures (`md5=…`) and logging one would put a
        // working stream URL into a log file.
        log.log(`${req.method} ${path} ${res.statusCode} ${ms.toFixed(0)}ms`)
      })

      if (path === '/healthz' && req.method === 'GET') return await handleHealthz(res)
      if (path === '/providers' && req.method === 'GET') return handleProviders(res)
      if (path === '/registry' && req.method === 'GET') return handleRegistry(res)
      if (path === '/registry/sync' && req.method === 'POST') return await handleSync(req, res)
      if (path === '/registry/allow-hosts' && req.method === 'POST') return await handleAllowHosts(req, res)
      if (path === '/catalog' && req.method === 'POST') return await handleCatalog(req, res)
      if (path === '/live/streams' && req.method === 'POST') return await handleLiveStreams(req, res)
      if (path === '/streams' && req.method === 'POST') return await handleStreams(req, res)
      if (path === '/streams/stream' && req.method === 'POST') return await handleStreamsStream(req, res)

      // A known path with the wrong method is worth distinguishing from a typo:
      // it tells a caller their URL is right and their verb is not.
      const knownGet = new Set(['/healthz', '/providers', '/registry'])
      const knownPost = new Set(['/catalog', '/live/streams', '/streams', '/streams/stream', '/registry/sync', '/registry/allow-hosts'])
      if (knownGet.has(path) || knownPost.has(path)) {
        res.setHeader('Allow', knownGet.has(path) ? 'GET' : 'POST')
        return sendError(res, 405, 'method_not_allowed')
      }
      return sendError(res, 404, 'not_found')
    } catch (e) {
      if (e instanceof HttpError) {
        return sendError(res, e.status, e.code, e.detail)
      }
      // Anything else is a bug in this process. Log it with a stack (the only
      // place a stack is useful) and answer 500 without leaking the message.
      log.error('unhandled error', e)
      return sendError(res, 500, 'internal_error')
    }
  }
}

async function main() {
  assertProcessIsolation()
  // loadInitialRegistry resolves the config, installs the cheerio alias and the
  // fetch guard, and only then requires a bundle — in that order, always. The
  // bundles read the config at their own module-evaluation time, so writing it
  // afterwards would be too late for every provider already required: they would
  // have federated the upstream config over the network and picked up the public
  // TMDB key on the way.
  const { registry, configPath } = await loadInitialRegistry()
  const app = createApp({ registry, configPath })

  const server = http.createServer((req, res) => {
    // The route function handles its own errors; this catch is for a failure
    // thrown synchronously by `http` itself (a malformed socket), which must not
    // surface as an unhandled rejection.
    app(req, res).catch((e) => {
      console.error('router failure', e)
      try {
        res.destroy()
      } catch {
        /* socket already gone */
      }
    })
  })

  // Keep-alive is left at Node's default. It matters here because the Go client
  // reuses one connection for the health probe and the fan-out that follows it,
  // and the default `headersTimeout` (60 s) is comfortably above our 25 s budget.
  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(PORT, '0.0.0.0', resolve)
  })
  console.log(`provider sidecar listening on :${PORT} (${registry.loaded().length}/${registry.size} providers)`)

  // Graceful shutdown on the orchestrator's SIGTERM. A fan-out in flight is
  // bounded by its own budget, so waiting a few seconds costs nothing and lets
  // an answer finish instead of being cut mid-body.
  let shuttingDown = false
  const shutdown = (signal) => {
    if (shuttingDown) return
    shuttingDown = true
    console.log(`${signal} received, closing`)
    server.close(() => process.exit(0))
    setTimeout(() => process.exit(0), 5000).unref()
  }
  process.on('SIGTERM', () => shutdown('SIGTERM'))
  process.on('SIGINT', () => shutdown('SIGINT'))
}

function positiveIntOrZero(value) {
  return Number.isInteger(value) && value > 0 ? value : 0
}

// Run only when this file IS the entry point, so a check can import `createApp`
// and drive the real route table against a fixture registry. Without the guard,
// `import('./src/server.js')` would bind the port and the check would be testing
// whatever that process happened to load, not what it built.
const isEntryPoint =
  process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href

if (isEntryPoint) {
  main().catch((e) => {
    // Startup failures past loadInitialRegistry are not recoverable: a process
    // that cannot bind its port has nothing to offer. An empty registry is NOT
    // one of them — loadInitialRegistry returns one on purpose so the service can
    // stay up and receive the panel's push. See startup.js before adding a throw
    // here or there.
    console.error(`provider sidecar failed to start: ${e && e.stack ? e.stack : e}`)
    process.exit(1)
  })
}
