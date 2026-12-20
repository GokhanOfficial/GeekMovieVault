// Holds the active provider registry and answers "which providers can do X".
//
// A loaded bundle is CommonJS build output whose `module.exports` exposes
// `{getStreams, getCatalog, getMeta}` (some export only a subset, e.g. only
// `getStreams`). A bundle that throws while loading is recorded as failed and
// skipped so one broken provider never brings the service down.

import { HOOK_NAMES } from './bundle-loader.js'

/**
 * sortPool orders providers alphabetically by un-namespaced providerId
 * (falling back to id), with full namespaced id as a deterministic tiebreaker.
 */
function sortPool(providers, keyOf = (p) => p.providerId ?? p.id) {
  return [...providers].sort((a, b) => {
    const cmp = String(keyOf(a)).localeCompare(String(keyOf(b)))
    if (cmp !== 0) return cmp
    return String(a.id).localeCompare(String(b.id))
  })
}

/**
 * @typedef {object} LoadedProvider
 * @property {string} id             namespaced working key: `<manifest_id>-<provider_id>`
 * @property {string} providerId     the manifest's own id, un-namespaced
 * @property {string} manifestId
 * @property {string} name           the display name the manifest gives
 * @property {string[]} categories
 * @property {string[]} has          hooks the bundle actually exports
 * @property {boolean} loaded
 * @property {string} [error]
 * @property {object} [module]
 */

export class Registry {
  /** @type {Map<string, LoadedProvider>} */
  #providers = new Map()

  /**
   * @param {object} [meta]
   * @param {'panel'} [meta.source]  what this snapshot was built from
   * @param {string|null} [meta.lastSyncAt]
   * @param {number|null} [meta.generation]
   */
  constructor({ source = 'panel', lastSyncAt = null, generation = null } = {}) {
    this.source = source
    this.lastSyncAt = lastSyncAt
    this.generation = generation
  }

  get size() {
    return this.#providers.size
  }

  // set exists because `#providers` is a private field: only the class body may
  // touch it, keeping the map private from callers.
  set(id, entry) {
    this.#providers.set(id, entry)
  }

  get(id) {
    return this.#providers.get(id)
  }

  all() {
    return [...this.#providers.values()]
  }

  loaded() {
    return this.all().filter((p) => p.loaded)
  }

  failed() {
    return this.all()
      .filter((p) => !p.loaded)
      .map((p) => ({ id: p.id, manifestId: p.manifestId, error: p.error || 'did not load' }))
  }

  /**
   * pool returns the loaded providers that serve a media type, sorted
   * deterministically in alphabetical order.
   *
   * The caller passes the project's media type ("movie" | "series" | "anime").
   * A provider that serves multiple categories appears in each matching pool.
   */
  pool(category) {
    const loaded = this.loaded()
    let matching
    if (category === 'anime') {
      // Some manifests explicitly tag anime bundles with "anime", while generic
      // TMDB manifests declare only ["movie", "series"] even for anime-capable
      // providers. For any manifest that declares no explicit "anime" bundle,
      // include its "series" providers in the anime pool.
      const manifestsWithAnime = new Set(
        loaded
          .filter((p) => p.adapter !== 'addon' && p.categories.includes('anime'))
          .map((p) => p.manifestId ?? '')
      )
      matching = loaded.filter(
        (p) =>
          p.categories.includes('anime') ||
          (p.categories.includes('series') && !manifestsWithAnime.has(p.manifestId ?? ''))
      )
    } else {
      matching = loaded.filter((p) => p.categories.includes(category))
    }
    return sortPool(matching, (p) => p.providerId ?? p.id)
  }

  /**
   * poolOrdered is `pool` with the caller's preference applied on top.
   *
   * `order` names namespaced provider keys (`<manifest_id>-<provider_id>`), the
   * same spelling `Source.Provider` carries and `body.providers` filters on, and
   * it is an ORDERING, not a filter: a provider it does not name is still asked,
   * just after the named ones.
   *
   * `cap` is applied AFTER reordering and only when positive.
   *
   * Total and stable: same pool, same order, same cap -> byte-identical list.
   *
   * @param {string} category
   * @param {{order?: string[], exclude?: string[], cap?: number}} [preference]
   * @returns {object[]}
   */
  poolOrdered(category, { order, cap, exclude = [] } = {}) {
    const skipped = new Set(exclude)
    const base = this.pool(category).filter((p) => !skipped.has(p.id))
    if (!Array.isArray(order) || order.length === 0) {
      return applyCap(base, cap)
    }

    const byId = new Map(base.map((p) => [p.id, p]))
    const front = []
    const seen = new Set()
    for (const id of order) {
      if (typeof id !== 'string') continue
      // Not in this pool (wrong category, unloaded, or simply unknown) — skipped
      // rather than reported, because callers rank the whole registry.
      if (seen.has(id)) continue
      const provider = byId.get(id)
      if (!provider) continue
      seen.add(id)
      front.push(provider)
    }
    const rest = base.filter((p) => !seen.has(p.id))
    return applyCap(front.concat(rest), cap)
  }

  health() {
    return {
      ok: this.loaded().length > 0,
      source: this.source,
      generation: this.generation,
      lastSyncAt: this.lastSyncAt,
      providers: this.all().map((p) => ({
        id: p.id,
        loaded: p.loaded,
        has: p.has,
        categories: p.categories,
        ...(p.error ? { error: p.error } : {}),
      })),
    }
  }

  catalogue() {
    return {
      source: this.source,
      generation: this.generation,
      lastSyncAt: this.lastSyncAt,
      providers: this.all().map((p) => ({
        id: p.id,
        manifestId: p.manifestId ?? null,
        name: p.name ?? '',
        categories: p.categories,
        has: p.has,
        loaded: p.loaded,
      })),
    }
  }
}

/**
 * applyCap trims a pool to `cap` entries when cap is positive.
 *
 * `cap <= 0` and a missing cap both mean "no cap".
 */
function applyCap(pool, cap) {
  if (!Number.isFinite(cap) || cap <= 0) return pool
  return pool.slice(0, Math.floor(cap))
}

export { HOOK_NAMES }
