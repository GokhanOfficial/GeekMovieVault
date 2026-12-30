import type { MediaType } from '../api/media'

/**
 * Playback URLs.
 *
 * The upstream never hands a raw CDN link to the browser. A source list arrives
 * as opaque ids (`provider:quality:sha256(url)[:16]`) from `/sources`, and
 * `/api/stream/play` resolves one server side, then either relays the bytes or
 * rewrites an HLS playlist. That is what keeps the provider URL — and the
 * provider's request headers, which some CDNs check — out of the page.
 *
 * There is exactly one exception, and it is deliberate: `/api/stream/direct`
 * reveals the resolved URL itself, because a download manager cannot be asked to
 * speak this API. See `directUrl` below for what that costs.
 *
 * One URL serves both formats on purpose. The browser cannot be trusted to pick
 * the right route (it does not know whether a provider's link is a playlist or a
 * file), and the server already has to make that decision to rewrite the
 * playlist properly.
 */

export interface PlayTarget {
  /** Opaque id from `SourcesOut.sources[].id`. */
  sourceId: string
  /** The catalogue id the source was resolved for, e.g. `tmdb:movie:603`. */
  mediaId: string
  type: MediaType
  /** Present only for a series/anime episode. */
  season?: number
  episode?: number
  /**
   * `download=1` only flips Content-Disposition to attachment. Without it the
   * proxy streams inline, so a button labelled "İndir" would silently play the
   * file instead of saving it.
   *
   * This is a FIELD OF `PlayTarget`, not a third argument to `playUrl`. The
   * SourcesPanel's row download button passes it this way; an earlier draft of
   * that line called `playUrl(target, undefined, {download: true})`, which sets
   * `token` to undefined and drops the flag, so the link would play inline.
   */
  download?: boolean
  /**
   * When true, asks `/api/stream/play` to remux MP4/MKV sources into realtime
   * multi-audio / multi-subtitle HLS for in-browser playback (`hls=1`).
   */
  hls?: boolean
}

/**
 * Builds the playback URL.
 *
 * `token` is the short-lived playback credential for a link that leaves the
 * session (VLC, mpv, a share link): the stream route accepts it where a cookie
 * would not travel. It is the same `?token=` that `shareableUrl` appends.
 */
export function playUrl(target: PlayTarget, token?: string): string {
  return withTarget('/api/stream/play', target, {
    download: target.download,
    hls: target.hls,
    token,
  })
}

/**
 * Builds the playback URL of a live-TV channel source:
 * `/api/stream/live/{token}/play?src=…`.
 *
 * A channel has no media id, so the signed addon card token is the identity. There
 * is no download, remux or share variant: a live channel has no end to save.
 */
export function livePlayUrl(token: string, sourceId: string): string {
  const url = new URL(`/api/stream/live/${encodeURIComponent(token)}/play`, window.location.origin)
  url.searchParams.set('src', sourceId)
  return `${url.pathname}${url.search}`
}

/** Only the opaque track id and the timing picked in the player leave the browser. */
export interface DownloadSubtitle {
  id: string
  offset: number
}

/**
 * Builds the proxied remux download URL:
 * `/api/stream/download?src=…&media=…&type=…[&season=…&episode=…]&format=mkv|mp4`.
 *
 * For HLS sources the backend performs a realtime `-c copy` remux preserving
 * all audio tracks (DUAL) and built-in subtitles instead of downloading a
 * `.m3u8` text playlist. A selected external subtitle requests a remux even for direct files.
 */
export function downloadUrl(target: DirectTarget, format: 'mkv' | 'mp4' = 'mkv', subtitle?: DownloadSubtitle): string {
  return withTarget('/api/stream/download', target, { format, subtitle })
}

/**
 * Builds the direct-download URL: `/api/stream/direct?src=…&media=…&type=…`.
 *
 * This is the one endpoint that answers with the provider's own URL — a 302
 * `Location` (for an `<a href>` or anything that follows redirects, which is what
 * a download manager does) or `{"url": …}` with `as=json` (for the copy button,
 * which cannot read a manual redirect's Location).
 *
 * The query string is built here rather than concatenated in the component for
 * the same reason `playUrl` is: the two routes take the same parameters, and a
 * component that spelled one of them differently would produce a link that
 * resolves a different title or a different episode.
 *
 * The accepted cost, which the row's own note says out loud: a copied URL carries
 * none of the provider's `Referer`/`Cookie` headers, so a CDN that checks them
 * answers 403. That is why each row keeps the proxied "İndir" beside it.
 */
export function directUrl(target: DirectTarget, options: { as?: 'json' } = {}): string {
  const path = withTarget('/api/stream/direct', target)
  if (options.as !== 'json') return path
  return `${path}&as=json`
}

/** The identity a direct or download link needs. Same shape as a play target, no `download` or `hls`. */
export type DirectTarget = Omit<PlayTarget, 'download' | 'hls'>

/**
 * withTarget puts the shared query parameters on a `/api/stream/*` path.
 *
 * All stream routes take the identical parameter set because they resolve the same
 * candidate; only what they answer with differs. Building it once is what keeps
 * a click on one row from resolving a different episode on another route.
 */
function withTarget(
  pathname: string,
  target: DirectTarget,
  options?: { download?: boolean; hls?: boolean; format?: 'mkv' | 'mp4'; subtitle?: DownloadSubtitle; token?: string },
): string {
  const url = new URL(pathname, window.location.origin)
  url.searchParams.set('src', target.sourceId)
  url.searchParams.set('media', target.mediaId)
  url.searchParams.set('type', target.type)
  if (target.season != null) url.searchParams.set('season', String(target.season))
  if (target.episode != null) url.searchParams.set('episode', String(target.episode))
  if (options?.download) url.searchParams.set('download', '1')
  if (options?.hls) url.searchParams.set('hls', '1')
  if (options?.format) url.searchParams.set('format', options.format)
  if (options?.subtitle) {
    url.searchParams.set('subtitle', options.subtitle.id)
    url.searchParams.set('subtitleOffset', String(options.subtitle.offset))
  }
  if (options?.token) url.searchParams.set('token', options.token)
  return `${url.pathname}${url.search}`
}

/**
 * Shareable absolute URL. The session cookie does not travel with a copied
 * link, so the short-lived stream token has to be appended for the link to work
 * in another tab or on another machine.
 */
export function shareableUrl(path: string, token?: string): string {
  const absolute = new URL(path, window.location.origin)
  if (token) absolute.searchParams.set('token', token)
  return absolute.toString()
}
