import { afterEach, describe, expect, it, vi } from 'vitest'
import { directUrl, downloadUrl, playUrl, shareableUrl } from './stream'

/** The stream helpers return root-relative paths, so a base is required. */
function parse(path: string): URL {
  return new URL(path, window.location.origin)
}

/**
 * Every playback and download link in the app comes from this module, so the
 * regressions it exists to prevent are asserted here rather than through the UI:
 *
 *  1. `playUrl` must carry the source id, not a URL. The provider's URL is the
 *     one thing that must never reach the page — it appears in the address bar
 *     of a copied link, in the network log and in every screenshot. The opaque
 *     id is what `/api/stream/play` resolves server side.
 *  2. `download: true` must *always* add `download=1`. Without that parameter
 *     the proxy streams inline, so a button labelled "İndir" played the file
 *     instead of saving it.
 *  3. `shareableUrl` must not invent a credential. A full-access stream token
 *     pasted into a chat is a leak; a detail link is not. So the *default* (no
 *     token argument) must come out clean, and only an explicit token may end
 *     up in the query string.
 *
 * There was a fourth rule here, for a `downloadFile` helper that clicked an
 * anchor carrying `Content-Disposition: attachment`. It is gone with the helper:
 * no component ever called it, and keeping a tested-but-unreachable export made
 * the module look like it offered downloads that the UI does not. `download=1`
 * itself is still built and still tested; only the DOM plumbing is gone — and as
 * of the direct-link work a real button does pass it (SourcesPanel's İndir).
 */
afterEach(() => {
  vi.restoreAllMocks()
})

const SOURCE_ID = 'provider-a:1080p:5b5d37e41cb3132d'

describe('playUrl', () => {
  it('TestPlayUrlCarriesTheSourceAndMediaIdsForAFilm', () => {
    const parsed = parse(
      playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' }),
    )
    expect(parsed.pathname).toBe('/api/stream/play')
    expect(parsed.searchParams.get('src')).toBe(SOURCE_ID)
    expect(parsed.searchParams.get('media')).toBe('tmdb:movie:603')
    expect(parsed.searchParams.get('type')).toBe('movie')
    // A film has no episode coordinates, and sending season=0 would read as a
    // request for a season that does not exist.
    expect(parsed.searchParams.get('season')).toBeNull()
    expect(parsed.searchParams.get('episode')).toBeNull()
  })

  it('TestPlayUrlCarriesTheEpisodeCoordinates', () => {
    const parsed = parse(
      playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:serie:1396', type: 'serie', season: 2, episode: 5 }),
    )
    expect(parsed.searchParams.get('media')).toBe('tmdb:serie:1396')
    expect(parsed.searchParams.get('season')).toBe('2')
    expect(parsed.searchParams.get('episode')).toBe('5')
  })

  it('TestPlayUrlNeverLeaksTheUpstreamUrl', () => {
    // The whole point of the opaque id: whatever a provider returned stays on
    // the server. A query string holding `https://cdn1.example/...` is a link
    // that names the CDN to anyone it is pasted to.
    const url = playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' })
    expect(url).not.toContain('http')
    expect(url).not.toContain('/hls/')
  })

  it('TestPlayUrlOmitsDownloadParamByDefault', () => {
    // A "Bağlantı" (copy) link must stay playable inline; adding download=1
    // there would make the shared link download the file instead of playing it.
    expect(playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' })).not.toContain('download')
  })

  it('TestPlayUrlAddsDownloadParamWhenAsked', () => {
    expect(
      playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie', download: true }),
    ).toContain('download=1')
  })

  it('TestPlayUrlAppendsAnExplicitTokenAndNothingElse', () => {
    const parsed = parse(
      playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' }, 'tok123'),
    )
    expect(parsed.searchParams.get('token')).toBe('tok123')
    expect(parsed.searchParams.get('src')).toBe(SOURCE_ID)
  })

  it('TestPlayUrlIsRootRelativeSoItIgnoresTheCurrentPath', () => {
    // Sharing from /media/tmdb:movie:603 must not produce /media/api/stream/...
    expect(playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' }).startsWith('/api/stream/play?')).toBe(true)
  })

  it('TestPlayUrlAlwaysCarriesDownloadForEveryTypeAndEpisode', () => {
    // Every type, every episode: the bug class is a *missing* parameter on some
    // call site, so the guarantee is asserted over the matrix rather than for
    // the one button it was reported from.
    const types = ['movie', 'serie', 'anime'] as const
    for (const type of types) {
      const url = parse(
        playUrl({ sourceId: SOURCE_ID, mediaId: `tmdb:${type}:9`, type, season: 1, episode: 1, download: true }),
      )
      expect(url.searchParams.get('download')).toBe('1')
      expect(url.searchParams.get('type')).toBe(type)
    }
  })

  it('TestPlayUrlOmitsHlsParamByDefaultAndAddsItWhenAsked', () => {
    const plain = parse(playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' }))
    expect(plain.searchParams.get('hls')).toBeNull()

    const remuxed = parse(playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie', hls: true }))
    expect(remuxed.pathname).toBe('/api/stream/play')
    expect(remuxed.searchParams.get('hls')).toBe('1')
    expect(remuxed.searchParams.get('src')).toBe(SOURCE_ID)
    expect(remuxed.searchParams.get('media')).toBe('tmdb:movie:603')
  })
})

describe('downloadUrl', () => {
  it('TestDownloadUrlDefaultsToMkvOnTheRemuxDownloadRoute', () => {
    const parsed = parse(downloadUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' }))
    expect(parsed.pathname).toBe('/api/stream/download')
    expect(parsed.searchParams.get('src')).toBe(SOURCE_ID)
    expect(parsed.searchParams.get('media')).toBe('tmdb:movie:603')
    expect(parsed.searchParams.get('type')).toBe('movie')
    expect(parsed.searchParams.get('format')).toBe('mkv')
    expect(parsed.searchParams.get('download')).toBeNull()
    expect(parsed.searchParams.get('hls')).toBeNull()
  })

  it('TestDownloadUrlSupportsMp4AndEpisodeCoordinates', () => {
    const parsed = parse(
      downloadUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:serie:1396', type: 'serie', season: 2, episode: 5 }, 'mp4'),
    )
    expect(parsed.pathname).toBe('/api/stream/download')
    expect(parsed.searchParams.get('media')).toBe('tmdb:serie:1396')
    expect(parsed.searchParams.get('season')).toBe('2')
    expect(parsed.searchParams.get('episode')).toBe('5')
    expect(parsed.searchParams.get('format')).toBe('mp4')
  })
})

describe('directUrl', () => {
  it('TestDirectUrlBuildsTheMovieQueryString', () => {
    const parsed = parse(directUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' }))
    expect(parsed.pathname).toBe('/api/stream/direct')
    expect(parsed.searchParams.get('src')).toBe(SOURCE_ID)
    expect(parsed.searchParams.get('media')).toBe('tmdb:movie:603')
    expect(parsed.searchParams.get('type')).toBe('movie')
    expect(parsed.searchParams.get('season')).toBeNull()
    expect(parsed.searchParams.get('episode')).toBeNull()
  })

  it('TestDirectUrlCarriesTheEpisodeCoordinates', () => {
    // The same bug class as playUrl's episode test: a direct link built without
    // the coordinates would resolve the SERIES, not the episode the row belongs
    // to, and the user would download the wrong thing from the right button.
    const parsed = parse(
      directUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:serie:1396', type: 'serie', season: 2, episode: 5 }),
    )
    expect(parsed.searchParams.get('media')).toBe('tmdb:serie:1396')
    expect(parsed.searchParams.get('season')).toBe('2')
    expect(parsed.searchParams.get('episode')).toBe('5')
  })

  it('TestDirectUrlNeverAddsDownloadBecauseTheServerDecides', () => {
    // /api/stream/direct reveals the provider URL itself; `download=1` belongs to
    // the proxied route, and a stray one here would read as a request to re-wrap
    // the bytes, which this endpoint does not do.
    expect(directUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' })).not.toContain('download')
  })

  it('TestDirectUrlAsksForJSONWhenTheCopyButtonNeedsABody', () => {
    // The copy button cannot read a manual redirect's Location (opaque response),
    // and must not follow it (that downloads the film). So it needs the JSON
    // mode, and this flag is the only thing that selects it.
    const parsed = parse(directUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' }, { as: 'json' }))
    expect(parsed.pathname).toBe('/api/stream/direct')
    expect(parsed.searchParams.get('as')).toBe('json')
    // Still the same identity — a JSON-mode link for a different title would be a
    // silent, and much harder to notice, version of the same bug.
    expect(parsed.searchParams.get('src')).toBe(SOURCE_ID)
    expect(parsed.searchParams.get('media')).toBe('tmdb:movie:603')
  })
})

describe('shareableUrl', () => {
  it('TestShareableUrlMakesThePathAbsolute', () => {
    const url = parse(shareableUrl('/media/12?type=serie'))
    expect(url.origin).toBe(window.location.origin)
    expect(url.pathname).toBe('/media/12')
    expect(url.searchParams.get('type')).toBe('serie')
  })

  it('TestShareableUrlDoesNotLeakATokenWhenNoneIsGiven', () => {
    // The regression: a copied link used to carry the 24-hour full-access
    // stream token, which is a credential pasted into chat. Nothing may appear
    // in the query string unless a caller explicitly asks for it.
    const url = parse(shareableUrl('/media/12?type=movie'))
    expect(url.search).not.toContain('token')
    expect(url.searchParams.get('token')).toBeNull()
  })

  it('TestShareableUrlAppendsAnExplicitToken', () => {
    // Still supported: a stream link copied for another browser needs the token
    // because the session cookie does not travel with the text.
    const url = parse(
      shareableUrl(`/api/stream/play?src=${encodeURIComponent(SOURCE_ID)}&media=tmdb:movie:603&type=movie`, 'abc123'),
    )
    expect(url.searchParams.get('token')).toBe('abc123')
    expect(url.searchParams.get('src')).toBe(SOURCE_ID)
  })

  it('TestShareableUrlKeepsExistingQueryParams', () => {
    const url = parse(shareableUrl('/media/12?type=serie&season=2&ep=5', 't'))
    expect(url.searchParams.get('type')).toBe('serie')
    expect(url.searchParams.get('season')).toBe('2')
    expect(url.searchParams.get('ep')).toBe('5')
    expect(url.searchParams.get('token')).toBe('t')
  })

  it('TestShareableUrlDoesNotDoubleEncodeThePlayQuery', () => {
    // The colon in a media id must stay a colon. Encoding it twice would send
    // `%253A` and the backend would reject the id as malformed.
    const stream = playUrl({ sourceId: SOURCE_ID, mediaId: 'tmdb:movie:603', type: 'movie' })
    const url = parse(shareableUrl(stream))
    expect(url.pathname).toBe('/api/stream/play')
    expect(url.searchParams.get('media')).toBe('tmdb:movie:603')
  })
})
