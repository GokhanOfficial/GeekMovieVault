// Building a provider registry from the panel's manifest list.
//
// This is the phase the plan names as riskiest: a panel text field becomes
// remote code execution inside this process. Every rule below exists to keep
// that sentence survivable, and the ordering rules are not stylistic — reorder
// them and the failure is silent.
//
// A build is always side-by-side: a fresh generation directory, fresh files,
// fresh module objects. Nothing already serving a request is touched. The swap
// itself lives in server.js, because it is the only thing that owns `current`.

import { mkdir, readdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'

import {
  copyConfigInto,
  downloadBundle,
  joinBundleURL,
  loadBundle,
  localBundleName,
  MAX_BUNDLES,
  writeBundle,
} from './bundle-loader.js'
import { Registry } from './registry.js'

/** STATE_FILE records which generation is live, so a restart need not wait for Go. */
const STATE_FILE = 'state.json'

/** DOWNLOAD_CONCURRENCY bounds how many bundles of one sync are fetched at a time. */
const DOWNLOAD_CONCURRENCY = 6

/**
 * buildRegistry downloads every enabled manifest's bundles into a new generation
 * directory and loads them.
 *
 * @param {object} opts
 * @param {Array} opts.manifests    exactly the array Go sends (see syncRequest)
 * @param {'panel'} [opts.source]
 * @param {Set<string>} [opts.allowHosts]  exact lowercased hosts from MANIFEST_HOST_ALLOWLIST
 * @param {string} opts.rootDir     `<sidecar>/registry`
 * @param {string} opts.configPath  the config.json ensureProviderConfig wrote
 * @param {string} [opts.statePath] defaults to `<rootDir>/state.json`
 * @param {object} [opts.log]
 * @param {Function} [opts.fetchImpl]  injection point for the check
 * @returns {Promise<{registry: Registry, loaded: Array, failed: Array, generation: number, dir: string}>}
 */
export async function buildRegistry({
  manifests,
  source = 'panel',
  allowHosts,
  rootDir,
  configPath,
  statePath,
  log = console,
  fetchImpl,
} = {}) {
  const state = statePath || join(rootDir, STATE_FILE)
  const generation = (await readGeneration(state)) + 1
  const dir = join(rootDir, `gen-${generation}`)

  // Order is load-bearing:
  //   1. the generation directory exists before anything is written into it;
  //   2. config.json is copied BEFORE the first require, because a bundle may
  //      read it at module-evaluation time before falling back to remote defaults;
  //   3. every bundle is downloaded before any is required, so a build that
  //      fails halfway costs no module evaluations at all.
  await mkdir(dir, { recursive: true })
  if (configPath) await copyConfigInto(dir, configPath)

  const registry = new Registry({ source, generation, lastSyncAt: new Date().toISOString() })
  const loaded = []
  const failed = []

  // The cap counts bundles actually attempted, not manifests: a hostile manifest
  // is one entry with a million providers.
  let attempted = 0
  const limit = limiter(DOWNLOAD_CONCURRENCY)
  const bundles = []

  for (const manifest of Array.isArray(manifests) ? manifests : []) {
    // A manifest the operator switched off must leave the pool entirely — not be
    // loaded and filtered later, because "loaded but ignored" still runs its code.
    // Missing `enabled` means an older caller, and the panel would have shown it
    // as on, so it is treated as on.
    if (manifest && manifest.enabled === false) continue

    const manifestId = String(manifest?.id ?? '')
    const baseURL = manifest?.base_url
    const providers = Array.isArray(manifest?.providers) ? manifest.providers : []

    // A manifest that declares a standard Stremio `stream` resource supplies
    // candidates over HTTP instead of through a bundle. It therefore has no row
    // in providers[] (there is no file to download), and this synthetic entry is
    // how it joins the pool: one provider per manifest, addressed by
    // `<manifest_id>-stream`, serving the movie and series pools.
    //
    // Only when the manifest says so. `has_http_streams` is recorded from the
    // manifest's own `resources[]` by internal/manifests, so a manifest that does
    // not declare the route gets no adapter and no guaranteed-failing request per
    // title. The default is false, and that is the safe direction: an absent flag
    // costs one addon nothing, while a wrongly-present one adds a 404 per
    // fan-out.
    //
    // The type restriction is a judgement, stated rather than hidden: the push
    // body carries no `types[]`, so this assumes the two types a stream addon
    // practically serves. Anime is deliberately excluded — it is TV in TMDB's
    // model and an addon that answers it would need its own declaration to say so.
    if (manifest?.has_http_streams === true || manifest?.hasHttpStreams === true) {
      const key = `${manifestId}-stream`
      const label = manifest?.label || manifestId || 'stream'
      registry.set(key, {
        id: key,
        providerId: 'stream',
        manifestId,
        name: label,
        categories: ['movie', 'series', 'anime'],
        // Reported, not assumed: hooks are what the routes check before calling a
        // provider, and this entry's "hook" is the adapter rather than a function.
        has: ['getStreams'],
        adapter: 'addon',
        baseURL,
        loaded: true,
      })
      loaded.push({
        id: key,
        manifest_id: manifestId,
        provider_id: 'stream',
        name: label,
        hooks: ['getStreams'],
        categories: ['movie', 'series', 'anime'],
        formats: [],
        sha256: '',
        adapter: 'addon',
        base_url: baseURL,
        // No local file: there is no bundle to restore. `local_name` stays empty
        // and loadGeneration skips entries without one, which is why this entry is
        // rebuilt from these two fields there instead.
        local_name: '',
      })
    }

    for (const entry of providers) {
      const providerId = String(entry?.id ?? '')
      // The namespaced key is what Go, the cache and the stats all key on. Two
      // manifests listing the same provider id must not collide. Measured
      // 2026-10-28: no collision exists across the two shipped manifests, so
      // this is a decision taken before one appears rather than after.
      const key = `${manifestId}-${providerId}`
      const categories = Array.isArray(entry?.categories) ? entry.categories : []
      const name = entry?.name || providerId

      if (attempted >= MAX_BUNDLES) {
        // `did not load` rather than a sixth string: the brief pins the wire
        // vocabulary at five, and CONTRACT.md documents those five. The log line
        // names the real reason, which is where an operator diagnosing a
        // truncated sync will look anyway.
        failed.push({ id: key, manifest_id: manifestId, provider_id: providerId, name, error: 'did not load' })
        log.warn(`provider ${key} skipped: the request listed more than ${MAX_BUNDLES} bundles`)
        continue
      }
      attempted++

      const bundle = { key, manifestId, providerId, name, categories, entry }
      bundle.file = limit(() => fetchBundle({ dir, baseURL, entry, providerId, allowHosts, fetchImpl, log }))
      bundles.push(bundle)
    }
  }

  await Promise.all(bundles.map((bundle) => bundle.file))

  for (const { key, manifestId, providerId, name, categories, entry, file } of bundles) {
    const fail = (error, detail) => {
      failed.push({ id: key, manifest_id: manifestId, provider_id: providerId, name, error })
      if (detail) log.warn(`provider ${key} not loaded: ${detail}`)
    }

    const { error, detail, absPath, localName, sha256 } = await file
    if (error) {
      fail(error, detail)
      continue
    }

    const result = loadBundle(absPath, { providerId: key, log })
    if (result.error) {
      fail('no usable getStreams', 'bundle evaluation or export check failed')
      registry.set(key, {
        id: key,
        providerId,
        manifestId,
        name,
        categories,
        has: [],
        loaded: false,
        // The wire string, NOT result.error. A bundle that throws at
        // evaluation carries its own message, and a scraper's message routinely
        // embeds the URL it was fetching — query token included. `registry.
        // failed()` is serialised by BOTH `GET /registry` and `GET /healthz`,
        // so the raw text there is a live stream URL on two routes. The full
        // text goes to the log, via fail()'s detail argument, which is where
        // it belongs. Measured before this: a bundle whose throw said
        // "could not fetch https://cdn.example/x.m3u8?token=LEAKED-SECRET"
        // put that whole string into /healthz.
        error: 'no usable getStreams',
      })
      continue
    }

    const formats = Array.isArray(entry?.formats) ? entry.formats : []
    registry.set(key, {
      id: key,
      providerId,
      manifestId,
      name,
      categories,
      formats,
      has: result.has,
      sha256,
      localName,
      loaded: true,
      module: result.module,
    })
    // snake_case on the wire, as the Go client decodes it. The in-memory
    // entries above stay camelCase; this is the one place the two shapes meet.
    loaded.push({
      id: key,
      manifest_id: manifestId,
      provider_id: providerId,
      name,
      hooks: result.has,
      categories,
      formats,
      sha256,
      // Not on the wire as far as any contract describes, but commitBuild
      // needs it to record which file a restored generation should require,
      // and deriving it later from the id would not work: the name carries the
      // content hash.
      local_name: localName,
    })
  }

  log.log(
    `registry build gen-${generation}: ${loaded.length} loaded, ${failed.length} failed from ${attempted} attempted`
  )
  return { registry, loaded, failed, generation, dir }
}

/** limiter returns a function that runs at most `max` async tasks at a time. */
function limiter(max) {
  let active = 0
  const waiting = []
  return async (task) => {
    if (active < max) active++
    else await new Promise((resolve) => waiting.push(resolve)) // inherits a finished task's slot
    try {
      return await task()
    } finally {
      const next = waiting.shift()
      if (next) next()
      else active--
    }
  }
}

/**
 * fetchBundle downloads one bundle into the generation directory. It never rejects:
 * the answer is the file, or `{error, detail}` with one of the wire's error strings.
 */
async function fetchBundle({ dir, baseURL, entry, providerId, allowHosts, fetchImpl, log }) {
  const joined = joinBundleURL(baseURL, entry?.filename)
  if (joined.error) return { error: 'invalid bundle filename' }

  try {
    const download = await downloadBundle(joined.url, {
      expectedSha256: entry?.expected_sha256,
      allowHosts,
      fetchImpl,
      log,
    })
    // A bundle that 404s is one provider that no longer exists, not a
    // reason to fail the manifest. It is still reported so the panel can
    // show it rather than silently dropping a row the operator configured.
    if (download.error) return { error: download.error, detail: download.missing ? 'not found upstream' : '' }

    // Flattened: the upstream path's directories are dropped and the local
    // name is derived from the content hash and the id. A nested path would
    // change how far a bundle's own `../config.json` probe walks.
    const localName = localBundleName(providerId, download.sha256)
    return { absPath: await writeBundle(dir, localName, download.bytes), localName, sha256: download.sha256 }
  } catch (e) {
    return { error: 'download failed', detail: (e && e.message) || 'failed' }
  }
}

/**
 * commitBuild records a generation as live and trims old ones.
 *
 * Called only after the swap has happened. `state.json` names the live
 * generation so a restart can serve it without waiting for Go, and the trim is
 * kept here rather than in buildRegistry so a build that does not swap leaves
 * every directory it might still be serving from alone.
 *
 * `entries` is the reason this function takes a payload rather than a number.
 * The generation directory holds files whose names are a content hash and a
 * sanitised id; it does not hold the provider's manifest id, its display name or
 * its categories, and `pool(category)` needs the last of those. Recording the
 * metadata here ensures a restart restores real pools instead of empty ones.
 */
export async function commitBuild({ rootDir, generation, entries, statePath, keep = 2, log = console } = {}) {
  const state = statePath || join(rootDir, STATE_FILE)
  const body = JSON.stringify(
    {
      generation,
      swappedAt: new Date().toISOString(),
      providers: Array.isArray(entries) ? entries : [],
    },
    null,
    2
  )
  await writeFile(`${state}.tmp`, body)
  await rename(`${state}.tmp`, state)

  await pruneGenerations({ rootDir, live: generation, keep, log })
}

/**
 * pruneGenerations deletes every generation except the newest `keep`.
 *
 * Never throws: a stale directory is not worth failing a sync over, and the two
 * newest are kept precisely because an in-flight fan-out may still hold a module
 * object from the one that just stopped being current.
 */
async function pruneGenerations({ rootDir, live, keep, log = console }) {
  let names
  try {
    names = await readdir(rootDir)
  } catch {
    return
  }
  const gens = names
    .map((n) => /^gen-(\d+)$/.exec(n))
    .filter(Boolean)
    .map((m) => ({ name: m[0], n: Number(m[1]) }))
    .sort((a, b) => b.n - a.n)

  const doomed = gens.filter((g) => g.n !== live).slice(Math.max(keep - 1, 0))
  for (const g of doomed) {
    try {
      await rm(join(rootDir, g.name), { recursive: true, force: true })
    } catch (e) {
      log.warn(`could not remove old generation ${g.name}: ${e && e.message}`)
    }
  }
}

/** readGeneration reads the persisted generation number, 0 when unreadable. */
export async function readGeneration(statePath) {
  try {
    const parsed = JSON.parse(await readFile(statePath, 'utf8'))
    return Number.isInteger(parsed?.generation) ? parsed.generation : 0
  } catch {
    return 0
  }
}

/**
 * readSnapshot returns the live generation's directory and the metadata
 * commitBuild recorded beside it.
 *
 * This is what lets a restart serve the last good registry immediately instead of
 * waiting for Go to push. An unreadable state file or a missing directory is not
 * an error: it means "nothing to restore", and startup starts with an empty
 * panel registry.
 *
 * `providers` is empty for a state file written before it was recorded. That is
 * treated as "nothing to restore" rather than as a registry of nameless
 * providers, because a restore without categories yields an empty pool — see
 * commitBuild.
 */
export async function readSnapshot({ rootDir, statePath, log = console } = {}) {
  const state = statePath || join(rootDir, STATE_FILE)
  let parsed
  try {
    parsed = JSON.parse(await readFile(state, 'utf8'))
  } catch {
    return null
  }
  const generation = parsed?.generation
  if (!Number.isInteger(generation)) return null
  const dir = join(rootDir, `gen-${generation}`)
  try {
    const names = await readdir(dir)
    return {
      generation,
      dir,
      files: names.filter((n) => n.endsWith('.cjs')),
      providers: Array.isArray(parsed?.providers) ? parsed.providers : [],
    }
  } catch {
    log.warn(`registry snapshot gen-${generation} is unreadable; falling back`)
    return null
  }
}
