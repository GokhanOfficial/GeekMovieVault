import type {
  AddonCard,
  AddonShelf,
  BrowseOut,
  Episode,
  Genre,
  GenresOut,
  HomeData,
  HomeHero,
  HomeMeta,
  MediaDetail,
  MediaItem,
  SearchOut,
  Season,
  Shelf,
  SourcesOut,
  StreamSource,
} from '../api/media'
import type { FavoriteOut, FavoritesOut } from '../api/favorites'
import type { User } from '../api/auth'
import type { IntegrationStatus, IntegrationSyncState, ProgressItem } from '../api/tracking'

/**
 * Test data factories.
 *
 * Every object is built through `satisfies`, so a change in `api/media.ts` or
 * `api/favorites.ts` that adds a field the backend sends becomes a *type*
 * error here instead of a silently wrong fixture: the factory stops compiling
 * until it sends a realistic payload again. That is the whole point — a
 * hand-written object literal in a test file drifts silently.
 *
 * The backend never returns `null` for a list column, it returns `[]`, so
 * every list here defaults to an empty array and never to null. A test that
 * needs the null case casts explicitly, which makes the exception visible.
 */

let nextId = 1
/**
 * Sequential, readable ids: `makeMediaItem()` → id 1, then 2, …
 *
 * The counter wraps at `idCeiling` so a test that mints a hundred catalogue
 * rows in a loop does not hand the next test a five-digit id — and so `reset()`
 * has to be called for a deterministic sequence either way.
 */
const idCeiling = 1000
function id(): number {
  const next = nextId
  nextId = nextId >= idCeiling ? 1 : nextId + 1
  return next
}

/**
 * A catalogue id in the shape the backend emits: `tmdb:<kind>:<n>`.
 *
 * Tests get the same readable sequence as before, wrapped in the real format,
 * because the id is now a value the app passes through opaquely — a fixture
 * that used "1" would let a component that treats it as a plain number keep
 * passing. The kind follows the media type so a fixture never contradicts its
 * own `type` field.
 */
function mediaId(type: MediaItem['type']): string {
  return `tmdb:${type}:${id()}`
}

/** Resets the id counter so ids in a test file are predictable. */
export function resetFactoryIds(): void {
  nextId = 1
}

export function makeMediaItem(overrides: Partial<MediaItem> = {}): MediaItem {
  const type = overrides.type ?? 'movie'
  const itemId = overrides.id ?? mediaId(type)
  const title = overrides.title ?? `Başlık ${itemId}`
  return {
    id: itemId,
    title,
    type,
    year: '2026',
    poster: `/poster/${itemId}.jpg`,
    backdrop: `/backdrop/${itemId}.jpg`,
    overview: `${title} konu özeti.`,
    vote_average: 7.4,
    release_date: '2026-01-01',
    original_title: title,
    genre_ids: [18],
    genres: [{ key: 'drama', label_tr: 'Dram' }],
    runtime: 134,
    ...overrides,
  } satisfies MediaItem
}

/**
 * One resolved playable source, as `/sources` reports it.
 *
 * `id` follows the backend's `provider:quality:<sha256[:16]>` shape so a
 * component that splits on the colons cannot pass a fixture it would fail on
 * live. The URL behind it does not exist client-side, by design.
 */
export function makeSource(overrides: Partial<StreamSource> = {}): StreamSource {
  return {
    id: 'provider-a:1080p:5b5d37e41cb3132d',
    provider: 'provider-a',
    // Mirrors what the API sends: the manifest's human name beside the working key.
    display: 'Provider A',
    quality: '1080p',
    format: 'hls',
    lang: '',
    ...overrides,
  }
}

export function makeSourcesOut(overrides: Partial<SourcesOut> = {}): SourcesOut {
  const sources = overrides.sources ?? [makeSource()]
  return {
    sources,
    count: sources.length,
    partial: false,
    missing_providers: [],
    ...overrides,
  } satisfies SourcesOut
}

export function makeEpisode(overrides: Partial<Episode> = {}): Episode {
  const number = overrides.episode_number ?? 1
  return {
    episode_number: number,
    name: `Bölüm ${number}`,
    overview: '',
    still: '',
    air_date: '2026-01-01',
    runtime: 45,
    ...overrides,
  }
}

export function makeSeason(overrides: Partial<Season> = {}): Season {
  const seasonNumber = overrides.season_number ?? 1
  return {
    season_number: seasonNumber,
    name: `Sezon ${seasonNumber}`,
    episodes: [makeEpisode()],
    ...overrides,
  }
}

export function makeMediaDetail(overrides: Partial<MediaDetail> = {}): MediaDetail {
  const item = makeMediaItem()
  return {
    id: item.id,
    title: item.title,
    type: item.type,
    year: item.year,
    poster: item.poster,
    backdrop: item.backdrop,
    overview: item.overview,
    vote_average: item.vote_average,
    release_date: item.release_date,
    original_title: item.original_title,
    genre_ids: item.genre_ids,
    genres: item.genres,
    seasons: [],
    cast: [],
    crew: [],
    runtime: item.runtime,
    tagline: '',
    status: '',
    is_favorite: false,
    ...overrides,
  } satisfies MediaDetail
}

export function makeFavorite(overrides: Partial<FavoriteOut> = {}): FavoriteOut {
  const item = overrides.item ?? makeMediaItem()
  return {
    id: id(),
    user_id: 1,
    media_id: item.id,
    media_type: item.type,
    created_at: '2026-09-26 12:00:00',
    item,
    genres: item.genres.map((genre) => ({ key: genre.key, label_tr: genre.label_tr })),
    resolved: true,
    ...overrides,
  }
}

export function makeFavorites(overrides: Partial<FavoritesOut> = {}): FavoritesOut {
  const items = overrides.items ?? [makeFavorite()]
  const counts: Record<string, number> = {}
  for (const favorite of items) {
    for (const genre of favorite.genres) counts[genre.key] = (counts[genre.key] ?? 0) + 1
  }
  return {
    items,
    counts,
    total: items.length,
    counted: Object.values(counts).reduce((sum, value) => sum + value, 0),
    sort: 'created_at',
    type: '',
    upstream_calls: 0,
    unresolved: 0,
    degraded: false,
    ...overrides,
  } satisfies FavoritesOut
}

export function makeGenre(overrides: Partial<Genre> = {}): Genre {
  return {
    key: 'drama',
    // TMDB numbers film and series genres separately: 18 is drama in both, but
    // 10759 (action) vs 28 shows the two spaces are genuinely different, so the
    // fixture carries both ids rather than one.
    movie_id: 18,
    tv_id: 18,
    label_tr: 'Dram',
    icon: 'film',
    group: 'dram',
    sort_order: 30,
    enabled: true,
    ...overrides,
  } satisfies Genre
}

export function makeShelf(overrides: Partial<Shelf> = {}): Shelf {
  return {
    key: 'new_releases',
    title: 'Son Filmler',
    subtitle: 'yeni eklenen filmler',
    variant: 'poster',
    items: [makeMediaItem()],
    ...overrides,
  } satisfies Shelf
}

export function makeHero(overrides: Partial<HomeHero> = {}): HomeHero {
  const item = overrides.item ?? makeMediaItem({ vote_average: 8.1 })
  return { item, backdrop: item.backdrop, badge: 'Öne çıkan', ...overrides }
}

export function makeHomeMeta(overrides: Partial<HomeMeta> = {}): HomeMeta {
  return {
    generated_at: '2026-09-26 12:00:00',
    cache_hit: false,
    upstream_calls: 3,
    upstream_ms: 412,
    failed_sections: [],
    degraded: false,
    version: 'test',
    ...overrides,
  }
}

export function makeHomeData(overrides: Partial<HomeData> = {}): HomeData {
  return {
    latest_movies: [],
    latest_series: [],
    latest_anime: [],
    latest_episodes: [],
    crime_movies: [],
    mystery_movies: [],
    action_movies: [],
    korean_series: [],
    animation_movies: [],
    hero: null,
    top_rated: [],
    genres: [],
    shelves: [],
    meta: makeHomeMeta(),
    ...overrides,
  } satisfies HomeData
}

/** One page of search results, the envelope `/media/search` answers with. */
export function makeSearchOut(overrides: Partial<SearchOut> = {}): SearchOut {
  const items = overrides.items ?? [makeMediaItem()]
  return {
    items,
    total: items.length,
    total_exact: true,
    has_next: false,
    page: 1,
    limit: 20,
    returned: items.length,
    query: '',
    type: '',
    ...overrides,
  } satisfies SearchOut
}

/** One page of `/media/browse` results, the discover page's envelope. */
export function makeBrowseOut(overrides: Partial<BrowseOut> = {}): BrowseOut {
  const items = overrides.items ?? [makeMediaItem()]
  return {
    items,
    total: items.length,
    // Every browse response now describes a real TMDB page, so the exact total
    // is the honest default; a test that needs the inexact case opts in.
    total_exact: true,
    has_next: false,
    page: 1,
    limit: 24,
    returned: items.length,
    sort: 'newest',
    sort_applied: 'tmdb_discover',
    strategy: 'tmdb_discover',
    genres: [],
    applied_filters: { type: '', genre: [], sort: 'newest', page: 1, limit: 24 },
    ...overrides,
  } satisfies BrowseOut
}

/** The genre dictionary `/media/genres` answers with. */
export function makeGenresOut(overrides: Partial<GenresOut> = {}): GenresOut {
  const genres = overrides.genres ?? [makeGenre()]
  return {
    genres,
    count: genres.length,
    source: 'database',
    version: 'test',
    ...overrides,
  } satisfies GenresOut
}

/** A row of GET /admin/users, which is a bare array of these. */
export function makeUser(overrides: Partial<User> = {}): User {
  return {
    id: id(),
    username: 'kullanici',
    display_name: null,
    is_admin: false,
    telegram_chat_id: null,
    created_at: '2026-01-01 00:00:00',
    ...overrides,
  } satisfies User
}

/** One card from an addon catalogue, with the addon's own opaque token. */
export function makeAddonCard(overrides: Partial<AddonCard> = {}): AddonCard {
  return {
    token: 'tok-tt14173636',
    title: 'Send Help',
    poster: 'https://cdn1.example/poster/small/tt14173636/img',
    year: '2026',
    type: 'movie',
    source: 'Popular',
    rating: 7.5,
    ...overrides,
  } satisfies AddonCard
}

/** One addon shelf, as `addon_shelves[]` carries it. */
export function makeAddonShelf(overrides: Partial<AddonShelf> = {}): AddonShelf {
  const items = overrides.items ?? [makeAddonCard()]
  return {
    key: 'addon:1:top',
    title: 'Popular',
    subtitle: 'Film · 1',
    source: 'Popular',
    type: 'movie',
    items,
    ...overrides,
  } satisfies AddonShelf
}

/** Shared IntegrationSyncState fixture. */
export function makeIntegrationSync(overrides: Partial<IntegrationSyncState> = {}): IntegrationSyncState {
  return {
    last_full_sync_at: null,
    last_checked_at: null,
    last_result: null,
    last_error: null,
    running: false,
    pending_outbox: 0,
    dead_outbox: 0,
    unmatched_count: 0,
    quota: { limit: null, remaining: null, reset_at: null, tier: null },
    limits: { watchlist_used: 0, watchlist_max: null },
    ...overrides,
  } satisfies IntegrationSyncState
}

/** Shared IntegrationStatus fixture mirroring the server's credential_source rule. */
export function makeIntegrationStatus(
  provider: IntegrationStatus['provider'],
  overrides: Partial<IntegrationStatus> = {},
): IntegrationStatus {
  const merged = {
    provider,
    configured: false,
    connected: false,
    enabled: true,
    username: '',
    api_key_masked: '',
    has_api_secret: false,
    has_access_token: false,
    has_refresh_token: false,
    access_token_masked: '',
    token_expires_at: null,
    redirect_uri: '',
    last_sync_at: null,
    last_error: '',
    updated_at: null,
    server_credentials: false,
    sync: null,
    ...overrides,
  }
  const credential_source: IntegrationStatus['credential_source'] =
    overrides.credential_source ??
    (merged.api_key_masked ? 'user' : merged.server_credentials ? 'server' : 'none')
  return { ...merged, credential_source } satisfies IntegrationStatus
}

/** Shared Continue Watching / tracking ProgressItem fixture. */
export function makeProgressItem(overrides: Partial<ProgressItem> = {}): ProgressItem {
  return {
    media_id: 'tmdb:serie:1396',
    media_type: 'serie',
    season: 1,
    episode: 5,
    position_seconds: 41,
    duration_seconds: 2889,
    progress_percent: 1.4,
    completed: false,
    title: 'Breaking Bad',
    poster: '/p.jpg',
    backdrop: '/b.jpg',
    updated_at: '2026-11-25T18:54:50Z',
    ...overrides,
  } satisfies ProgressItem
}
