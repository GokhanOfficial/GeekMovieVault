// Proves a panel-built registry: it downloads over the guarded fetch, loads in
// a generation directory, swaps only when the build is usable, and leaves an
// in-flight fan-out alone.
//
// Run as its own process (`node sidecar/registry-check.mjs`), in the style of
// guard-check.mjs: same PASS/FAIL lines, same non-zero exit on any failure, and
// no network beyond a fixture server on 127.0.0.1.
//
// The guard IS installed here, deliberately. A check that skipped it would pass
// in CI and fail in the container, which is the only environment it exists to
// vouch for — with the guard installed, a fixture on 127.0.0.1 is refused by the
// socket layer unless downloadBundle's exemption is wired correctly. The first
// probe below asserts both halves of that, and it is the line that would have
// caught the defect where a widened policy alone looked sufficient.
//
// rootDir is a temp dir under os.tmpdir(), not the sidecar's own registry
// directory. The "generations must live under the sidecar root" rule is about
// /app in the container, where Node walks up to /app/node_modules; these
// fixtures are synthetic bundles that need no cheerio, so the constraint does
// not apply to them. That is an exception, not a contradiction.

import http from 'node:http'
import { mkdtemp, readFile, readdir, rm } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { basename, join } from 'node:path'

import { downloadBundle } from './src/bundle-loader.js'
import { installFetchGuard, runWithConnectExemption } from './src/fetch-guard.js'
import { normaliseCandidate, normaliseStreams, sanitise } from './src/normalize.js'
import { Registry } from './src/registry.js'
import { createApp } from './src/server.js'
import { loadInitialRegistry } from './src/startup.js'
import { buildRegistry, commitBuild, readSnapshot } from './src/sync.js'

const quiet = { warn() {}, log() {}, info() {}, error() {} }

// A bundle is CommonJS with the extension hook shape. The `value` is baked in so
// a probe can tell which module object a promise resolved against.
const bundle = (name, value, extra = '') => `
module.exports = {
  getStreams: async () => [{ provider: ${JSON.stringify(name)}, quality: '1080p', url: 'https://example.invalid/v', value: ${JSON.stringify(value)} }],
  ${extra}
}
`

const SOUND = bundle('sound', 'v1')
const SOUND_V2 = bundle('sound', 'v2')
const NO_STREAMS = `module.exports = { getCatalog: async () => [] }\n`
const THROWS = `throw new Error('fixture bundle blew up at evaluation')\n`

function fixtureServer() {
  const routes = new Map()
  const requests = []
  const server = http.createServer((req, res) => {
    requests.push(req.url)
    const hit = routes.get(req.url)
    if (!hit) {
      res.writeHead(404)
      res.end('nope')
      return
    }
    res.writeHead(200, { 'content-type': 'text/javascript' })
    res.end(hit)
  })
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      resolve({ server, routes, requests, port: server.address().port })
    })
  })
}

const probes = {}
const fail = (message) => message

/** newBuild is the shape buildRegistry expects for a panel push. */
function newBuild(rootDir, configPath) {
  return async (manifests, opts = {}) =>
    buildRegistry({
      manifests,
      source: 'panel',
      allowHosts: new Set(['127.0.0.1']),
      rootDir,
      configPath,
      log: { warn() {}, log() {}, info() {}, error() {} },
      ...opts,
    })
}

const fixture = await fixtureServer()
const base = `http://127.0.0.1:${fixture.port}`

const rootDir = await mkdtemp(join(tmpdir(), 'registry-check-'))
const configPath = join(rootDir, 'config.json')
await (await import('node:fs/promises')).writeFile(configPath, JSON.stringify({ api_keys: { tmdb: 'fixture-not-a-real-key' } }))

installFetchGuard()

const build = newBuild(rootDir, configPath)

// --- 1. the guard is installed, and the exemption still reaches the fixture ---

probes['the guard is installed and the exemption still reaches the fixture'] = async () => {
  fixture.routes.set('/guarded.cjs', SOUND)
  const url = `${base}/guarded.cjs`

  // Half one: a plain fetch must be refused. If this passes, installFetchGuard
  // did not run and every other line in this file proves nothing.
  let refused = false
  try {
    await fetch(url)
  } catch (e) {
    refused = e && e.name === 'BlockedURLError'
  }
  if (!refused) return 'a plain fetch was NOT refused, so the guard is not installed'

  // Half two: the same URL through buildRegistry must succeed.
  const result = await build([
    { id: '1', base_url: `${base}/`, enabled: true, providers: [{ id: 'sound', filename: 'guarded.cjs' }] },
  ])
  const entry = result.loaded.find((p) => p.provider_id === 'sound')
  if (!entry) return `download did not reach the fixture: ${JSON.stringify(result.failed)}`
  if (!entry.sha256) return 'loaded without a sha256'
  return null
}

// --- 2. two good bundles load, and their hooks are reported ---

probes['two good bundles load and report their hooks'] = async () => {
  fixture.routes.set('/a.js', SOUND)
  fixture.routes.set('/b.js', bundle('other', 'v1'))
  const result = await build([
    {
      id: '7',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'alpha', filename: 'a.js', categories: ['movie'] },
        { id: 'beta', filename: 'b.js', categories: ['series'] },
      ],
    },
  ])
  if (result.loaded.length !== 2) return `loaded ${result.loaded.length} of 2: ${JSON.stringify(result.failed)}`
  const alpha = result.loaded.find((p) => p.provider_id === 'alpha')
  if (!alpha.hooks.includes('getStreams')) return 'alpha does not report getStreams'
  if (!result.registry.pool('movie').some((p) => p.id === '7-alpha')) {
    return 'the namespaced key is not in the movie pool'
  }
  return null
}

// --- 3. a hash mismatch is not loaded, and says so in one of five strings ---

probes['a bundle whose bytes do not match expected_sha256 is refused'] = async () => {
  fixture.routes.set('/hashed.js', SOUND)
  const result = await build([
    {
      id: '2',
      base_url: base,
      enabled: true,
      providers: [{ id: 'hashed', filename: 'hashed.js', expected_sha256: 'a'.repeat(64) }],
    },
  ])
  if (result.loaded.length !== 0) return 'a mismatched bundle was loaded'
  const failure = result.failed.find((f) => f.provider_id === 'hashed')
  if (!failure) return 'the mismatch was not reported'
  if (failure.error !== 'bundle hash changed') return `error text was ${JSON.stringify(failure.error)}`
  return null
}

// --- 4. a bundle that throws fails alone ---

probes['a bundle that throws at evaluation fails alone'] = async () => {
  fixture.routes.set('/good.js', SOUND)
  fixture.routes.set('/boom.js', THROWS)
  const result = await build([
    {
      id: '3',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'boom', filename: 'boom.js' },
        { id: 'good', filename: 'good.js' },
      ],
    },
  ])
  if (result.loaded.length !== 1) return `loaded ${result.loaded.length}, expected only the good one`
  if (result.registry.loaded().find((p) => p.providerId === 'good') === undefined) return 'the good bundle did not load'
  const failure = result.failed.find((f) => f.provider_id === 'boom')
  if (!failure) return 'the throw was not reported'
  // One of the five fixed strings — never the exception text, which can name a URL.
  if (!['no usable getStreams', 'did not load', 'download failed'].includes(failure.error)) {
    return `error text was ${JSON.stringify(failure.error)}`
  }
  return null
}

// --- 5. POST /registry/sync HTTP contract (ok, kept, clear-all-disabled, 413 cap) ---

probes['POST /registry/sync swaps on usable build, keeps live registry on all-broken, clears on disabled, enforces 64 KiB cap'] = async () => {
  fixture.routes.set('/sync-good.js', SOUND)
  fixture.routes.set('/sync-broken.js', NO_STREAMS)
  const syncRoot = await mkdtemp(join(tmpdir(), 'gmv-sync-http-'))
  const initial = await build([
    { id: '1', base_url: base, enabled: true, providers: [{ id: 'good', filename: 'sync-good.js' }] },
  ])
  const app = createApp({
    registry: initial.registry,
    configPath: undefined,
    rootDir: syncRoot,
    log: quiet,
  })
  const server = http.createServer(app)
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  const apiBase = `http://127.0.0.1:${server.address().port}`

  const postRaw = (path, rawBody) =>
    runWithConnectExemption(new Set(['127.0.0.1']), () =>
      new Promise((resolve, reject) => {
        const req = http.request(
          `${apiBase}${path}`,
          { method: 'POST', headers: { 'content-type': 'application/json', 'content-length': Buffer.byteLength(rawBody) } },
          (res) => {
            const chunks = []
            res.on('data', (c) => chunks.push(c))
            res.on('end', () => {
              const text = Buffer.concat(chunks).toString('utf8')
              try {
                resolve({ status: res.statusCode, body: JSON.parse(text) })
              } catch {
                resolve({ status: res.statusCode, body: text })
              }
            })
          },
        )
        req.on('error', reject)
        req.end(rawBody)
      }),
    )

  try {
    // 1. All-broken push must keep the existing live registry (`swap: 'kept'`).
    const kept = await postRaw('/registry/sync', JSON.stringify({
      allow_hosts: ['127.0.0.1'],
      manifests: [{ id: '2', base_url: base, enabled: true, providers: [{ id: 'broken', filename: 'sync-broken.js' }] }],
    }))
    if (kept.status !== 200 || kept.body.swap !== 'kept') {
      return `broken push answered ${kept.status} ${JSON.stringify(kept.body)}, want 200 swap=kept`
    }

    // Verify original live provider is still serving on GET /providers.
    const providersAfterKept = await runWithConnectExemption(new Set(['127.0.0.1']), () =>
      new Promise((resolve, reject) => {
        http.get(`${apiBase}/providers`, (res) => {
          const chunks = []
          res.on('data', (c) => chunks.push(c))
          res.on('end', () => resolve(JSON.parse(Buffer.concat(chunks).toString('utf8'))))
        }).on('error', reject)
      }),
    )
    if (!providersAfterKept.providers?.some((p) => p.id === '1-good' && p.loaded)) {
      return `live registry was lost after kept sync: ${JSON.stringify(providersAfterKept)}`
    }

    // 2. All-disabled push clears the registry intentionally (`swap: 'ok'`, 0 loaded).
    const cleared = await postRaw('/registry/sync', JSON.stringify({
      allow_hosts: ['127.0.0.1'],
      manifests: [{ id: '1', base_url: base, enabled: false, providers: [{ id: 'good', filename: 'sync-good.js' }] }],
    }))
    if (cleared.status !== 200 || cleared.body.swap !== 'ok' || (cleared.body.loaded ?? []).length !== 0) {
      return `all-disabled push answered ${cleared.status} ${JSON.stringify(cleared.body)}, want swap=ok with 0 loaded`
    }

    // 3. Unsupported source ("lock") is rejected with 400 bad_request.
    const lockReq = await postRaw('/registry/sync', JSON.stringify({ source: 'lock' }))
    if (lockReq.status !== 400 || lockReq.body.error !== 'bad_request') {
      return `source=lock answered ${lockReq.status} ${JSON.stringify(lockReq.body)}, want 400 bad_request`
    }

    // 4. Oversized body (> 64 KiB) is refused with 413.
    const oversized = await postRaw('/registry/sync', `{"pad":"${'a'.repeat(70 * 1024)}"}`)
    if (oversized.status !== 413) {
      return `oversized body answered ${oversized.status}, want 413`
    }
    return null
  } finally {
    await new Promise((resolve) => server.close(resolve))
    await rm(syncRoot, { recursive: true, force: true })
  }
}

// --- 5a. repeated syncs, parallel downloads, restarts and paused addons ---

/** serve runs createApp on a real port and returns JSON helpers for it. */
async function serve(options) {
  const server = http.createServer(createApp({ log: quiet, ...options }))
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  const call = (method, path, body) =>
    runWithConnectExemption(new Set(['127.0.0.1']), async () => {
      const res = await fetch(`http://127.0.0.1:${server.address().port}${path}`, {
        method,
        body: body && JSON.stringify(body),
      })
      return res.json()
    })
  return { call, close: () => new Promise((resolve) => server.close(resolve)) }
}

probes['repeated syncs keep only the live generation in the require cache'] = async () => {
  for (const id of ['a', 'b', 'c']) fixture.routes.set(`/keep-${id}.js`, bundle(id, id))
  const syncRoot = await mkdtemp(join(tmpdir(), 'gmv-sync-cache-'))
  const app = await serve({ registry: new Registry(), rootDir: syncRoot })
  const { cache } = createRequire(import.meta.url)
  const cached = () => Object.keys(cache).filter((file) => file.includes(basename(syncRoot)))
  const manifests = [{
    id: '1', base_url: base, enabled: true,
    providers: ['a', 'b', 'c'].map((id) => ({ id, filename: `keep-${id}.js`, categories: ['movie'] })),
  }]
  try {
    for (let i = 0; i < 4; i++) {
      const answer = await app.call('POST', '/registry/sync', { allow_hosts: ['127.0.0.1'], manifests })
      if (answer.loaded?.length !== 3) return `sync ${i + 1} loaded ${answer.loaded?.length} bundles, want 3`
      const files = cached()
      if (files.length !== 3) return `${files.length} bundle modules cached after sync ${i + 1}, want 3`
      if (!files.every((file) => file.includes(`gen-${answer.generation}`))) return `an old generation is still cached: ${files}`
    }
    const { streams } = await app.call('POST', '/streams', { id: '603', type: 'movie' })
    return streams?.length === 3 ? null : `the live generation no longer answers: ${JSON.stringify(streams)}`
  } finally {
    await app.close()
    await rm(syncRoot, { recursive: true, force: true })
  }
}

probes['downloads run in parallel, bounded, and keep the request order'] = async () => {
  let active = 0
  let peak = 0
  const fetchImpl = async (url) => {
    peak = Math.max(peak, ++active)
    // The first requested answers last.
    await new Promise((resolve) => setTimeout(resolve, url.endsWith('p0.js') ? 60 : 10))
    active--
    if (url.endsWith('p3.js')) throw new Error('connection reset')
    return new Response(SOUND)
  }
  const ids = Array.from({ length: 14 }, (_, i) => `p${i}`)
  const providers = ids.map((id) => ({ id, filename: `${id}.js`, categories: ['movie'] }))
  // The second manifest lists the same ids with the same bytes, so both write one file.
  const built = await build(['1', '2'].map((id) => ({ id, base_url: base, enabled: true, providers })), { fetchImpl })
  if (peak < 2 || peak > 6) return `${peak} downloads ran at once, want 2-6`
  const want = ['1', '2'].flatMap((m) => ids.filter((id) => id !== 'p3').map((id) => `${m}-${id}`))
  if (built.loaded.map((p) => p.id).join() !== want.join()) return `loaded ${built.loaded.map((p) => p.id)}`
  const failures = built.failed.map((p) => `${p.id}: ${p.error}`).join()
  return failures === '1-p3: download failed,2-p3: download failed' ? null : `failed: ${failures}`
}

probes['the boot id names the process, and a restarted one can get its allow-list back'] = async () => {
  const syncRoot = await mkdtemp(join(tmpdir(), 'gmv-boot-id-'))
  const [first, second] = [
    await serve({ registry: new Registry(), rootDir: syncRoot }),
    await serve({ registry: new Registry(), rootDir: syncRoot }),
  ]
  try {
    const before = (await first.call('GET', '/healthz')).boot_id
    const answer = await first.call('POST', '/registry/sync', { manifests: [] })
    if (!before || answer.boot_id !== before) return `sync answered boot_id ${answer.boot_id}, healthz ${before}`

    // The list alone makes a LAN addon reachable again, without a new generation.
    const manifests = [{ id: '7', base_url: base, enabled: true, has_http_streams: true, providers: [] }]
    await first.call('POST', '/registry/sync', { manifests })
    fixture.routes.set('/stream/movie/tt70.json', JSON.stringify({ streams: [{ url: 'https://cdn.example/v.mp4' }] }))
    const play = async () => (await first.call('POST', '/streams', { id: '603', type: 'movie', imdb: 'tt70' })).streams.length
    if ((await play()) !== 0) return 'a LAN addon was asked without the allow-list'
    const { generation } = await first.call('GET', '/healthz')
    const listed = await first.call('POST', '/registry/allow-hosts', { allow_hosts: ['127.0.0.1'] })
    if (listed.boot_id !== before || (await play()) !== 1) return 'the allow-list alone did not reach the addon'
    if ((await first.call('GET', '/healthz')).generation !== generation) return 'the allow-list built a new generation'
    return (await second.call('GET', '/healthz')).boot_id === before ? 'two apps share a boot id' : null
  } finally {
    await Promise.all([first.close(), second.close()])
    await rm(syncRoot, { recursive: true, force: true })
  }
}

probes['a dead addon route is paused, not switched off, and one missing title pauses nothing'] = async () => {
  const syncRoot = await mkdtemp(join(tmpdir(), 'gmv-addon-pause-'))
  let clock = 0
  const app = await serve({ registry: new Registry(), rootDir: syncRoot, now: () => clock })
  const asked = (imdb) => fixture.requests.filter((url) => url === `/stream/movie/${imdb}.json`).length
  const play = (imdb) => app.call('POST', '/streams', { id: '603', type: 'movie', imdb })
  try {
    await app.call('POST', '/registry/sync', {
      allow_hosts: ['127.0.0.1'],
      manifests: [{ id: '8', base_url: base, enabled: true, has_http_streams: true, providers: [] }],
    })
    await play('tt1')
    await play('tt1')
    if (asked('tt1') !== 1) return `a dead route was asked ${asked('tt1')} times within the pause`

    clock += 10 * 60 * 1000
    fixture.routes.set('/stream/movie/tt2.json', JSON.stringify({ streams: [{ url: 'https://cdn.example/v.mp4' }] }))
    const { streams } = await play('tt2')
    if (streams?.length !== 1) return `the addon was not asked again after the pause: ${JSON.stringify(streams)}`

    await play('tt3')
    await play('tt4')
    return asked('tt4') === 1 ? null : 'one title without streams paused a working addon'
  } finally {
    await app.close()
    await rm(syncRoot, { recursive: true, force: true })
  }
}

// --- 5b. normalize.js security guards & sanitise ---

probes['normalize.js rejects SSRF/credentials/http/CRLF headers and sanitise handles cycles/BigInt/__proto__'] = async () => {
  const rejected = [
    'http://cdn.example.com/a.m3u8',
    'https://user:pass@cdn.example.com/a.m3u8',
    'https://127.0.0.1/a.m3u8',
    'https://169.254.169.254/latest/meta-data',
    'https://[::1]/a.m3u8',
    'https://metadata/computeMetadata',
    'https://app/internal',
  ]
  for (const url of rejected) {
    if (normaliseCandidate({ url }, '1-p', 'P') !== null) {
      return `normaliseCandidate accepted forbidden URL: ${url}`
    }
  }

  // Strips #fragment, drops CR/LF header injection, keeps safe Referer.
  const ok = normaliseCandidate({
    url: 'https://cdn.example.com/live/master.m3u8?sig=1#.m3u8',
    headers: { Referer: 'https://ref.example/', 'User-Agent': 'ok\r\nX-Injected: bad' },
    quality: '1080p',
  }, '1-p', 'P')
  if (!ok || ok.url !== 'https://cdn.example.com/live/master.m3u8?sig=1') {
    return `unexpected normalised candidate: ${JSON.stringify(ok)}`
  }
  if (ok.headers['User-Agent'] !== undefined || ok.headers.Referer !== 'https://ref.example/') {
    return `header sanitisation failed: ${JSON.stringify(ok.headers)}`
  }

  // normaliseStreams deduplicates and caps at 40 candidates.
  const many = Array.from({ length: 50 }, (_, i) => ({ url: `https://cdn.example.com/v${i}.m3u8` }))
  many.push({ url: 'https://cdn.example.com/v0.m3u8' })
  const list = normaliseStreams(many, '1-p', 'P')
  if (list.length !== 40) return `normaliseStreams length = ${list.length}, want 40 cap`

  // sanitise handles cycles, BigInt, depth > 12, and __proto__ without throwing or mutating prototype.
  const cyclic = { big: 42n, fn: () => {}, badNum: Number.NaN }
  cyclic.self = cyclic
  Object.defineProperty(cyclic, '__proto__', { value: { polluted: true }, enumerable: true })
  const clean = sanitise(cyclic)
  const serialized = JSON.stringify(clean)
  if (!serialized.includes('"big":"42"') || clean.self !== null || clean.badNum !== null || ({}).polluted) {
    return `sanitise produced unexpected output: ${serialized}`
  }
  return null
}

// --- 6. an in-flight getStreams survives a swap ---

probes['an in-flight getStreams resolves against its own module after a swap'] = async () => {
  fixture.routes.set('/slow.js', SOUND)
  const first = await build([
    { id: '5', base_url: base, enabled: true, providers: [{ id: 'slow', filename: 'slow.js' }] },
  ])
  const before = first.registry.get('5-slow')
  const inFlight = before.module.getStreams('603', 'movie', 0, 0)

  fixture.routes.set('/slow.js', SOUND_V2)
  const second = await build([
    { id: '5', base_url: base, enabled: true, providers: [{ id: 'slow', filename: 'slow.js' }] },
  ])
  const after = second.registry.get('5-slow')
  if (after.module === before.module) return 'the second build reused the old module object'

  const [oldRows, newRows] = await Promise.all([inFlight, after.module.getStreams('603', 'movie', 0, 0)])
  if (oldRows[0].value !== 'v1') return `the in-flight call returned ${oldRows[0].value}`
  if (newRows[0].value !== 'v2') return `the new module returned ${newRows[0].value}`
  return null
}

// --- 7. flattening and config.json ---

probes['a nested filename is flattened and config.json is beside the bundle'] = async () => {
  fixture.routes.set('/providers/live/channels.js', SOUND)
  const result = await build([
    {
      id: '6',
      base_url: base,
      enabled: true,
      providers: [{ id: 'm3u.live.addon', filename: 'providers/live/channels.js' }],
    },
  ])
  const entry = result.loaded.find((p) => p.provider_id === 'm3u.live.addon')
  if (!entry) return `did not load: ${JSON.stringify(result.failed)}`
  // Asserted on the directory, not on a response field: the property is what
  // landed on disk, and the wire shape stays as the brief specifies it.
  const names = await readdir(result.dir)
  const landed = names.filter((n) => n.endsWith('.cjs'))
  if (!landed.some((n) => /^[0-9a-f]{8}-m3u_live_addon\.cjs$/.test(n))) {
    return `local name was ${JSON.stringify(landed)}`
  }
  if (landed.some((n) => n.includes('/'))) return 'a nested path survived flattening'
  // Copied BEFORE the first require, so it is there for a bundle that reads it at
  // evaluation time.
  const copied = JSON.parse(await readFile(join(result.dir, 'config.json'), 'utf8'))
  if (!copied.api_keys?.tmdb) return 'config.json was not copied into the generation'
  return null
}

// --- 8. a filename that escapes is refused ---

probes['a filename containing .. is refused'] = async () => {
  const result = await build([
    {
      id: '8',
      base_url: `${base}/nested/`,
      enabled: true,
      providers: [{ id: 'escape', filename: '../../etc/passwd' }],
    },
  ])
  const failure = result.failed.find((f) => f.provider_id === 'escape')
  if (!failure) return 'the escaping filename was not refused'
  if (failure.error !== 'invalid bundle filename') return `error text was ${JSON.stringify(failure.error)}`
  return null
}

// --- 9. a disabled manifest is never fetched, and appears in neither list ---

probes['a manifest sent with enabled:false is never fetched and never reported'] = async () => {
  fixture.routes.set('/used.js', SOUND)
  fixture.routes.set('/unused.js', bundle('unused', 'v1'))
  const before = fixture.requests.length
  const result = await build([
    { id: '9', base_url: base, enabled: true, providers: [{ id: 'used', filename: 'used.js' }] },
    { id: '10', base_url: base, enabled: false, providers: [{ id: 'unused', filename: 'unused.js' }] },
  ])
  const fetched = fixture.requests.slice(before)
  if (fetched.some((u) => u.includes('unused'))) return 'a disabled manifest’s bundle was fetched'
  if (result.loaded.some((p) => p.provider_id === 'unused')) return 'a disabled manifest was loaded'
  if (result.failed.some((p) => p.provider_id === 'unused')) return 'a disabled manifest was reported as failed'
  if (result.loaded.length !== 1) return 'the enabled manifest did not load'
  return null
}

// --- 10. pool() sorts deterministically in alphabetical order across manifests ---

probes['pool sorts deterministically in alphabetical order with namespaced keys'] = async () => {
  fixture.routes.set('/p-z.js', bundle('provider-z', 'v1'))
  fixture.routes.set('/p-a.js', bundle('provider-a', 'v1'))
  fixture.routes.set('/p-m.js', bundle('provider-m', 'v1'))

  const result = await build([
    {
      id: '11',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'provider-z', filename: 'p-z.js', categories: ['movie'] },
        { id: 'provider-a', filename: 'p-a.js', categories: ['movie'] },
        { id: 'provider-m', filename: 'p-m.js', categories: ['movie'] },
      ],
    },
  ])
  const pool = result.registry.pool('movie')
  if (pool.length !== 3) return `expected three providers, got ${pool.length}`
  const got = pool.map((p) => p.id).join(',')
  if (got !== '11-provider-a,11-provider-m,11-provider-z') {
    return `pool order was ${got}, want alphabetical 11-provider-a,11-provider-m,11-provider-z`
  }

  // Starting with an empty rootDir starts cleanly with an empty panel registry.
  const emptyDir = await mkdtemp(join(tmpdir(), 'empty-registry-check-'))
  try {
    const emptyBoot = await loadInitialRegistry({ rootDir: emptyDir, log: quiet })
    if (emptyBoot.registry.source !== 'panel') return `empty boot source was ${emptyBoot.registry.source}`
    if (emptyBoot.registry.size !== 0) return `empty boot loaded ${emptyBoot.registry.size} providers`
  } finally {
    await rm(emptyDir, { recursive: true, force: true })
  }
  return null
}

// --- 11. the downloader's own policy check is real, not decoration ---

probes['a URL the policy refuses never reaches the wire'] = async () => {
  // Being inside runWithConnectExemption approves the SOCKET, not the URL, and
  // downloadBundle must consult assertFetchable on every hop regardless.
  //
  // Asserted on the fetch implementation, not on the outcome, and that is
  // deliberate: with the same host set on both halves the socket guard and the
  // policy check refuse the same URLs, so an outcome-based probe cannot tell
  // them apart — measured, deleting downloadBundle's assertFetchable call left
  // every other probe in this file passing. Counting the calls can, because the
  // one thing the socket guard cannot do is stop a request from being attempted.
  fixture.routes.set('/never.js', SOUND)
  let attempts = 0
  const result = await downloadBundle(`http://user:pw@127.0.0.1:${fixture.port}/never.js`, {
    allowHosts: new Set(['127.0.0.1']),
    fetchImpl: async (...args) => {
      attempts++
      return fetch(...args)
    },
    log: { warn() {}, log() {}, info() {}, error() {} },
  })
  if (!result.error) return 'a URL carrying credentials was downloaded'
  if (result.error !== 'download failed') return `error text was ${JSON.stringify(result.error)}`
  if (attempts !== 0) return `the refused URL was sent to the network ${attempts} time(s)`
  return null
}

// --- 12. a restart restores a registry that can actually answer ---

probes['a committed generation restores with categories, so the pool is not empty'] = async () => {
  // Commit metadata carries categories and display names alongside the hashed
  // filenames so a restart restores usable category pools rather than empty ones.
  fixture.routes.set('/restore.js', SOUND)
  const build1 = await build([
    {
      id: '20',
      base_url: base,
      enabled: true,
      providers: [{ id: 'restorable', name: 'Restorable', filename: 'restore.js', categories: ['movie'] }],
    },
  ])
  if (build1.loaded.length !== 1) return `setup build failed: ${JSON.stringify(build1.failed)}`

  // Exactly what the server does after a swap.
  await commitBuild({ rootDir, generation: build1.generation, entries: build1.loaded, log: quiet })

  // Then what a fresh process does at boot.
  const snapshot = await readSnapshot({ rootDir, log: quiet })
  const restored = await loadInitialRegistry({ rootDir, log: quiet })

  if (!snapshot) return 'the committed generation was not readable'
  if (restored.registry.source !== 'panel') return `a restart fell back to ${restored.registry.source}`
  if (restored.registry.generation !== build1.generation) return 'the restored generation number is wrong'
  const pool = restored.registry.pool('movie')
  if (pool.length === 0) return 'the restored registry has an EMPTY movie pool, which serves no streams'
  if (pool[0].providerId !== 'restorable') return `the restored pool holds ${pool[0].providerId}`
  if (pool[0].name !== 'Restorable') return `the display name was lost: ${pool[0].name}`
  return null
}

// --- 13. no bundle error text reaches a response ---

const LEAKY = `throw new Error('could not fetch https://cdn.example/x.m3u8?token=LEAKED-SECRET')\n`

probes['a bundle that throws with a URL in its message does not leak it'] = async () => {
  // `failed[].error` on the sync answer was already a fixed string. The leak was
  // one layer down: the registry entry kept the bundle's OWN exception text, and
  // registry.failed() is serialised by BOTH GET /registry and GET /healthz. A
  // scraper's throw message routinely embeds the URL it was fetching, and that
  // URL carries a per-session token — so this put a live stream URL on two
  // routes that the sync answer itself had scrubbed. Measured before the fix.
  fixture.routes.set('/leaky.js', LEAKY)
  const result = await build([
    { id: '30', base_url: base, enabled: true, providers: [{ id: 'leaky', filename: 'leaky.js' }] },
  ])
  const wire = JSON.stringify(result.failed)
  if (wire.includes('LEAKED-SECRET')) return 'the sync answer leaked the bundle’s exception text'
  if (!wire.includes('no usable getStreams')) return `the wire error was ${wire}`

  // The half that actually leaked.
  const exposed = JSON.stringify(result.registry.failed())
  if (exposed.includes('LEAKED-SECRET')) return '/healthz and /registry leaked the bundle’s exception text'
  const exposedHealth = JSON.stringify(result.registry.health())
  if (exposedHealth.includes('LEAKED-SECRET')) return '/healthz leaked the bundle’s exception text'
  return null
}

// --- 14. poolOrdered: the server's preference reorders, never excludes ------

probes['poolOrdered puts the requested providers first and keeps the rest alphabetically ordered'] = async () => {
  // Three providers sorted alphabetically by pool() ("aaa", "bbb", "ccc") so
  // any difference the reordering makes comes solely from poolOrdered().
  fixture.routes.set('/o-a.js', bundle('aaa', 'v1'))
  fixture.routes.set('/o-b.js', bundle('bbb', 'v1'))
  fixture.routes.set('/o-c.js', bundle('ccc', 'v1'))
  const built = await build([
    {
      id: '40',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'aaa', filename: 'o-a.js', categories: ['movie'] },
        { id: 'bbb', filename: 'o-b.js', categories: ['movie'] },
        { id: 'ccc', filename: 'o-c.js', categories: ['movie'] },
      ],
    },
  ])
  const registry = built.registry
  const ids = (list) => list.map((p) => p.id)

  const plain = ids(registry.pool('movie'))
  if (plain.join(',') !== '40-aaa,40-bbb,40-ccc') {
    return `pool() is not alphabetical, so this probe cannot attribute a difference: ${plain}`
  }

  // The requested one moves to the front; the rest keep their relative order.
  const ordered = ids(registry.poolOrdered('movie', { order: ['40-ccc'] }))
  if (ordered.join(',') !== '40-ccc,40-aaa,40-bbb') {
    return `order ["40-ccc"] gave ${ordered}`
  }

  // Two named ones keep the CALLER's order, not the pool's.
  const two = ids(registry.poolOrdered('movie', { order: ['40-ccc', '40-aaa'] }))
  if (two.join(',') !== '40-ccc,40-aaa,40-bbb') return `order ["40-ccc","40-aaa"] gave ${two}`

  // Nothing named: every provider is still asked, so the list is pool() unchanged.
  const none = ids(registry.poolOrdered('movie', {}))
  if (none.join(',') !== plain.join(',')) return `an empty order changed the pool: ${none}`

  // An id from another media type (or an unknown one) is ignored rather than
  // reported: Go ranks the whole registry, so this is the normal case.
  const foreign = ids(registry.poolOrdered('movie', { order: ['99-not-in-pool', '40-bbb'] }))
  if (foreign.join(',') !== '40-bbb,40-aaa,40-ccc') return `a foreign id disturbed the pool: ${foreign}`

  // A repeated id names one provider once, so a caller echoing its own list twice
  // cannot shift the tail.
  const repeated = ids(registry.poolOrdered('movie', { order: ['40-bbb', '40-bbb'] }))
  if (repeated.join(',') !== '40-bbb,40-aaa,40-ccc') return `a repeated id gave ${repeated}`

  // An ORDER that names only the last provider must still leave all three in the
  // list: this is the difference between an ordering and a filter, and it is the
  // one the cache's survival depends on.
  if (ordered.length !== 3) return `an ordering dropped providers: ${ordered}`
  return null
}

probes['poolOrdered applies the cap after reordering, and cap 0 means no cap'] = async () => {
  const registry = (await build([
    {
      id: '41',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'aaa', filename: 'o-a.js', categories: ['movie'] },
        { id: 'bbb', filename: 'o-b.js', categories: ['movie'] },
        { id: 'ccc', filename: 'o-c.js', categories: ['movie'] },
      ],
    },
  ])).registry
  const ids = (list) => list.map((p) => p.id)

  // Cap alone: a prefix of the ranked pool.
  const capped = ids(registry.poolOrdered('movie', { cap: 2 }))
  if (capped.join(',') !== '41-aaa,41-bbb') return `cap 2 gave ${capped}`

  // Cap 0 and a missing cap both mean "no cap". Slicing with 0 would return an
  // empty pool, which reads to the viewer as "this title has no sources".
  if (ids(registry.poolOrdered('movie', { cap: 0 })).length !== 3) return 'cap 0 returned an empty pool'
  if (ids(registry.poolOrdered('movie', {})).length !== 3) return 'a missing cap trimmed the pool'

  // The order of the two operations: trimming BEFORE the move would drop exactly
  // the provider the caller asked for first. With cap 1 and order ["41-ccc"], the
  // answer must be ccc — not the top of the ranked pool.
  const allowed = ids(registry.poolOrdered('movie', { order: ['41-ccc'], exclude: ['41-ccc'], cap: 2 }))
  if (allowed.length !== 2 || allowed.includes('41-ccc')) return 'quarantine did not precede ordering and cap'
  const cappedAndOrdered = ids(registry.poolOrdered('movie', { order: ['41-ccc'], cap: 1 }))
  if (cappedAndOrdered.join(',') !== '41-ccc') {
    return `cap 1 with order ["41-ccc"] gave ${cappedAndOrdered}, so the cap was applied before the reorder`
  }

  // Stable and total: two calls produce byte-identical lists.
  const first = JSON.stringify(registry.poolOrdered('movie', { order: ['41-ccc', '41-aaa'], cap: 2 }))
  const second = JSON.stringify(registry.poolOrdered('movie', { order: ['41-ccc', '41-aaa'], cap: 2 }))
  if (first !== second) return 'poolOrdered is not stable across calls'
  return null
}

// --- 15. a manifest that declares a stream resource joins the pool as an addon -

probes['a manifest with has_http_streams adds one addon provider, and one without adds none'] = async () => {
  // The adapter has no bundle to download, so it has no providers[] row; this
  // synthetic entry is how it reaches the pool. Without it a manifest that serves
  // streams over HTTP contributes nothing at all, silently.
  const withStream = await build([
    { id: '50', base_url: 'https://addon.example', enabled: true, has_http_streams: true, providers: [] },
  ])
  const entry = withStream.registry.get('50-stream')
  if (!entry) return `the addon entry is absent: ${JSON.stringify(withStream.loaded)}`
  if (entry.adapter !== 'addon') return `the entry's adapter is ${entry.adapter}`
  if (entry.baseURL !== 'https://addon.example') return `its baseURL is ${entry.baseURL}`
  if (!entry.categories.includes('movie') || !entry.categories.includes('series')) {
    return `its categories are ${entry.categories}`
  }
  if (!withStream.registry.pool('movie').some((p) => p.id === '50-stream')) {
    return 'the addon entry is not in the movie pool'
  }

  // A manifest that does not declare the resource gets no adapter: one that
  // guessed would add a guaranteed-404 request per title to every fan-out.
  const withoutStream = await build([
    { id: '51', base_url: 'https://addon.example', enabled: true, providers: [] },
  ])
  if (withoutStream.registry.get('51-stream')) return 'a manifest without has_http_streams got an adapter'
  if (withoutStream.registry.loaded().length !== 0) return 'it loaded something anyway'
  return null
}

// --- 16. the real route table: a namespaced filter matches, a plain one does not

probes['POST /streams filters on the namespaced key and rejects the plain one'] = async () => {
  // Driven through createApp, not through the registry: the rule lives in
  // handleStreams (`wanted.has(p.id)`), and a probe that filtered the pool itself
  // would be testing its own copy of the line rather than the one that ships.
  //
  // Both halves are required. A filter that matches nothing looks EXACTLY like a
  // filter that works — a short list of streams with no error — so the positive
  // half alone proves nothing.
  fixture.routes.set('/f-a.js', bundle('aaa', 'v1'))
  const built = await build([
    {
      id: '60',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'aaa', filename: 'f-a.js', categories: ['movie'] },
        { id: 'bbb', filename: 'f-a.js', categories: ['movie'] },
      ],
    },
  ])

  const app = createApp({ registry: built.registry, log: quiet, configPath, rootDir })
  const server = http.createServer((req, res) => {
    app(req, res).catch(() => res.destroy())
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  const port = server.address().port

  // The check's OWN client connection to the fixture is subject to the same
  // socket guard as everything else (probe 1 exists to prove that), so the
  // requests below run inside the exemption for 127.0.0.1. Without this the
  // probe fails with "blocked URL: 127.0.0.1 is a non-public address" before it
  // ever reaches the route it is testing.
  const post = (body) =>
    runWithConnectExemption(['127.0.0.1'], () =>
      new Promise((resolve, reject) => {
        const req = http.request(
          { host: '127.0.0.1', port, path: '/streams', method: 'POST', headers: { 'content-type': 'application/json' } },
          (res) => {
            let text = ''
            res.on('data', (c) => (text += c))
            res.on('end', () => {
              try {
                resolve(JSON.parse(text))
              } catch (e) {
                reject(e)
              }
            })
          }
        )
        req.on('error', reject)
        req.end(JSON.stringify(body))
      })
    )

  try {
    // Namespaced: the named provider answers, and nothing else is asked.
    const namespaced = await post({ id: '603', type: 'movie', providers: ['60-aaa'] })
    const kept = namespaced.streams.map((s) => s.provider)
    if (kept.length === 0) {
      return `a namespaced filter returned no candidates: ${JSON.stringify(namespaced.failed)}`
    }
    if (kept.some((p) => p !== '60-aaa')) return `a filter for 60-aaa also returned ${kept}`

    // Plain: matches nothing, and the caller is told so rather than left to infer
    // it from an empty list.
    const plain = await post({ id: '603', type: 'movie', providers: ['aaa'] })
    if (plain.streams.length !== 0) return `a plain id matched something: ${JSON.stringify(plain.streams)}`
    const failure = plain.failed.find((f) => f.provider === 'aaa')
    if (!failure) return `a plain id was not reported in failed: ${JSON.stringify(plain.failed)}`
    if (failure.error !== 'provider unavailable for this media type') {
      return `the failure text was ${JSON.stringify(failure.error)}`
    }

    // And the wire carries provider_name, which is what Go decodes into Display.
    // Asserted on the real handler's output rather than on the normaliser's return
    // value, so a break in the fanOutStreams join shows up here too.
    const named = (await post({ id: '603', type: 'movie', providers: ['60-aaa'] })).streams[0]
    if (!('provider_name' in named)) return 'the wire candidate has no provider_name'
    if (named.provider_name !== 'aaa') {
      return `provider_name = ${JSON.stringify(named.provider_name)}, want the manifest's name`
    }

    // `order` and `cap` are accepted on the real path, and an unknown `order` id
    // does not turn the request into a 400: Go ranks the whole registry.
    const ordered = await post({ id: '603', type: 'movie', order: ['99-nope', '60-bbb'], cap: 1 })
    if (!Array.isArray(ordered.streams)) return 'an order/cap request did not answer'
    return null
  } finally {
    await new Promise((resolve) => server.close(resolve))
  }
}

// --- 17. anime pool includes series providers for manifests without anime ---

probes['anime pool includes series providers when a manifest declares no anime category'] = async () => {
  fixture.routes.set('/m1-s.js', bundle('provider-a', 'v1'))
  fixture.routes.set('/m2-s.js', bundle('provider-b', 'v1'))
  fixture.routes.set('/m2-a.js', bundle('provider-c', 'v1'))
  const built = await build([
    {
      id: '80',
      base_url: base,
      enabled: true,
      providers: [{ id: 'provider-a', filename: 'm1-s.js', categories: ['movie', 'series'] }],
    },
    {
      id: '81',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'provider-b', filename: 'm2-s.js', categories: ['series'] },
        { id: 'provider-c', filename: 'm2-a.js', categories: ['anime'] },
      ],
    },
  ])
  const animeIds = built.registry.pool('anime').map((p) => p.id)
  if (!animeIds.includes('80-provider-a')) return `80-provider-a missing from anime pool: ${animeIds}`
  if (!animeIds.includes('81-provider-c')) return `81-provider-c missing from anime pool: ${animeIds}`
  if (animeIds.includes('81-provider-b')) return `81-provider-b leaked into anime pool despite manifest having explicit anime: ${animeIds}`
  return null
}

// --- 18. a live channel is asked by the bundle's own id, not a TMDB id ---

probes['POST /live/streams asks one named bundle with its own id and rejects what it cannot serve'] = async () => {
  // The bundle echoes what it was called with into the URL, so the probe sees the
  // id verbatim (`tv:channel-1` is not numeric, which is why /streams cannot carry
  // it) and the type the route promised ("tv").
  const LIVE = `
module.exports = {
  getStreams: async (id, type) => [{ url: 'https://live.example/' + encodeURIComponent(id) + '/' + type + '.m3u8', isHls: true, quality: '1080p' }],
}
`
  const BROKEN = `module.exports = { getStreams: async () => ({ not: 'a list' }) }\n`
  fixture.routes.set('/live.js', LIVE)
  fixture.routes.set('/broken.js', BROKEN)
  const built = await build([
    {
      id: '90',
      base_url: base,
      enabled: true,
      providers: [
        { id: 'tv', filename: 'live.js', categories: ['series'], name: 'Live TV Addon' },
        { id: 'broken', filename: 'broken.js', categories: ['series'] },
      ],
    },
  ])

  const app = createApp({ registry: built.registry, log: quiet, configPath, rootDir })
  const server = http.createServer((req, res) => {
    app(req, res).catch(() => res.destroy())
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  const port = server.address().port

  const post = (body) =>
    runWithConnectExemption(['127.0.0.1'], () =>
      new Promise((resolve, reject) => {
        const req = http.request(
          { host: '127.0.0.1', port, path: '/live/streams', method: 'POST', headers: { 'content-type': 'application/json' } },
          (res) => {
            let text = ''
            res.on('data', (c) => (text += c))
            res.on('end', () => {
              try {
                resolve({ status: res.statusCode, body: JSON.parse(text) })
              } catch (e) {
                reject(e)
              }
            })
          }
        )
        req.on('error', reject)
        req.end(JSON.stringify(body))
      })
    )

  try {
    const ok = await post({ provider: '90-tv', id: 'tv:channel-1' })
    if (ok.status !== 200) return `a live request answered ${ok.status}: ${JSON.stringify(ok.body)}`
    const [stream] = ok.body.streams ?? []
    if (!stream) return `a live request returned no stream: ${JSON.stringify(ok.body)}`
    if (stream.url !== 'https://live.example/tv%3Achannel-1/tv.m3u8') {
      return `the bundle was called with something else than the id and "tv": ${stream.url}`
    }
    if (stream.provider !== '90-tv' || stream.format !== 'hls') {
      return `wire candidate = ${JSON.stringify(stream)}`
    }

    // The same namespaced key /streams uses; a plain id names nothing.
    const plain = await post({ provider: 'tv', id: 'tv:channel-1' })
    if (plain.status !== 404 || plain.body.error !== 'provider_unavailable') {
      return `a plain provider id answered ${plain.status} ${JSON.stringify(plain.body)}`
    }
    const missingId = await post({ provider: '90-tv', id: '   ' })
    if (missingId.status !== 400) return `a blank id answered ${missingId.status}`
    const tooLong = await post({ provider: '90-tv', id: 'x'.repeat(201) })
    if (tooLong.status !== 400) return `a 201-char id answered ${tooLong.status}`

    // A bundle that answers something other than a list is a bundle fault, and the
    // wire text is the fixed string, never the bundle's own.
    const broken = await post({ provider: '90-broken', id: 'tv:x' })
    if (broken.status !== 502 || broken.body.detail !== 'provider failed') {
      return `a non-list answer was ${broken.status} ${JSON.stringify(broken.body)}`
    }
    return null
  } finally {
    await new Promise((resolve) => server.close(resolve))
  }
}

// --- run ---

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
    console.log(`FAIL  registry  ${name}: ${problem}`)
  } else {
    console.log(`PASS  registry  ${name}`)
  }
}

await rm(rootDir, { recursive: true, force: true })
fixture.server.close()
process.exit(failed === 0 ? 0 : 1)
