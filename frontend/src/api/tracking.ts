import api from './client'
import type { MediaType } from './media'

export type IntegrationProvider = 'trakt' | 'simkl' | 'mdblist'

export interface ProgressItem {
  media_id: string
  media_type: MediaType
  season: number
  episode: number
  position_seconds: number
  duration_seconds: number
  progress_percent: number
  completed: boolean
  title: string
  poster: string
  backdrop: string
  updated_at: string
  next_season?: number | null
  next_episode?: number | null
  source_provider?: string
  source_quality?: string
  source_lang?: string
  source_updated_at?: string | null
}

export interface UpsertProgressInput {
  media_id: string
  media_type: MediaType
  season?: number
  episode?: number
  position_seconds: number
  duration_seconds: number
  completed?: boolean
  title?: string
  poster?: string
  backdrop?: string
  source_provider?: string
  source_quality?: string
  source_lang?: string
  source_updated_at?: string | null
}

/** One watched episode. A film is the single row `0:0`. */
export interface WatchedEpisode {
  season: number
  episode: number
  watched_at: string
}

export type NextUpReason = 'resume' | 'next' | 'upcoming' | 'completed' | 'start'

/**
 * What the backend says to watch next. `completed` carries no episode (0:0) and
 * `upcoming` may carry no `air_date` when the next episode has no date yet.
 */
export interface NextUp {
  season: number
  episode: number
  reason: NextUpReason
  air_date?: string
}

export interface MediaTrackingStatus {
  media_id: string
  in_watchlist: boolean
  is_watched: boolean
  collection_ids: number[]
  progress: ProgressItem[]
  latest_progress: ProgressItem | null
  /** `null` when the backend predates watch sync and does not send the field. */
  watched_episodes: WatchedEpisode[] | null
  /** `null` for a film, or when the backend cannot name one. */
  next_up: NextUp | null
}

export type WatchAction = 'mark' | 'unmark'
export type WatchScope = 'episode' | 'season' | 'through' | 'show'

export interface WatchedRequest {
  action: WatchAction
  scope: WatchScope
  season?: number
  episode?: number
}

export interface WatchedResult {
  watched_episodes: WatchedEpisode[]
  next_up: NextUp | null
}

export interface UserList {
  id: number
  slug: string
  name: string
  kind: 'watchlist' | 'watched' | 'collection'
  source: 'local' | 'trakt' | 'simkl' | 'mdblist'
  external_id?: string
  item_count: number
  created_at: string
  updated_at: string
}

export interface UserListItem {
  list_id?: number
  media_id: string
  media_type: MediaType
  imdb_id?: string
  tmdb_id?: number
  title: string
  poster: string
  year: string
  vote_average: number
  added_at: string
}

/** Whose OAuth app a service connects with: the viewer's own, the operator's, or none yet. */
export type CredentialSource = 'user' | 'server' | 'none'

export interface IntegrationStatus {
  provider: IntegrationProvider
  configured: boolean
  connected: boolean
  enabled: boolean
  username: string
  api_key_masked: string
  has_api_secret: boolean
  has_access_token: boolean
  has_refresh_token: boolean
  access_token_masked: string
  token_expires_at?: string | null
  redirect_uri?: string
  last_sync_at?: string | null
  last_error: string
  last_error_code?: string
  last_error_params?: Record<string, unknown>
  updated_at?: string | null
  /** The operator registered an OAuth app on the server, so the viewer needs no keys of their own. */
  server_credentials: boolean
  credential_source: CredentialSource
  /** Sync state of the list endpoint; null before the first sync. */
  sync?: IntegrationSyncState | null
}

/**
 * What `PUT /integrations/{p}` and `device-poll` answer with. The backend now
 * sends the full object, but older answers lack the list-only fields, so they
 * stay optional and the caller merges into the stored status.
 */
export type PlainIntegrationStatus = Omit<
  IntegrationStatus,
  'server_credentials' | 'credential_source' | 'sync'
> &
  Partial<Pick<IntegrationStatus, 'server_credentials' | 'credential_source' | 'sync'>>

/** What the last sync did. Every key may be missing. */
export interface SyncResult {
  pulled_episodes?: number | null
  pulled_movies?: number | null
  watchlist_added?: number | null
  watchlist_removed?: number | null
  unmatched?: number | null
  pushed?: number | null
  duration_ms?: number | null
  warnings?: string[] | null
  /** Parallel to `warnings`; absent from older servers. */
  warning_codes?: string[] | null
  warning_params?: (Record<string, unknown> | null)[] | null
}

export interface IntegrationQuota {
  limit: number | null
  remaining: number | null
  reset_at: string | null
  tier: string | null
}

export interface IntegrationSyncState {
  last_full_sync_at: string | null
  last_checked_at: string | null
  last_result: SyncResult | null
  last_error: string | null
  last_error_code?: string
  last_error_params?: Record<string, unknown>
  running: boolean
  pending_outbox: number | null
  dead_outbox: number | null
  unmatched_count: number | null
  quota: Partial<IntegrationQuota> | null
  limits: { watchlist_used?: number | null; watchlist_max?: number | null } | null
}

export interface UnmatchedItem {
  remote_key: string
  title: string | null
  reason: string | null
  /** Stable id of `reason`; absent from older servers. */
  reason_code?: string
  seen_at: string
}

export type SyncStart =
  | { kind: 'started' | 'running' }
  /** The 120 s limit; try again in `retryAfter` seconds. */
  | { kind: 'throttled'; retryAfter: number }

export interface OAuthStartResponse {
  authorize_url: string
  redirect_uri: string
  provider: IntegrationProvider
}

export interface IntegrationSaveInput {
  api_key?: string
  api_secret?: string
  access_token?: string
  refresh_token?: string
  username?: string
  enabled?: boolean
}

export interface DeviceCodeResponse {
  provider: IntegrationProvider
  device_code?: string
  user_code: string
  verification_url: string
  expires_in: number
  interval: number
}

export interface DevicePollResponse {
  status: string
  username?: string
  message?: string
  integration?: PlainIntegrationStatus
}

// --- Progress & Continue Watching ---

export async function getContinueWatching(
  limit = 20,
  signal?: AbortSignal,
  options?: { background?: boolean },
): Promise<ProgressItem[]> {
  const res = await api.get<{ items?: ProgressItem[] }>('/user/continue-watching', {
    params: { limit },
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })
  return Array.isArray(res.data?.items) ? res.data.items : []
}

export async function upsertProgress(input: UpsertProgressInput): Promise<ProgressItem | null> {
  const res = await api.put<{ item?: ProgressItem }>('/user/progress', input, { skipArtworkPause: true })
  return res.data?.item ?? null
}

export async function deleteProgress(mediaId: string, params?: { season?: number; episode?: number }) {
  return api.delete(`/user/progress/${encodeURIComponent(mediaId)}`, { params })
}

export async function getMediaTrackingStatus(
  mediaId: string,
  signal?: AbortSignal,
  options?: { background?: boolean },
): Promise<MediaTrackingStatus> {
  const res = await api.get<MediaTrackingStatus>(`/user/media/${encodeURIComponent(mediaId)}/status`, {
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })
  return {
    media_id: res.data?.media_id ?? mediaId,
    in_watchlist: Boolean(res.data?.in_watchlist),
    is_watched: Boolean(res.data?.is_watched),
    collection_ids: Array.isArray(res.data?.collection_ids) ? res.data.collection_ids : [],
    progress: Array.isArray(res.data?.progress) ? res.data.progress : [],
    latest_progress: res.data?.latest_progress ?? null,
    // An old backend sends neither key; a new one always sends both (null is a real answer).
    watched_episodes:
      Array.isArray(res.data?.watched_episodes) ? res.data.watched_episodes : res.data && 'next_up' in res.data ? [] : null,
    next_up: res.data?.next_up ?? null,
  }
}

/** Marks or unmarks episodes (or a whole film) as watched; the reply is the new truth. */
export async function markWatched(mediaId: string, input: WatchedRequest): Promise<WatchedResult> {
  const res = await api.post<Partial<WatchedResult>>(`/user/media/${encodeURIComponent(mediaId)}/watched`, input)
  return {
    watched_episodes: Array.isArray(res.data?.watched_episodes) ? res.data.watched_episodes : [],
    next_up: res.data?.next_up ?? null,
  }
}

// --- Lists (Watchlist, Watched, Collections) ---

export async function getUserLists(
  signal?: AbortSignal,
  options?: { background?: boolean },
): Promise<UserList[]> {
  const res = await api.get<{ lists?: UserList[] }>('/user/lists', {
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })
  return Array.isArray(res.data?.lists) ? res.data.lists : []
}

export async function getUserListItems(
  listRef: number | 'watchlist' | 'watched',
  signal?: AbortSignal,
  options?: { background?: boolean },
): Promise<{ list: UserList | null; items: UserListItem[] }> {
  const res = await api.get<{ list?: UserList; items?: UserListItem[] }>(`/user/lists/${listRef}/items`, {
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })
  return {
    list: res.data?.list ?? null,
    items: Array.isArray(res.data?.items) ? res.data.items : [],
  }
}

export async function createUserList(name: string): Promise<UserList> {
  const res = await api.post<{ list: UserList }>('/user/lists', { name })
  return res.data.list
}

export async function deleteUserList(listId: number) {
  return api.delete(`/user/lists/${listId}`)
}

export async function putUserListItem(
  listRef: number | 'watchlist' | 'watched',
  item: {
    media_id: string
    media_type: MediaType
    title?: string
    poster?: string
    year?: string
    vote_average?: number
  },
) {
  return api.put(`/user/lists/${listRef}/items`, item)
}

export async function removeUserListItem(listRef: number | 'watchlist' | 'watched', mediaId: string) {
  return api.delete(`/user/lists/${listRef}/items/${encodeURIComponent(mediaId)}`)
}

// --- External Integrations (Trakt, SIMKL, MDBList) ---

export async function getIntegrations(signal?: AbortSignal): Promise<IntegrationStatus[]> {
  const res = await api.get<{ integrations?: IntegrationStatus[] }>('/user/integrations', { signal })
  return Array.isArray(res.data?.integrations) ? res.data.integrations : []
}

export async function saveIntegration(
  provider: IntegrationProvider,
  input: IntegrationSaveInput,
): Promise<PlainIntegrationStatus> {
  const res = await api.put<{ integration: PlainIntegrationStatus }>(`/user/integrations/${provider}`, input)
  return res.data.integration
}

/**
 * Drops the viewer's own OAuth app and goes back to the server's. The tokens of
 * the old client go with it, so the answer says `connected: false` if it was.
 */
export async function deleteIntegrationCredentials(
  provider: IntegrationProvider,
): Promise<PlainIntegrationStatus> {
  const res = await api.delete<{ integration?: PlainIntegrationStatus } & Partial<PlainIntegrationStatus>>(
    `/user/integrations/${provider}/credentials`,
  )
  return (res.data.integration ?? res.data) as PlainIntegrationStatus
}

export async function deleteIntegration(provider: IntegrationProvider) {
  return api.delete(`/user/integrations/${provider}`)
}

/**
 * Starts a background sync. The server answers at once: `202` with
 * `started`/`running`, or `429` while the 120 s limit holds. The outcome is in
 * the `sync` object of {@link getIntegrations}, so poll that.
 */
export async function startIntegrationSync(provider: IntegrationProvider): Promise<SyncStart> {
  try {
    const res = await api.post<{ status?: string }>(`/user/integrations/${provider}/sync`)
    return { kind: res.data?.status === 'running' ? 'running' : 'started' }
  } catch (err) {
    const response = (err as { response?: { status?: number; data?: { retry_after?: unknown }; headers?: Record<string, unknown> } })
      .response
    if (response?.status !== 429) throw err
    const raw = Number(response.data?.retry_after ?? response.headers?.['retry-after'])
    return { kind: 'throttled', retryAfter: Number.isFinite(raw) && raw > 0 ? Math.ceil(raw) : 120 }
  }
}

/** Tells the server the viewer is on the site. Always `204`; never throws. */
export function touchIntegrations(): void {
  try {
    void api.post('/user/integrations/touch', undefined, { skipArtworkPause: true }).catch(() => undefined)
  } catch {
    // Nothing waits on this.
  }
}

export async function getIntegrationUnmatched(
  provider: IntegrationProvider,
  signal?: AbortSignal,
): Promise<UnmatchedItem[]> {
  const res = await api.get<UnmatchedItem[] | null>(`/user/integrations/${provider}/unmatched`, { signal })
  return Array.isArray(res.data) ? res.data : []
}

/** Puts the `dead` outbox entries back to `pending`; resolves to how many. */
export async function retryIntegrationOutbox(provider: IntegrationProvider): Promise<number> {
  const res = await api.post<{ retried?: number }>(`/user/integrations/${provider}/outbox/retry`)
  return Number(res.data?.retried ?? 0)
}

export async function startIntegrationOAuth(
  provider: 'trakt' | 'simkl',
  payload: { api_key?: string; api_secret?: string; redirect_uri?: string },
): Promise<OAuthStartResponse> {
  const res = await api.post<OAuthStartResponse>(`/user/integrations/${provider}/oauth/start`, payload)
  return res.data
}

export async function startIntegrationDeviceAuth(
  provider: 'trakt' | 'simkl',
  creds?: { api_key?: string; api_secret?: string },
): Promise<DeviceCodeResponse> {
  const res = await api.post<DeviceCodeResponse>(`/user/integrations/${provider}/device-code`, creds ?? {})
  return res.data
}

export async function pollIntegrationDeviceAuth(
  provider: 'trakt' | 'simkl',
  payload: { device_code?: string; user_code?: string; api_key?: string; api_secret?: string },
): Promise<DevicePollResponse> {
  const res = await api.post<DevicePollResponse>(`/user/integrations/${provider}/device-poll`, payload)
  return res.data
}
