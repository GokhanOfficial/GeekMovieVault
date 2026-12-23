// Downloading, hashing and loading one provider package.
//
// Pure functions plus one bounded downloader, with no registry state: that is
// what makes it testable without starting a server or building a generation.
//
// A panel-managed manifest names a URL, and this file fetches the JavaScript
// behind it and this process executes it. That is the whole risk of the phase,
// and every rule below is a piece of the mitigation.

import { createHash, randomUUID } from 'node:crypto'
import { mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { basename, join, sep } from 'node:path'

import { assertFetchable, runWithConnectExemption } from './fetch-guard.js'

// HOOK_NAMES is the contract a bundle must satisfy to be usable at all. It lives
// here rather than in registry.js because this is the module that inspects a
// module's exports; registry.js re-exports it for its own callers.
export const HOOK_NAMES = ['getStreams', 'getCatalog', 'getMeta']

/** MAX_BUNDLE_BYTES caps one bundle. Measured: the largest is a few hundred KiB. */
export const MAX_BUNDLE_BYTES = 2 * 1024 * 1024

/** MAX_BUNDLES caps one sync across all configured manifests. */
export const MAX_BUNDLES = 512

/** MAX_REDIRECTS mirrors fetch-guard's followRedirects bound. */
const MAX_REDIRECTS = 5

const REDIRECT_STATUSES = new Set([301, 302, 303, 307, 308])

const requireFromSidecar = createRequire(import.meta.url)
const protectedGlobals = [
  'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval',
  'setImmediate', 'clearImmediate', 'fetch', 'Promise', 'JSON',
]

/**
 * localBundleName builds the on-disk name for a bundle.
 *
 * The content hash is IN the name, not merely recorded beside it. Node's require
 * cache is keyed by absolute path, so re-downloading new bytes to the same path
 * returns the OLD module object and the update silently does nothing. Distinct
 * content gets a distinct name; forgetBundles drops the modules of old generations.
 */
export function localBundleName(id, sha256) {
  const digest = String(sha256 || '').replace(/[^0-9a-f]/gi, '').toLowerCase()
  if (digest.length < 8) {
    throw new Error('localBundleName needs at least 8 hex characters of a sha256')
  }
  return `${digest.slice(0, 8)}-${sanitisedId(id)}.cjs`
}

/**
 * sanitisedId maps everything outside [a-z0-9_-] to "_" and truncates to 40.
 *
 * Manifest ids are third-party strings, and a "../" in one must not become a
 * path. The result is never empty: a name with no usable characters becomes
 * "bundle" rather than a bare ".cjs" that would collide with every other one.
 */
export function sanitisedId(id) {
  const cleaned = String(id || '')
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, '_')
    .replace(/^_+|_+$/g, '')
  return cleaned.slice(0, 40) || 'bundle'
}

/**
 * loadBundle requires one downloaded bundle and reports what it exports.
 *
 * The `.cjs` extension is load-bearing: sidecar/package.json is `"type":"module"`,
 * so a `.js` file is loaded as ESM and its CommonJS `module.exports` is discarded
 * in favour of an empty namespace. The Module-namespace check turns that silent
 * "provider answers nothing for every title" into a named error.
 */
export function loadBundle(absPath, { providerId, log = console } = {}) {
  // Save the installed fetch guard and the current timers at evaluation time.
  const saved = new Map(protectedGlobals.map((key) => [key, globalThis[key]]))
  let mod
  try {
    mod = requireFromSidecar(absPath)
  } catch (e) {
    return { error: e && e.message ? e.message : String(e) }
  } finally {
    const changed = []
    for (const [key, value] of saved) {
      if (globalThis[key] === value) continue
      globalThis[key] = value
      changed.push(key)
    }
    if (changed.length) {
      const id = providerId || basename(absPath, '.cjs')
      const label = /^[a-zA-Z0-9._-]{1,128}$/.test(id) ? id : 'unknown'
      log.warn(`provider ${label} restored globals: ${changed.join(', ')}`)
    }
  }
  if (mod && mod[Symbol.toStringTag] === 'Module') {
    return {
      error: `${absPath} was loaded as an ES module, so its CommonJS exports are unreachable; provider bundles must keep the .cjs extension`,
    }
  }
  const has = HOOK_NAMES.filter((name) => typeof mod?.[name] === 'function')
  if (!has.includes('getStreams')) {
    return {
      error: `exports no usable getStreams (has: ${Object.keys(mod || {}).join(',') || 'nothing'})`,
    }
  }
  return { module: mod, has }
}

/**
 * forgetBundles releases the modules of every generation under `rootDir` but `keepDir`.
 *
 * Node keeps a required module for the life of the process, and every sync requires a
 * whole new generation: without this, each panel edit adds one more copy of every
 * bundle until the container's memory limit. An in-flight call holds its own reference
 * and finishes undisturbed. Both paths must be real paths, as the cache keys are.
 */
export function forgetBundles(rootDir, keepDir) {
  const cache = requireFromSidecar.cache
  for (const [file, mod] of Object.entries(cache)) {
    if (!file.startsWith(rootDir + sep) || file.startsWith(keepDir + sep)) continue
    // The module that required it lists it too, and would keep it alive.
    const siblings = mod?.parent?.children ?? []
    const index = siblings.indexOf(mod)
    if (index >= 0) siblings.splice(index, 1)
    delete cache[file]
  }
}

/**
 * joinBundleURL joins a manifest's base_url with a provider's filename.
 *
 * Never string concatenation: a base_url with or without a trailing slash, and a
 * filename with or without a leading one, must both produce one URL. The
 * FILENAME is preserved verbatim (for example nested paths like
 * `providers/live/channels.js`) so an id-derived guess does not 404. Only nested
 * DIRECTORY structure is flattened, at write time, by the caller.
 *
 * Returns `{error}` rather than throwing so a caller can report one bad row
 * without aborting a whole sync.
 */
export function joinBundleURL(baseURL, filename) {
  const name = String(filename || '').trim().replace(/^\/+/, '')
  if (!name || name.includes('://')) return { error: 'invalid bundle filename' }

  let base
  let joined
  try {
    base = new URL(ensureTrailingSlash(baseURL))
    joined = new URL(name, base)
  } catch {
    return { error: 'invalid bundle filename' }
  }
  // A name that escapes the manifest's own path — a "../" before the join, or a
  // URL the parser resolves elsewhere. The WHATWG parser collapses ".." inside
  // the path, so the check has to be on where the result landed, not on the
  // characters of the input.
  if (joined.origin !== base.origin || !joined.pathname.startsWith(base.pathname)) {
    return { error: 'invalid bundle filename' }
  }
  return { url: joined.href }
}

function ensureTrailingSlash(raw) {
  const text = String(raw || '').trim()
  return text.endsWith('/') ? text : `${text}/`
}

/**
 * downloadBundle fetches one bundle under the policy guard and a size cap.
 *
 * Returns `{bytes, sha256}` on success, `{error}` otherwise, where
 * `missing: true` marks a 404/410 — the caller treats that as this provider not
 * existing rather than as a failure to report for ever.
 *
 * Every redirect hop is re-checked against assertFetchable with the same
 * allowHosts, and the whole exchange runs inside runWithConnectExemption so the
 * socket layer agrees with the policy. See the block comment in fetch-guard.js:
 * the policy check alone cannot reach a LAN host.
 */
export async function downloadBundle(url, { expectedSha256 = '', allowHosts, fetchImpl, log = console } = {}) {
  const hosts = allowHosts || new Set()
  const fetchFn = fetchImpl || globalThis.fetch

  return runWithConnectExemption(hosts, async () => {
    let current = url
    for (let hop = 0; hop <= MAX_REDIRECTS; hop++) {
      try {
        await assertFetchable(current, { allowHosts: hosts })
      } catch (e) {
        // Never echo the URL: a bundle URL can carry a token in its query.
        log.warn(`bundle refused by the fetch policy at hop ${hop}: ${e && e.message}`)
        return { error: 'download failed' }
      }

      let response
      try {
        response = await fetchFn(current, { redirect: 'manual' })
      } catch (e) {
        log.warn(`bundle download failed at hop ${hop}: ${e && e.message}`)
        return { error: 'download failed' }
      }

      if (REDIRECT_STATUSES.has(response.status)) {
        const location = response.headers.get('location')
        // The body must be consumed or the socket stays open — the same reason
        // fetch-guard's followRedirects drains a redirect response.
        await response.arrayBuffer().catch(() => {})
        if (!location) return { error: 'download failed' }
        current = new URL(location, current).href
        continue
      }

      if (response.status === 404 || response.status === 410) {
        await response.arrayBuffer().catch(() => {})
        return { error: 'download failed', missing: true }
      }
      if (response.status < 200 || response.status >= 300) {
        await response.arrayBuffer().catch(() => {})
        log.warn(`bundle download answered HTTP ${response.status}`)
        return { error: 'download failed' }
      }

      const read = await readCapped(response, MAX_BUNDLE_BYTES)
      if (read.error) {
        log.warn(`bundle too large or unreadable: ${read.error}`)
        return { error: 'download failed' }
      }

      const sha256 = createHash('sha256').update(read.bytes).digest('hex')
      const expected = String(expectedSha256 || '').trim().toLowerCase()
      if (expected && expected !== sha256) {
        // No hashes on the wire or in the operator's face: the panel shows this
        // exact string. The truncated digest goes to the log, which is not the
        // panel's surface.
        log.warn(`bundle hash mismatch (expected ${expected.slice(0, 8)}…, got ${sha256.slice(0, 8)}…)`)
        return { error: 'bundle hash changed' }
      }
      return { bytes: read.bytes, sha256 }
    }
    log.warn(`bundle download exceeded ${MAX_REDIRECTS} redirects`)
    return { error: 'download failed' }
  })
}

/**
 * readCapped reads a response body with a hard cap, enforced WHILE reading rather
 * than after: a Content-Length that lies must not get past this.
 */
async function readCapped(response, limit) {
  const declared = Number(response.headers.get('content-length'))
  if (Number.isFinite(declared) && declared > limit) {
    await response.arrayBuffer().catch(() => {})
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

/**
 * writeBundle writes one downloaded bundle into a directory and returns its path.
 *
 * Written to a temp name and renamed, so a crash mid-write leaves no half-file
 * that a later require would load: a partially written bundle is worse than a
 * missing one, because it fails at evaluation with a syntax error naming an
 * innocent line. The temp name is unique because downloads run in parallel and two
 * manifests may list the same provider with the same bytes.
 */
export async function writeBundle(dir, name, bytes) {
  await mkdir(dir, { recursive: true })
  const target = join(dir, name)
  const temp = `${target}.${randomUUID()}.part`
  await writeFile(temp, bytes)
  try {
    await rename(temp, target)
  } catch (e) {
    await rm(temp, { force: true })
    throw e
  }
  return target
}

/**
 * copyConfigInto copies the sidecar's config.json into a generation directory.
 *
 * Extension bundles that embed a shared config loader probe `<dir>/../config.json`,
 * `<dir>/../../config.json`, and `<dir>/config.json` before falling back to
 * remote config fetches or default keys. Copying the local config into every
 * generation directory before requiring bundles keeps them self-contained.
 */
export async function copyConfigInto(dir, sourcePath) {
  const body = await readFile(sourcePath)
  await mkdir(dir, { recursive: true })
  const target = join(dir, 'config.json')
  await writeFile(`${target}.part`, body)
  await rename(`${target}.part`, target)
  return target
}
