import api from './client'
import { t } from '../i18n/core'
import { serverText } from '../i18n/errors'

export interface AdminUserMetric {
  id: number
  username: string
  display_name: string | null
  is_admin: boolean
  total_downloaded_gb: number
  download_count: number
  page_visit_count: number
  favorite_count: number
  last_active_at: string | null
}

export interface ProviderMetric {
  provider_key: string
  provider_name: string
  bytes_streamed: number
  bytes_downloaded: number
  total_bytes: number
  total_gb: number
  streamed_gb: number
  downloaded_gb: number
  play_count: number
  download_count: number
  last_used_at: string | null
}

export interface ProviderScore {
  provider_key: string
  provider_name: string
  media_type: 'movie' | 'series' | 'anime' | string
  score: number
  ewma_hit: number
  ewma_latency_ms: number
  attempts: number
  successes: number
  empties: number
  timeouts: number
  failures: number
  status: 'active' | 'explore' | 'dead' | string
  last_attempt_at: string | null
}

export interface AdminOverview {
  user_count: number
  admin_count: number
  total_downloads: number
  total_downloaded_gb: number
  total_page_visits: number
  active_stream_sessions: number
  cache: Record<string, any>
  user_metrics: AdminUserMetric[]
  provider_metrics?: ProviderMetric[]
  provider_scores?: ProviderScore[]
}

export const getAdminOverview = (signal?: AbortSignal, options?: { background?: boolean }) =>
  api.get<AdminOverview>('/admin/overview', {
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })

/**
 * One bundle a manifest points at, as `GET /admin/manifests` returns it.
 *
 * `filename` is the manifest's own path, kept verbatim: a manifest entry can
 * declare a nested path such as `"providers/live/playlist.js"`, so a path
 * rebuilt from `id` would 404.
 */
export interface ManifestProvider {
  id: string
  name: string
  filename: string
  categories: string[]
  formats: string[]
  loaded: boolean
  load_error: string
  /** Stable id of `load_error`; absent from older servers. */
  load_error_code?: string
  /**
   * The digest of the bytes the sidecar last ran, empty until it has reported one.
   *
   * It is shown in the panel because it is the only visible evidence that the
   * supply-chain gate has something to compare against: the next push sends this value
   * as `expected_sha256`, and a bundle whose bytes changed is refused rather than run.
   */
  sha256: string
  /** Stays 0 until the sidecar's load report carries it; see manifests.RecordLoads. */
  size_bytes: number
  /** Defaults to true when omitted by older backends. */
  enabled?: boolean
  bytes_streamed?: number
  bytes_downloaded?: number
  total_bytes?: number
  play_count?: number
  download_count?: number
}

/** One catalogue a manifest declares. `type` is already movie | serie | anime. */
export interface ManifestCatalog {
  id: string
  type: string
  name: string
  via: string
  enabled: boolean
  /**
   * The provider that declared this catalogue, and therefore the only bundle that can
   * answer it. Empty for an `http` catalogue, which this API fetches itself.
   *
   * The backend sends it because "this catalogue produces nothing" and "the bundle that
   * owns it failed to load" are two different operator problems that a row of names
   * cannot tell apart. Typing it is not enough on its own — the page has to render it.
   */
  owner: string
}

/**
 * One row of the manifests table plus its current providers and catalogs.
 *
 * The list is read from SQLite on every request, so `providers` reflects the
 * rows actually stored — including after a failed sync, where the manifest
 * keeps the providers it had and only `last_error`/`consecutive_failures`/
 * `next_check_at` move.
 */
export interface Manifest {
  id: string
  url: string
  label: string
  enabled: boolean
  auto_approve_hashes?: boolean
  sort_order: number
  has_catalogs: boolean
  has_scrapers: boolean
  has_http_streams: boolean
  has_subtitles?: boolean
  consecutive_failures: number
  last_checked_at: string | null
  last_ok_at: string | null
  next_check_at: string | null
  last_error: string
  last_error_code?: string
  providers: ManifestProvider[]
  catalogs: ManifestCatalog[]
}

/** POST body. `enabled` absent means true on the server; omitting it is intentional. */
export interface ManifestCreate {
  url: string
  label?: string
  enabled?: boolean
}

/** PUT body. There is no `url`: the store keys on URL, so an address change is delete + add. */
export interface ManifestUpdate {
  label: string
  enabled: boolean
  sort_order: number
  auto_approve_hashes?: boolean
}

/**
 * The answer to "sync now". A failed sync is still a 200 with `error` set and
 * the previous provider list intact — the panel shows both.
 */
export interface ManifestSyncResult {
  manifest: Manifest
  providers: ManifestProvider[]
  catalogs: ManifestCatalog[]
  error?: string
  /** Stable id of `error`. */
  code?: string
}

/**
 * The list is narrowed at the same boundary as `listUsers`: a proxy error page
 * or a bare object is not an array, and `rows.length` on it is a white screen
 * rather than an error. The two row arrays are normalised too, because the
 * panel reads `.length` on each of them and a payload from an older backend
 * could still carry `null`.
 */
function narrowManifest(value: Manifest): Manifest {
  return {
    ...value,
    auto_approve_hashes: Boolean(value.auto_approve_hashes),
    providers: Array.isArray(value.providers) ? value.providers : [],
    catalogs: Array.isArray(value.catalogs) ? value.catalogs : [],
  }
}

export async function listManifests(signal?: AbortSignal, options?: { background?: boolean }): Promise<Manifest[]> {
  const res = await api.get<Manifest[]>('/admin/manifests', {
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })
  return Array.isArray(res.data) ? res.data.map(narrowManifest) : []
}

export async function createManifest(data: ManifestCreate): Promise<Manifest> {
  const res = await api.post<Manifest>('/admin/manifests', data)
  return narrowManifest(res.data)
}

export async function updateManifest(id: string, data: ManifestUpdate): Promise<Manifest> {
  const res = await api.put<Manifest>(`/admin/manifests/${id}`, data)
  return narrowManifest(res.data)
}

export const deleteManifest = (id: string) => api.delete(`/admin/manifests/${id}`)

export async function approveManifestHashes(id: string): Promise<Manifest> {
  const res = await api.post<Manifest>(`/admin/manifests/${id}/approve-hashes`)
  return narrowManifest(res.data)
}

export async function setManifestCatalogsEnabled(id: string, enabled: boolean): Promise<Manifest> {
  const res = await api.put<Manifest>(`/admin/manifests/${id}/catalogs`, { enabled })
  return narrowManifest(res.data)
}

export async function setManifestProviderEnabled(
  manifestId: string,
  providerId: string,
  enabled: boolean,
): Promise<Manifest> {
  const res = await api.put<Manifest>(
    `/admin/manifests/${manifestId}/providers/${encodeURIComponent(providerId)}`,
    { enabled },
  )
  return narrowManifest(res.data)
}

/** The empty row a non-object sync envelope is narrowed to, so the caller never sees undefined. */
function emptyManifest(): Manifest {
  return {
    id: '',
    url: '',
    label: '',
    enabled: false,
    auto_approve_hashes: false,
    sort_order: 0,
    has_catalogs: false,
    has_scrapers: false,
    has_http_streams: false,
    has_subtitles: false,
    consecutive_failures: 0,
    last_checked_at: null,
    last_ok_at: null,
    next_check_at: null,
    last_error: '',
    providers: [],
    catalogs: [],
  }
}

/**
 * The sync answer, narrowed at the same boundary as the list.
 *
 * `manifest` was narrowed but the envelope was not, so a body that is not an object
 * (a proxy's HTML page, an empty 200, a bare string) reached `res.data.manifest` and
 * threw `Cannot read properties of undefined (reading 'providers')`. The page's
 * catch then showed the generic "İşlem tamamlanamadı" instead of the server's own
 * message. A non-object body yields a safe empty row and two empty arrays.
 *
 * That narrowing is also why an unusable body now has to report itself: before it,
 * the TypeError produced *some* alert, and a fix that removes the crash without
 * replacing the report trades a wrong message for no message. A click that fetched
 * nothing must not read as success.
 */
export async function syncManifest(id: string): Promise<ManifestSyncResult> {
  const res = await api.post<ManifestSyncResult>(`/admin/manifests/${id}/sync`)
  const body: unknown = res.data
  const usable = body !== null && typeof body === 'object' && !Array.isArray(body)
  const envelope = usable ? (body as Partial<ManifestSyncResult>) : {}
  const manifest = envelope.manifest
  return {
    manifest: manifest && typeof manifest === 'object' ? narrowManifest(manifest) : emptyManifest(),
    providers: Array.isArray(envelope.providers) ? envelope.providers : [],
    catalogs: Array.isArray(envelope.catalogs) ? envelope.catalogs : [],
    // An unusable envelope is a failed sync, not a successful one that said
    // nothing. Saying so is the difference between "nothing happened" and "the
    // answer was not from us" — the operator's only clue that a proxy or an
    // intermediary is in the path.
    //
    // The `&& envelope.error` is deliberate and the ordering matters: an empty
    // string in a USABLE envelope is still "no error", which is what SyncManifest
    // writes on success (the handler sets `error` only on failure). An empty string
    // in an unusable envelope cannot occur, so testing usability second is safe.
    error: typeof envelope.error === 'string' && envelope.error
      ? serverText(envelope.error, envelope.code)
      : usable
        ? undefined
        : t('admin.unexpectedResponse'),
  }
}

export interface Account {
  id: number
  username: string
  email: string | null
  approved: boolean | null
  is_admin?: boolean
}

export const listAccounts = (signal?: AbortSignal, options?: { background?: boolean }) =>
  api.get<Account[]>('/admin/accounts', {
    signal,
    ...(options?.background ? { skipArtworkPause: true } : undefined),
  })
export const setAccountApproval = (id: number, approved: boolean) =>
  api.put('/admin/accounts/' + id + '/approval', { approved })
