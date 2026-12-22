import api from './client'
import { t } from '../i18n/core'

/** The only media types the backend accepts; anything else is a 400. */
export type MediaType = 'movie' | 'serie' | 'anime'

export const MEDIA_TYPES: readonly MediaType[] = ['movie', 'serie', 'anime']

/** Type label for badges and screen-reader text, in the current language. */
export const MEDIA_TYPE_LABEL: Record<MediaType, string> = {
  get movie() {
    return t('media.type.movie')
  },
  get serie() {
    return t('media.type.serie')
  },
  get anime() {
    return t('media.type.anime')
  },
}

export function toMediaType(value?: string | null): MediaType {
  return toMediaTypeFilter(value) || 'movie'
}

/**
 * Same validation, but for query parameters where "no filter" is a real value:
 * `?type=` means *all* types, not "movie". The search page used to cast the raw
 * parameter to MediaType, so `?type=Movie` reached the backend as a 400 and the
 * user was told to check their connection — the request was never malformed by
 * anything on their side.
 */
export function toMediaTypeFilter(value?: string | null): MediaType | '' {
  if (value == null) return ''
  // Written as a comparison instead of `MEDIA_TYPES.includes(value as MediaType)`
  // so the narrowing is the compiler's, not an assertion.
  for (const candidate of MEDIA_TYPES) {
    if (candidate === value) return candidate
  }
  return ''
}

/** Genre reference embedded in every item, so no ID→label table is needed here. */
export interface GenreRef {
  key: string
  label_tr: string
}

/**
 * Full genre dictionary row (GET /api/media/genres).
 *
 * `movie_id` and `tv_id` replace the old single `upstream_id`, because TMDB
 * numbers film and series genres in two separate id spaces — "action" is 28 for
 * films and 10759 for series. `tv_id` is absent (not 0) when the genre simply
 * does not exist in TMDB's TV list, which is why it is optional and why a
 * series filtered by `thriller` gets a 400 rather than everything.
 *
 * `probe_state` is gone with the upstream that needed probing: TMDB's genre
 * lists are fixed, so there is nothing left to discover.
 */
export interface Genre {
  key: string
  movie_id: number
  tv_id?: number
  label_tr: string
  icon: string
  group: string
  sort_order: number
  enabled: boolean
  updated_at?: string
}

export interface MediaItem {
  /**
   * Opaque catalogue id: `tmdb:movie:603`, `tmdb:serie:1396`, `tmdb:anime:5114`.
   *
   * It is a string because the kind is part of the identity: TMDB numbers films
   * and series independently, so "603" alone is ambiguous between a film and a
   * series, and the old panel's integer ids could not express either. Parsing it
   * belongs to the backend (`catalog.ParseID`); the app only ever passes it
   * through, and `legacy:` prefixed ids are migrated favourites that can no
   * longer resolve.
   */
  id: string
  title: string
  type: MediaType
  year: string
  poster: string
  backdrop: string
  overview: string
  vote_average: number
  release_date: string
  original_title: string
  genre_ids: number[]
  genres: GenreRef[]
  runtime: number
  /** Only present on the latest_episodes shelf. */
  episode_name?: string
  episode_number?: number
  season_number?: number
}

export interface Episode {
  episode_number: number
  name: string
  overview: string
  /** Still image URL for the episode row, '' when TMDB has none. */
  still: string
  air_date: string
  runtime: number
}

export interface Season {
  season_number: number
  name: string
  episodes: Episode[]
}

/** Cast member: {name, profile, character, order}. */
export interface CastMember {
  id: number
  name: string
  /** The character played; '' for a crew entry. */
  character: string
  profile: string
  order: number
}

/** Crew member: {name, profile, job, department}. */
export interface CrewMember {
  id: number
  name: string
  profile: string
  job: string
  department: string
}

export interface MediaDetail {
  id: string
  title: string
  type: MediaType
  year: string
  poster: string
  backdrop: string
  overview: string
  vote_average: number
  release_date: string
  original_title: string
  genre_ids: number[]
  genres: GenreRef[]
  seasons: Season[]
  cast: CastMember[]
  crew: CrewMember[]
  runtime: number
  tagline: string
  status: string
  is_favorite: boolean
}

/** Shared paging envelope of search/browse/genre responses. */
export interface PagedOut {
  items: MediaItem[]
  total: number
  /** False when the upstream total describes a different (unfiltered) set. */
  total_exact: boolean
  has_next: boolean
  page: number
  limit: number
  returned: number
}

export interface SearchOut extends PagedOut {
  query: string
  type: string
}

/**
 * One page of `/media/browse`.
 *
 * There is no `window` / `window_truncated` any more. Those existed because the
 * old upstream had no sort parameter, so the server sorted a bounded scan of 60
 * items locally and had to admit that the ordering described the scan rather
 * than the catalogue. TMDB's discover takes `sort_by` and a page number, so the
 * ordering is the catalogue's own and real pagination works — the diagnosis
 * layer is gone along with the defect it described.
 */
export interface BrowseOut extends PagedOut {
  sort: string
  /**
   * What the server actually applied, echoed back. It is the only source of
   * truth for "was my filter accepted": a `limit` above the server's maximum
   * (`maxLimit`, 60) is clamped, and `applied_filters.limit` reports the clamped
   * value. The keys are read by name (see lib/browse.ts) and anything unknown is
   * ignored, so a backend that adds a diagnostic cannot break the page.
   *
   * It does NOT report TMDB's real page size, and it used to be documented as if
   * it did. TMDB always returns 20 rows per page; the server echoes the limit
   * it was asked for (clamped to 60) and then truncates the rows with
   * `limitItems`, so `applied_filters.limit` is 24 for a page that received 20.
   * `returned` is the field that says how many rows actually arrived.
   */
  sort_applied: string
  /** Which TMDB endpoint answered: `tmdb_discover` or `tmdb_search`. */
  strategy: string
  genres: string[]
  applied_filters: Record<string, unknown>
}

export interface GenreOut extends PagedOut {
  genre: string
  genre_key: string
  strategy: string
}

export interface GenresOut {
  genres: Genre[]
  count: number
  source: 'database' | 'builtin'
  version: string
}

export interface SimilarOut {
  source: MediaItem
  items: MediaItem[]
  count: number
  limit: number
  strategy: string
  seed_genres: string[]
  scoring: Record<string, number>
}

export interface Shelf {
  key: string
  title: string
  subtitle: string
  variant: 'poster' | 'backdrop' | 'top10' | 'wide'
  items: MediaItem[]
  genre_key?: string
  type?: string
}

export interface HomeMeta {
  generated_at: string
  cache_hit: boolean
  upstream_calls: number
  upstream_ms: number
  failed_sections: string[]
  degraded: boolean
  version: string
}

export interface HomeHero {
  item: MediaItem
  backdrop: string
  badge?: string
}

/**
 * One card on an addon shelf.
 *
 * It is deliberately NOT a `MediaItem`: `token` is the addon's own opaque card
 * id, not a media id, and resolving it is a server round trip that happens on
 * click. Rendering it as a MediaItem would mean linking to `/media/{token}`,
 * which 404s — the tile-that-goes-nowhere failure this shape exists to prevent.
 */
export interface AddonCard {
  token: string
  title: string
  poster: string
  year: string
  type: string
  source: string
  rating: number
}

/** One row of addon cards on the home page. */
export interface AddonShelf {
  key: string
  title: string
  subtitle: string
  source: string
  type: string
  items: AddonCard[]
}

/** Metadata for one enabled addon catalogue available for on-demand browsing. */
export interface AddonCatalogMeta {
  key: string
  manifest_id: string
  manifest_label: string
  catalog_id: string
  type: string
  name: string
  via: string
}

/** Response of GET /api/media/addon/catalog. */
export interface AddonCatalogOut {
  shelf: AddonShelf
  page: number
  has_next: boolean
  total: number
}

export interface HomeData {
  latest_movies: MediaItem[]
  latest_series: MediaItem[]
  latest_anime: MediaItem[]
  latest_episodes: MediaItem[]
  crime_movies: MediaItem[]
  mystery_movies: MediaItem[]
  action_movies: MediaItem[]
  korean_series: MediaItem[]
  animation_movies: MediaItem[]
  hero: HomeHero | null
  top_rated: MediaItem[]
  genres: Genre[]
  shelves: Shelf[]
  /**
   * Addon shelves. Separate from `shelves[]` on purpose: the existing backend
   * emits the nine legacy keys and `shelves`, and folding addon rows into that
   * array would change which branch an older client takes. Absent from a build
   * that ships no addon support — always an array when present, never null.
   */
  addon_shelves?: AddonShelf[]
  /** All enabled addon catalogues in declaration order for genre/theme browsing. */
  addon_catalogs?: AddonCatalogMeta[]
  meta: HomeMeta
}

export type BrowseSort = 'newest' | 'rating' | 'year' | 'title'

/**
 * The orderings `/media/browse` accepts. Validated like the media type below:
 * an unrecognised value is a 400, and a 400 the page reports as a connection
 * problem sends the user to debug the wrong thing.
 */
export const BROWSE_SORTS: readonly BrowseSort[] = ['newest', 'rating', 'year', 'title']

export function toBrowseSort(value?: string | null): BrowseSort {
  for (const candidate of BROWSE_SORTS) {
    if (candidate === value) return candidate
  }
  return 'newest'
}

/**
 * There is no `korean` browse category any more. It used to be a fourth value
 * on the browse endpoint, assembled from two upstream listings; on TMDB it is a
 * language filter (`with_original_language=ko`), not a category. The home page's
 * `korean_series` shelf still exists and is still served — that is a curated
 * row, not the browse type.
 */
export interface BrowseParams {
  type?: MediaType | ''
  genre?: string[]
  sort?: BrowseSort
  year_min?: number
  year_max?: number
  min_vote?: number
  page?: number
  limit?: number
  q?: string
}

export const getHome = (signal?: AbortSignal) => api.get<HomeData>('/media/home', { signal })

export const getAddonCatalog = (
  params: { manifest_id: string; catalog_id: string; type?: string; page?: number },
  signal?: AbortSignal,
) => api.get<AddonCatalogOut>('/media/addon/catalog', { params, signal })

export const getGenres = (signal?: AbortSignal) => api.get<GenresOut>('/media/genres', { signal })

export const searchMedia = (q: string, type?: MediaType | '', page = 1, signal?: AbortSignal) =>
  api.get<SearchOut>('/media/search', { params: { q, type: type || undefined, page }, signal })

export const browse = (params: BrowseParams, signal?: AbortSignal) =>
  api.get<BrowseOut>('/media/browse', {
    params: { ...params, genre: params.genre?.join(',') || undefined },
    signal,
  })

/**
 * One playable source, as the provider fan-out reported it.
 *
 * `id` is opaque and is the ONLY part of this that may reach a URL: it is
 * `provider:quality:sha256(url)[:16]`. The upstream URL stays server-side,
 * because a provider link in the page is a provider link in the page's network
 * log and in every screenshot.
 */
export interface StreamSource {
  info?: SourceInfo
  id: string
  /**
   * The namespaced working key (`<manifest_id>-<provider_id>`). It is what the
   * source id, the cache and the provider stats key on — NOT a string to show a
   * viewer; use `display` for that.
   */
  provider: string
  /**
   * The manifest's human name for the provider ("Provider A", "Provider B"), or '' when
   * it gave none. The label falls back to `provider` in that case, which is the one
   * naming rule (see lib/sourceCopy.ts).
   */
  display: string
  quality: string
  /** How the player must treat the bytes: an HLS playlist, or a file. */
  format: 'hls' | 'mp4'
  /** Language tag from the provider; '' when it does not say. */
  lang: string
  /**
   * True when the candidate needs the provider's request headers (a Referer or a
   * Cookie) to fetch it. Only the FLAG crosses the wire — never the headers.
   *
   * The row uses it to warn, next to the direct-link button, that a copied CDN URL
   * does not carry those headers and may answer 403. `omitempty` on the server
   * means this is `undefined` for a headerless candidate, so the warning does not
   * appear where it would be false.
   */
  headers?: boolean
  /** Total bytes streamed + downloaded historically from this provider (0 / omitted if none). */
  usage_bytes?: number
}

export interface EmbeddedTrack {
  language?: string
  title?: string
  codec?: string
  channels?: number
}

export interface SourceInfo {
  id: string
  bitrateMbps?: number
  videoCodec?: string
  height?: number
  audioTracks?: EmbeddedTrack[]
  subtitleTracks?: EmbeddedTrack[]
  directPlayable: boolean
}

export const probeSources = (
  target: { mediaId: string; type: MediaType; season?: number; episode?: number },
  ids: string[],
  signal: AbortSignal,
) =>
  api.post<ReadableStream<Uint8Array>>(
    '/media/sources/probe',
    { media: target.mediaId, type: target.type, season: target.season, episode: target.episode, source_ids: ids },
    { adapter: 'fetch', responseType: 'stream', headers: { Accept: 'application/x-ndjson' }, signal },
  )

export interface SourcesOut {
  sources: StreamSource[]
  count: number
  /**
   * True when at least one provider did not answer inside the budget. An empty
   * `sources` with `partial: true` is a SUCCESSFUL answer meaning "nobody
   * answered in time" — not an error, and it is why the UI can say "kaynak
   * bulunamadı" instead of showing a failure page.
   */
  partial: boolean
  /** The providers that timed out or failed, for a more specific message. */
  missing_providers: string[]
}

export const getMediaDetail = (mediaId: string, type: MediaType, signal?: AbortSignal) =>
  api.get<MediaDetail>(`/media/media/${mediaId}`, { params: { type }, signal })

export const getSimilar = (mediaId: string, type: MediaType, limit = 12, signal?: AbortSignal) =>
  api.get<SimilarOut>(`/media/media/${mediaId}/similar`, { params: { type, limit }, signal })

/**
 * Live provider fan-out for one title.
 *
 * The doubled `media` is not a typo: this route is registered inside the
 * `/media` router group, exactly like `getMediaDetail` above. It takes seconds
 * (measured 4-18 s for a film, 8-43 s for an episode) and is cached server-side
 * for 15 minutes, so it is called when the user asks to watch — never on mount.
 */
export const getSources = (
  mediaId: string,
  params: { type: MediaType; season?: number; episode?: number; provider?: string },
  signal?: AbortSignal,
) =>
  api.get<SourcesOut>(`/media/media/${mediaId}/sources`, {
    params: {
      type: params.type,
      season: params.season,
      episode: params.episode,
      provider: params.provider || undefined,
    },
    signal,
  })

/** One subtitle track served through the backend's same-origin WebVTT proxy. */
export interface SubtitleTrack {
  id: string
  lang: string
  srclang: string
  /** The full release name; empty when unknown, absent from older servers. */
  release?: string
  label: string
  source: string
  /** Same-origin signed `/api/stream/subtitle?...` URL, never the upstream addon URL. */
  url: string
}

export interface SubtitlesOut {
  subtitles: SubtitleTrack[]
  count: number
}

export const getSubtitles = (
  mediaId: string,
  params: { type: MediaType; season?: number; episode?: number },
  signal?: AbortSignal,
) =>
  api.get<SubtitlesOut>(`/media/media/${mediaId}/subtitles`, {
    params: { type: params.type, season: params.season, episode: params.episode },
    signal,
  })

export type SkipSegmentType = 'intro' | 'recap' | 'outro' | 'preview' | 'post_credits'

/** One skippable span; `end: null` runs to the end of the video. */
export interface SkipSegment {
  type: SkipSegmentType
  /** Seconds, >= 0. */
  start: number
  end: number | null
  /** 'introdb' | 'theintrodb' | 'aniskip' */
  source: string
}

export interface SegmentsResponse {
  segments: SkipSegment[]
  sources: string[]
}

export const getSegments = (
  mediaId: string,
  params: { type: MediaType; season?: number; episode?: number },
  signal?: AbortSignal,
) =>
  api.get<SegmentsResponse>(`/media/media/${encodeURIComponent(mediaId)}/segments`, {
    params: { type: params.type, season: params.season, episode: params.episode },
    signal,
  })

/**
 * Resolves one addon card token to a media id.
 *
 * Optional auth, like `getMediaDetail`: a card click is how an anonymous visitor
 * reaches a detail page. A 404 carrying `addon_unresolved` is an ANSWER — TMDB has
 * no such title — and it is cached server-side for 24 hours, so retrying it
 * immediately produces the same 404.
 */
export const getAddonTarget = (token: string, signal?: AbortSignal) =>
  api.get<AddonTarget>(`/addons/${encodeURIComponent(token)}`, { signal })

/** GET /api/addons/{token} on success. */
export interface AddonTarget {
  /** Absent for a live-TV channel, which has no TMDB identity. */
  media_id?: string
  type: MediaType
  title?: string
  /** True for a live-TV channel card: play it from `/live/{token}`, not a detail page. */
  live?: boolean
}

/**
 * A live channel's streams: GET /api/addons/{token}/sources.
 *
 * The same answer shape as a title's `/sources` and with the same guarantee — opaque
 * ids, never a URL or a header value. Requires a session, unlike the card
 * resolution route above, because it asks a third-party site in the viewer's name.
 */
export const getLiveSources = (token: string, signal?: AbortSignal) =>
  api.get<SourcesOut>(`/addons/${encodeURIComponent(token)}/sources`, { signal })

export const getGenre = (genreKey: string, mediaType: MediaType, page = 1, signal?: AbortSignal) =>
  api.get<GenreOut>(`/media/genre/${genreKey}`, { params: { media_type: mediaType, page }, signal })
