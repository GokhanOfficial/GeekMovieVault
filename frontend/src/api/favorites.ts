import api from './client'
import type { MediaItem, MediaType } from './media'

export interface FavoriteIn {
  /** Opaque catalogue id (`tmdb:movie:603`), or a `legacy:` row from before the refactor. */
  media_id: string
  media_type: MediaType
}

/** One row of GET /api/favorites. */
export interface FavoriteOut extends FavoriteIn {
  id: number
  user_id: number
  created_at: string
  /** Server-resolved metadata — no second round-trip per row. */
  item: MediaItem
  genres: { key: string; label_tr: string }[]
  /**
   * False when neither TMDB nor the local cache had metadata. A `legacy:` id is
   * always false: it names a title the retired panel knew by an integer, and
   * nothing maps that integer to a TMDB id, so the row renders as "çözümlenemiyor"
   * rather than being deleted.
   */
  resolved: boolean
}

export interface FavoritesOut {
  items: FavoriteOut[]
  /** genre key → number of favourites carrying that genre. */
  counts: Record<string, number>
  total: number
  counted: number
  sort: 'created_at' | 'title' | 'year' | 'rating'
  type: MediaType | ''
  upstream_calls: number
  unresolved: number
  degraded: boolean
}

export type FavoriteSort = FavoritesOut['sort']

/** Idempotent upsert: always 200, `created` says whether the row was new. */
export interface FavoriteUpsertOut {
  is_favorite: boolean
  created: boolean
  user_id: number
  media_id: string
  media_type: MediaType
}

export const listFavorites = (
  params: { sort?: FavoriteSort; type?: MediaType | ''; limit?: number } = {},
  signal?: AbortSignal,
  options?: { background?: boolean },
) =>
  api.get<FavoritesOut>('/favorites', {
    params,
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })

export const putFavorite = (mediaId: string, mediaType: MediaType) =>
  api.put<FavoriteUpsertOut>(`/favorites/${mediaId}/${mediaType}`)

export const removeFavorite = (mediaId: string, mediaType: MediaType) =>
  api.delete<{ ok: boolean }>(`/favorites/${mediaId}/${mediaType}`)
