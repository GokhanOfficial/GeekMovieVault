// What the sidecar serves before the API has pushed a manifest sync.
//
// Boot order is strict: local config, global TMDB key, cheerio alias, and SSRF
// fetch guard must all be in place before any bundle is required. If a
// committed panel snapshot exists on disk, it is restored; otherwise the
// service starts cleanly with an empty registry and waits for POST /registry/sync.

import { join, resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

import { loadBundle } from './bundle-loader.js'
import { CONFIG_PATH, ensureProviderConfig } from './config-writer.js'
import { installCheerioAlias } from './cheerio-alias.js'
import { installFetchGuard } from './fetch-guard.js'
import { sealOwnModules } from './isolation.js'
import { Registry } from './registry.js'
import { readSnapshot } from './sync.js'

const HERE = dirname(fileURLToPath(import.meta.url))
const SIDECAR = resolve(HERE, '..')

/** REGISTRY_DIR holds the generation directories and state.json. */
export const REGISTRY_DIR = join(SIDECAR, 'registry')

/**
 * loadInitialRegistry returns the registry to serve at boot.
 *
 * 1. `ensureProviderConfig()` first, always: a bundle may read config.json at
 *    module-evaluation time.
 * 2. Expose TMDB_API_KEY on globalThis when set.
 * 3. Install the cheerio alias and the SSRF fetch guard, and close the sidecar's own
 *    modules to bundles, before the first require.
 * 4. Restore the last committed panel snapshot if it loads a usable provider.
 * 5. Otherwise start with an empty panel registry and keep the process up so
 *    it can receive POST /registry/sync from the Go API.
 */
export async function loadInitialRegistry({ rootDir = REGISTRY_DIR, log = console } = {}) {
  await ensureProviderConfig({ log })

  // Expose TMDB_API_KEY on globalThis as well as config.json so bundles that
  // read either location receive the operator-configured key.
  const tmdbKey = (process.env.TMDB_API_KEY || '').trim()
  if (tmdbKey) {
    globalThis.TMDB_API_KEY = tmdbKey
  }

  installCheerioAlias()
  installFetchGuard()
  sealOwnModules()

  const snapshot = await readSnapshot({ rootDir, log })
  if (snapshot) {
    const registry = await loadGeneration(snapshot, log)
    if (registry.loaded().length > 0 && hasStreams(registry)) {
      log.log(`registry: serving snapshot gen-${snapshot.generation} (${registry.loaded().length} providers)`)
      return { registry, configPath: CONFIG_PATH }
    }
    log.warn(`registry snapshot gen-${snapshot.generation} loaded no usable provider; starting empty`)
  } else {
    log.log('registry: no snapshot on disk; starting with empty panel registry')
  }

  return { registry: new Registry({ source: 'panel' }), configPath: CONFIG_PATH }
}

/**
 * loadGeneration requires every bundle a committed generation recorded.
 *
 * Each recorded provider names the local file it landed in, so the restore is a
 * lookup rather than a guess and preserves categories and display names.
 *
 * A file that no longer loads is recorded as failed, exactly as a sync would
 * record it, so `/healthz` shows the truth rather than dropping the row.
 */
async function loadGeneration(snapshot, log) {
  const registry = new Registry({
    source: 'panel',
    generation: snapshot.generation,
    lastSyncAt: null,
  })
  for (const recorded of snapshot.providers) {
    // An addon entry has no file to require — it answers over HTTP — so it is
    // rebuilt from what commitBuild recorded rather than skipped.
    if (recorded?.adapter === 'addon') {
      const key = recorded.id || `${recorded.manifest_id}-stream`
      registry.set(key, {
        id: key,
        providerId: recorded.provider_id || 'stream',
        manifestId: recorded.manifest_id || 'snapshot',
        name: recorded.name || recorded.provider_id || key,
        categories: Array.isArray(recorded.categories) ? recorded.categories : [],
        formats: [],
        has: ['getStreams'],
        adapter: 'addon',
        baseURL: recorded.base_url || '',
        loaded: true,
      })
      continue
    }
    // `local_name` is what buildRegistry emitted and commitBuild recorded; it is
    // the only way back to the file, because the name is `<sha8>-<id>.cjs`.
    const file = recorded?.local_name
    if (!file) continue
    const key = recorded.id || file.replace(/\.cjs$/, '')
    const entry = {
      id: key,
      providerId: recorded.provider_id || key,
      manifestId: recorded.manifest_id || 'snapshot',
      name: recorded.name || recorded.provider_id || key,
      categories: Array.isArray(recorded.categories) ? recorded.categories : [],
      formats: Array.isArray(recorded.formats) ? recorded.formats : [],
    }
    const result = loadBundle(join(snapshot.dir, file), { providerId: key, log })
    if (result.error) {
      // Fixed string, not result.error — see the same line in sync.js.
      registry.set(key, { ...entry, has: [], loaded: false, error: 'no usable getStreams' })
      log.warn(`registry: snapshot bundle ${file} no longer loads`)
      continue
    }
    registry.set(key, { ...entry, has: result.has, loaded: true, module: result.module })
  }
  log.log(`registry: restored gen-${snapshot.generation} (${registry.loaded().length} providers)`)
  return registry
}

function hasStreams(registry) {
  return registry.loaded().some((p) => p.has?.includes('getStreams'))
}
