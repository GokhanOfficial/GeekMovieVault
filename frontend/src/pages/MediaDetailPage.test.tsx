import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import MediaDetailPage from './MediaDetailPage'
import { renderRoute } from '../test/render'
import { callsTo, onRoute, recordedCalls, replyWith, replyWithError, resetApiMock } from '../test/apiMock'
import { doneEvent, installNdjsonStream, readyEvent, sourceEvent } from '../test/ndjsonMock'
import { makeEpisode, makeMediaDetail, makeMediaItem, makeSeason } from '../test/factories'
import type { MediaDetail } from '../api/media'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const playerMocks = vi.hoisted(() => ({
  hlsLoadSource: vi.fn(),
  artUrls: [] as string[],
  openTracks: null as (() => void) | null,
}))

vi.mock('hls.js', () => {
  class FakeHls {
    static Events = {
      ERROR: 'hlsError',
      MANIFEST_PARSED: 'hlsManifestParsed',
      AUDIO_TRACKS_UPDATED: 'hlsAudioTracksUpdated',
      AUDIO_TRACK_SWITCHED: 'hlsAudioTrackSwitched',
      SUBTITLE_TRACKS_UPDATED: 'hlsSubtitleTracksUpdated',
    }
    static ErrorTypes = {
      NETWORK_ERROR: 'networkError',
      MEDIA_ERROR: 'mediaError',
      OTHER_ERROR: 'otherError',
    }
    static isSupported = () => true
    audioTrack = 0
    audioTracks: unknown[] = []
    currentLevel = -1
    subtitleTrack = -1
    subtitleDisplay = false
    subtitleTracks: unknown[] = []
    on = vi.fn()
    loadSource = vi.fn((url: string) => {
      playerMocks.hlsLoadSource(url)
    })
    attachMedia = vi.fn()
    destroy = vi.fn()
    startLoad = vi.fn()
    recoverMediaError = vi.fn()
  }
  return { default: FakeHls }
})

vi.mock('artplayer', () => {
  class FakeArtplayer {
    static MOBILE_DBCLICK_PLAY = true
    static LOG_VERSION = true
    video: HTMLVideoElement
    isDestroy = false
    currentTime = 0
    duration = 1200
    volume = 1
    subtitleOffset = 0
    notice = { show: '' }
    subtitle = { show: false, switch: vi.fn().mockResolvedValue('') }
    controls = {
      add(item: { name: string; click: () => void }) {
        if (item.name === 'tracks') playerMocks.openTracks = item.click
      },
    }
    setting = { find: vi.fn(), add: vi.fn(), update: vi.fn(), remove: vi.fn() }
    on = vi.fn(() => this)
    once = vi.fn(() => this)
    toggle = vi.fn()
    destroy = vi.fn(() => {
      this.isDestroy = true
    })
    constructor(option: {
      container: HTMLElement
      url: string
      type?: string
      customType?: { m3u8?: (video: HTMLVideoElement, url: string, art: FakeArtplayer) => void }
    }) {
      playerMocks.artUrls.push(option.url)
      const video = document.createElement('video')
      video.setAttribute('src', option.url)
      option.container.innerHTML = ''
      option.container.appendChild(video)
      this.video = video
      if (option.type === 'm3u8' && option.customType?.m3u8) {
        void option.customType.m3u8(video, option.url, this)
      }
    }
  }
  return { default: FakeArtplayer }
})

// The page needs a signed-in user for the favourite button and the stream
// token; the real context would fire getMe() on mount, so it is replaced.
//
// The user is a mutable holder rather than a constant because `vi.mock` is
// hoisted and its factory is fixed for the file: the one test that needs an
// anonymous viewer flips `session.user` instead of re-mocking a module the
// page has already imported.
const SIGNED_IN_USER = {
  id: 1,
  username: 'tester',
  display_name: null as string | null,
  is_admin: false,
  telegram_chat_id: null as string | null,
  created_at: '2026-01-01 00:00:00',
}
const session = vi.hoisted(() => ({ user: null as typeof SIGNED_IN_USER | null }))
vi.mock('../auth/AuthContext', () => ({
  useAuth: () => ({
    user: session.user,
    loading: false,
    bootstrapError: null,
    setUser: vi.fn(),
    logout: vi.fn(),
  }),
}))

/**
 * The detail route now takes a string catalogue id. `tmdb:movie:7` is the shape
 * the backend emits (`catalog.ID.String`); the ids below are the same numbers
 * the old integer fixtures used, wrapped in the real format so a component that
 * still treats an id as a number cannot pass.
 */
const MOVIE_ID = 'tmdb:movie:7'
const SERIES_ID = 'tmdb:serie:8'
const DETAIL_URL = `/media/media/${MOVIE_ID}`
const SERIES_URL = `/media/media/${SERIES_ID}`
/**
 * The progressive stream route. It is a `fetch` stream, not an axios call, so the
 * page tests drive it through `installNdjsonStream` rather than `test/apiMock` —
 * see the note in that helper for why a streaming body cannot go through the axios
 * mock.
 *
 * The doubled `media` segment is the live route (router.go documents why); the
 * frontend and nginx both use this shape.
 */
const STREAM_PATH = '/api/media/media/tmdb:movie:7/sources/stream'

function renderDetail(initialPath = `/media/${MOVIE_ID}?type=movie`) {
  return renderRoute(
    <Routes>
      <Route path="/media/:mediaId" element={<MediaDetailPage />} />
      {/* Where the "Geri" button is expected to land. */}
      <Route path="/search" element={<p>arama sayfası</p>} />
    </Routes>,
    initialPath,
  )
}

/** A film's rows live in the sheet its one amber button opens. */
async function openSheet() {
  await userEvent.click(screen.getByRole('button', { name: 'İzle' }))
}

/** The detail payload the backend answers with for a movie. */
function movieDetail(overrides: Partial<MediaDetail> = {}): MediaDetail {
  return makeMediaDetail({
    id: MOVIE_ID,
    title: 'Yedi',
    type: 'movie',
    overview: 'Bir şehir, yedi gün.',
    seasons: [],
    ...overrides,
  })
}

function seriesDetail(overrides: Partial<MediaDetail> = {}): MediaDetail {
  return makeMediaDetail({
    id: SERIES_ID,
    title: 'Dizi',
    type: 'serie',
    seasons: [
      makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 1, name: 'Başlangıç' })] }),
    ],
    ...overrides,
  })
}

const ORIGINAL_MEDIA_SOURCE = Object.getOwnPropertyDescriptor(window, 'MediaSource')

beforeEach(() => {
  session.user = SIGNED_IN_USER
  resetApiMock()
  playerMocks.hlsLoadSource.mockReset()
  playerMocks.artUrls = []
  playerMocks.openTracks = null
  Object.defineProperty(window, 'MediaSource', {
    value: class {
      static isTypeSupported() {
        return true
      }
    },
    configurable: true,
    writable: true,
  })
  // The stream token is a real endpoint; answering it keeps the copy-link path
  // exercised without an extra stub per test.
  replyWith('get', '/auth/stream-token', { token: 'stream-token-abc' })
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
  // The anonymous test flips the holder; every other test needs it signed in.
  session.user = SIGNED_IN_USER
  if (ORIGINAL_MEDIA_SOURCE) Object.defineProperty(window, 'MediaSource', ORIGINAL_MEDIA_SOURCE)
  else delete (window as { MediaSource?: unknown }).MediaSource
})

describe('MediaDetailPage recovery', () => {
  it('TestMediaDetailPageClearsTheErrorAfterAFailedLoadAndASuccessfulRetry', async () => {
    // The regression: the load effect never reset `error`, and the render guard
    // was `error || !data`, so a single failed request left the page permanently
    // broken even after a later successful load — the only escape was a manual
    // reload.
    replyWithError('get', DETAIL_URL, 'boom')
    const { navigate } = renderDetail()

    expect(await screen.findByRole('alert')).toHaveTextContent('İçerik yüklenemedi')

    replyWith('get', SERIES_URL, movieDetail({ id: SERIES_ID, title: 'Yedi' }))
    // A different id re-runs the load effect, which is exactly the "user tries
    // again" path.
    navigate(`/media/${SERIES_ID}?type=movie`)

    expect(await screen.findByRole('heading', { level: 1, name: 'Yedi' })).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('TestMediaDetailPageRendersTheErrorOnlyWhileThereIsNoData', async () => {
    replyWithError('get', DETAIL_URL, 'boom')
    renderDetail()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('İçerik yüklenemedi')
    expect(callsTo(DETAIL_URL)).toHaveLength(1)
  })

  it('TestMediaDetailPageAbortsTheInFlightRequestWhenTheRouteChanges', async () => {
    // Leaving the page must not leave a promise that sets state on an unmounted
    // component, and a stale response must not overwrite the new one.
    replyWith('get', DETAIL_URL, movieDetail({ title: 'Eski' }))
    replyWith('get', SERIES_URL, movieDetail({ id: SERIES_ID, title: 'Yeni' }))
    const { navigate } = renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Eski' })
    navigate(`/media/${SERIES_ID}?type=movie`)

    expect(await screen.findByRole('heading', { level: 1, name: 'Yeni' })).toBeInTheDocument()
    expect(screen.queryByText('Eski')).toBeNull()
  })
})

describe('MediaDetailPage integration touch', () => {
  const TOUCH = '/user/integrations/touch'

  it('TestMediaDetailPageTellsTheServerOnEachTitleOpened', async () => {
    replyWith('get', DETAIL_URL, movieDetail({ title: 'Eski' }))
    replyWith('get', SERIES_URL, movieDetail({ id: SERIES_ID, title: 'Yeni' }))
    onRoute('post', TOUCH, () => ({ data: null, status: 204 }))
    const { navigate } = renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Eski' })
    expect(callsTo(TOUCH)).toHaveLength(1)

    navigate(`/media/${SERIES_ID}?type=movie`)
    await screen.findByRole('heading', { level: 1, name: 'Yeni' })
    expect(callsTo(TOUCH)).toHaveLength(2)
  })

  it('TestMediaDetailPageStillRendersWhenTheTouchFails', async () => {
    replyWith('get', DETAIL_URL, movieDetail({ title: 'Yedi' }))
    replyWithError('post', TOUCH, 'down')
    renderDetail()

    expect(await screen.findByRole('heading', { level: 1, name: 'Yedi' })).toBeInTheDocument()
    expect(callsTo(TOUCH)).toHaveLength(1)
  })

  it('TestMediaDetailPageDoesNotTouchForAnIdTheCatalogueRefuses', async () => {
    renderDetail('/media/not-an-id')
    await screen.findByRole('heading')
    expect(callsTo(TOUCH)).toHaveLength(0)
  })
})

describe('MediaDetailPage favourite state', () => {
  it('TestMediaDetailPageTakesTheFavouriteStateFromTheServer', async () => {
    // Regression: the heart started as `false` unconditionally, so an already
    // favourited title offered to add itself and the response was swallowed.
    replyWith('get', DETAIL_URL, movieDetail({ is_favorite: true }))
    renderDetail()

    const button = await screen.findByRole('button', { name: /Favorilerden kaldır/ })
    expect(button).toHaveAttribute('aria-pressed', 'true')
  })

  it('TestMediaDetailPageUsesPutForAFavouriteUpsertWithTheStringId', async () => {
    // PUT is idempotent and always 200; POST can answer 409 for a duplicate. The
    // path is where the string id matters: `media_id` is part of the route, and a
    // colon is legal in a path segment.
    replyWith('get', DETAIL_URL, movieDetail({ is_favorite: false }))
    replyWith('put', `/favorites/${MOVIE_ID}/movie`, {
      is_favorite: true,
      created: true,
      user_id: 1,
      media_id: MOVIE_ID,
      media_type: 'movie',
    })
    renderDetail()

    await userEvent.click(await screen.findByRole('button', { name: /Favorilere ekle/ }))

    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Favorilerden kaldır/ })).toBeInTheDocument()
    })
    expect(callsTo(`/favorites/${MOVIE_ID}/movie`)).toHaveLength(1)
    expect(callsTo(`/favorites/${MOVIE_ID}/movie`)[0].method).toBe('put')
  })

  it('TestMediaDetailPageReportsAFailedFavouriteUpdate', async () => {
    // The old code swallowed this in an empty catch, so the button silently
    // reverted with no explanation.
    replyWith('get', DETAIL_URL, movieDetail({ is_favorite: false }))
    replyWithError('put', `/favorites/${MOVIE_ID}/movie`, 'boom')
    renderDetail()

    await userEvent.click(await screen.findByRole('button', { name: /Favorilere ekle/ }))

    expect(await screen.findByText('Favori güncellenemedi. Tekrar dene.')).toBeInTheDocument()
  })
})

describe('MediaDetailPage metadata rendering', () => {
  it('TestMediaDetailPageRendersTheMovieSummary', async () => {
    replyWith(
      'get',
      DETAIL_URL,
      movieDetail({
        year: '2026',
        runtime: 134,
        vote_average: 8.2,
        tagline: 'Yedi gün yeter.',
        original_title: 'Seven',
        cast: [{ id: 1, name: 'Oyuncu', character: 'Dedektif', profile: '', order: 0 }],
      }),
    )
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(screen.getByText('Seven')).toBeInTheDocument()
    expect(screen.getByText(/Yedi gün yeter\./)).toBeInTheDocument()
    expect(screen.getByText('2 sa 14 dk')).toBeInTheDocument()
    expect(screen.getByText('8.2')).toBeInTheDocument()
    expect(screen.getByText('Oyuncu')).toBeInTheDocument()
    expect(screen.getByText('Dedektif')).toBeInTheDocument()
    expect(screen.getByText('Film')).toBeInTheDocument()
  })

  it('TestMediaDetailPageHidesTheOriginalTitleWhenItIsTheSame', async () => {
    replyWith('get', DETAIL_URL, movieDetail({ title: 'Yedi', original_title: 'Yedi' }))
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(screen.getAllByText('Yedi')).toHaveLength(1)
  })

  it('TestMediaDetailPageGivesThePosterAnAltText', async () => {
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    const poster = await screen.findByAltText('Yedi posteri')
    expect(poster).toHaveAttribute('width', '240')
    expect(poster).toHaveAttribute('height', '360')
  })

  it('TestMediaDetailPageFallsBackToAPlaceholderWithoutAPoster', async () => {
    replyWith('get', DETAIL_URL, movieDetail({ poster: '', backdrop: '' }))
    renderDetail()

    expect(await screen.findByText('Poster yok')).toBeInTheDocument()
  })
})

describe('MediaDetailPage seasons', () => {
  it('TestMediaDetailPageSurvivesANullSeasonsArray', async () => {
    // The backend is supposed to send [], but an older row (or a null column)
    // produced `seasons: null`, and the page read `seasons.length` and
    // `seasons.map` straight off it.
    replyWith('get', DETAIL_URL, movieDetail({ seasons: null as unknown as MediaDetail['seasons'] }))
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(screen.queryByRole('heading', { name: 'Bölümler' })).toBeNull()
  })

  it('TestMediaDetailPageSelectsTheSeasonFromTheQueryString', async () => {
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 1, name: 'Birinci' })] }),
          makeSeason({ season_number: 2, episodes: [makeEpisode({ episode_number: 4, name: 'Dördüncü' })] }),
        ],
      }),
    )
    renderDetail(`/media/${SERIES_ID}?type=serie&season=2&ep=4`)

    // Deep link from an episode card: season 2 must be the open one and its
    // episode highlighted, not "whatever index 0 happens to be".
    expect(await screen.findByText('Dördüncü')).toBeInTheDocument()
    expect(screen.queryByText('Birinci')).toBeNull()
    expect(screen.getByRole('button', { name: 'Sezon 2' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('TestMediaDetailPageFallsBackToTheFirstSeasonForAnUnknownSeason', async () => {
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 1, name: 'Birinci' })] }),
          makeSeason({
            season_number: 2,
            episodes: [makeEpisode({ episode_number: 1, name: 'İkinci sezon' })],
          }),
        ],
      }),
    )
    renderDetail(`/media/${SERIES_ID}?type=serie&season=9`)

    expect(await screen.findByText('Birinci')).toBeInTheDocument()
  })

  it('TestMediaDetailPageSwitchesSeasonsOnClick', async () => {
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 1, name: 'Birinci' })] }),
          makeSeason({
            season_number: 2,
            episodes: [makeEpisode({ episode_number: 1, name: 'İkinci sezon' })],
          }),
        ],
      }),
    )
    renderDetail(`/media/${SERIES_ID}?type=serie`)

    await screen.findByText('Birinci')
    await userEvent.click(screen.getByRole('button', { name: 'Sezon 2' }))

    expect(await screen.findByText('İkinci sezon')).toBeInTheDocument()
    expect(screen.queryByText('Birinci')).toBeNull()
  })

  it('TestMediaDetailPageSwitchesSeasonWithoutRefetchingTheTitle', async () => {
    // `wantedSeason` used to be a dependency of the load effect, so a deep
    // link that only changed `?season=` re-fetched the whole detail payload and
    // reset the favourite state to false on the way.
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        is_favorite: true,
        seasons: [
          makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 1, name: 'Birinci' })] }),
          makeSeason({ season_number: 2, episodes: [makeEpisode({ episode_number: 4, name: 'Dördüncü' })] }),
        ],
      }),
    )
    const { navigate } = renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)

    expect(await screen.findByText('Birinci')).toBeInTheDocument()
    expect(callsTo(SERIES_URL)).toHaveLength(1)

    navigate(`/media/${SERIES_ID}?type=serie&season=2`)

    expect(await screen.findByText('Dördüncü')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sezon 2' })).toHaveAttribute('aria-pressed', 'true')
    // One request for the whole visit, and the heart keeps the server's answer.
    expect(callsTo(SERIES_URL)).toHaveLength(1)
    expect(screen.getByRole('button', { name: /Favorilerden kaldır/ })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('MediaDetailPage route validation', () => {
  it.each([
    ['non-catalogue id', '/media/abc?type=movie', '/media/media/abc'],
    ['legacy migrated id', '/media/legacy:7?type=movie', '/media/media/legacy:7'],
    ['unknown catalogue kind', '/media/tmdb:podcast:7?type=movie', '/media/media/tmdb:podcast:7'],
    ['leading zero id', '/media/tmdb:movie:0603?type=movie', '/media/media/tmdb:movie:0603'],
  ])('rejects %s without calling the API', async (_, path, apiPath) => {
    renderDetail(path)
    expect(await screen.findByRole('alert')).toHaveTextContent('Geçersiz içerik bağlantısı')
    expect(callsTo(apiPath)).toHaveLength(0)
  })
})

describe('MediaDetailPage request shape', () => {
  it('TestMediaDetailPageAsksForTheTypeFromTheQueryString', async () => {
    // `type` is not derivable from the payload on a search deep link, and a
    // wrong value is a 400 from the backend.
    replyWith('get', SERIES_URL, seriesDetail())
    renderDetail(`/media/${SERIES_ID}?type=serie`)

    await screen.findByRole('heading', { level: 1, name: 'Dizi' })
    expect(callsTo(SERIES_URL)[0].params).toMatchObject({ type: 'serie' })
  })

  it('TestMediaDetailPageDefaultsToMovieForAnUnknownType', async () => {
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail(`/media/${MOVIE_ID}?type=bogus`)

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(callsTo(DETAIL_URL)[0].params).toMatchObject({ type: 'movie' })
  })
})

describe('MediaDetailPage sources', () => {
  /**
   * The page streams sources instead of fetching them in one body, and that changes
   * what "loading" means — so the rules these tests hold are stated in the new terms:
   *
   * 1. **A signed-OUT viewer is never streamed to.** The route requires auth, so
   *    firing it for an anonymous visit produces a 401 per view and paints a failure
   *    over a title that is perfectly available after signing in.
   * 2. **A film starts on MOUNT; a series waits for an episode.** Opening a title is
   *    asking for its sources, but a season's worth of fan-outs at once is what
   *    rate-limits a provider for everybody.
   * 3. **A row is clickable the moment its provider answers.** That is the whole
   *    phase, and it is asserted by pushing events one at a time and checking the
   *    page between them.
   */
  it('TestMediaDetailPageStartsAFilmStreamOnMountForASignedInViewer', async () => {
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    // No click: opening a film IS the request when a session exists.
    await waitFor(() => expect(stream.calls()).toBe(1))
    expect(stream.url.searchParams.get('type')).toBe('movie')
    // A film carries no episode coordinates.
    expect(stream.url.searchParams.get('season')).toBeNull()
    expect(stream.url.searchParams.get('episode')).toBeNull()
  })

  it('TestMediaDetailPageIzleOpensTheSheetInsteadOfStartingASecondStream', async () => {
    // The film is already streaming on mount, so "İzle" must not ask again: one
    // press would be a second fan-out over the same title, and the run registry
    // would merge them into one stream whose subscribers each think they caused it.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    expect(screen.queryByRole('dialog')).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: 'İzle' }))

    expect(screen.getByRole('dialog', { name: 'Kaynaklar' })).toBeInTheDocument()
    expect(stream.calls()).toBe(1)
  })

  it('TestMediaDetailPageDoesNotStreamForAnAnonymousViewer', async () => {
    // The route answers 401 without a session, so every anonymous view would render
    // a failure over a title that works fine once signed in.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    session.user = null
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(stream.calls()).toBe(0)
    expect(await screen.findByText('Kaynaklar için giriş yap.')).toBeInTheDocument()
  })

  it('TestMediaDetailPageShowsEachProviderRowAsItAnswers', async () => {
    // The progressive property, measured: the first provider's row is on screen and
    // clickable while the second is still searching.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))

    await openSheet()
    stream.push(readyEvent([
      { key: 'hizli', display: 'Hızlı' },
      { key: 'yavas', display: 'Yavaş' },
    ]))
    // Both providers are named as searching before anything answers.
    await screen.findByText('Hızlı')
    await screen.findByText('Yavaş')

    stream.push(sourceEvent({ id: 'hizli:1080p:aaa', provider: 'hizli', display: 'Hızlı' }))
    const row = await screen.findByRole('button', { name: /Hızlı · 1080p kaynağını oynat/ })
    expect(row).toBeInTheDocument()
    // The other provider is still searching, and the stream is not over.
    expect(screen.getByText('Yavaş')).toBeInTheDocument()

    stream.push(doneEvent({ count: 1, providers_with_sources: 1, partial: true }))
    await waitFor(() => expect(screen.queryByText('Yavaş')).toBeNull())
  })

  it('TestMediaDetailPageExplainsAnEmptySourceListWithARetry', async () => {
    // Zero rows after `done` is a *successful* answer, not an error: the fan-out ran
    // and nobody had the title. It gets its own copy and a retry, because a provider
    // that is merely slow may answer a minute later.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([{ key: 'a', display: 'A' }]))
    stream.push({ t: 'empty', provider: 'a', at_ms: 50 })
    // `partial` stays false on purpose: provider A ANSWERED, with nothing. The
    // timeout wording belongs to `failed`, and using it here would tell the viewer
    // to retry against a provider that is simply not carrying the title.
    stream.push(doneEvent())

    expect(await screen.findByText('Bu yapım için kaynak bulunamadı.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Tekrar dene' })).toBeInTheDocument()
  })

  it('TestMediaDetailPageNamesTheProvidersThatTimedOut', async () => {
    // `partial` with nothing in it means "the providers were slow", which is worth a
    // retry prompt rather than an outage message — and naming them makes it concrete.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([
      { key: '7-provider-a', display: 'Provider A' },
      { key: '7-provider-b', display: 'Provider B' },
    ]))
    stream.push({ t: 'failed', provider: '7-provider-a', error: 'timeout', at_ms: 20 })
    stream.push({ t: 'failed', provider: '7-provider-b', error: 'timeout', at_ms: 30 })
    stream.push(doneEvent({ partial: true }))

    expect(
      await screen.findByText(/Sağlayıcılar zamanında yanıt vermedi \(7-provider-a, 7-provider-b\)/),
    ).toBeInTheDocument()
  })

  it('TestMediaDetailPageReportsAFailedStreamAsAnError', async () => {
    // A 5xx/429 is not "no sources": different words, and retry is the only action.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.failWith(500, { error: 'boom' })
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    const alert = await screen.findByRole('alert')
    // The server's own sentence wins when it sends one: the Go handler answers
    // 503 "Sağlayıcı servisi yapılandırılmamış", which is more specific than
    // anything this page could invent. The generic fallback is for a body that
    // carries no message (a proxy page, a bare status line).
    expect(alert).toHaveTextContent('boom')
    expect(screen.queryByText('Bu yapım için kaynak bulunamadı.')).toBeNull()
    expect(screen.getByRole('button', { name: 'Tekrar dene' })).toBeInTheDocument()
  })

  it.each([true, false])('uses the probed playback mode for directPlayable=%s', async (directPlayable) => {
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    const id = 'provider-a:1080p:abc123'
    const info = {
      id, directPlayable, bitrateMbps: 4.2, audioTracks: [{ language: 'tur' }],
      subtitleTracks: directPlayable ? [] : [{ language: 'eng' }],
    }
    const probe = '/media/sources/probe'
    replyWith('post', probe, new Response(JSON.stringify(info) + '\n').body)
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id, provider: 'provider-a', display: 'Provider A', format: 'mp4' }))
    await openSheet()
    const button = await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ })
    expect(callsTo(probe)).toHaveLength(0)
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    expect(await screen.findByText('4.2 Mbps')).toBeInTheDocument()
    expect(screen.getByText('Ses · TR')).toBeInTheDocument()
    expect(callsTo(probe)).toHaveLength(1)
    expect(callsTo(probe)[0].body).toMatchObject({ media: MOVIE_ID, type: 'movie', source_ids: [id] })
    if (directPlayable) expect(screen.getByText('Doğrudan')).toBeInTheDocument()
    else expect(screen.getByText('Altyazı · EN')).toBeInTheDocument()
    await userEvent.click(button)
    await waitFor(() => expect(playerMocks.artUrls.length).toBeGreaterThan(0))
    const url = new URL(playerMocks.artUrls[0], window.location.origin)
    expect(url.pathname).toBe('/api/stream/play')
    expect(url.searchParams.get('hls')).toBe(directPlayable ? null : '1')
    if (directPlayable) expect(playerMocks.hlsLoadSource).not.toHaveBeenCalled()
  })

  it('TestMediaDetailPageHandsTheChosenSourceToThePlayer', async () => {
    // The player URL carries the source id, never a provider URL: the whole point of
    // the opaque id is that what a provider returned stays server-side.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:abc123', provider: 'provider-a', display: 'Provider A', format: 'mp4' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))

    await openSheet()
    await userEvent.click(await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ }))

    const video = await waitFor(() => {
      const element = document.querySelector('video')
      if (!element) throw new Error('no player rendered')
      return element
    })
    const src = new URL(video.getAttribute('src') ?? '', window.location.origin)
    expect(src.pathname).toBe('/api/stream/play')
    expect(src.searchParams.get('src')).toBe('provider-a:1080p:abc123')
    expect(src.searchParams.get('media')).toBe(MOVIE_ID)
    expect(src.searchParams.get('type')).toBe('movie')
    // Missing probe metadata keeps realtime remuxed HLS (`hls=1`).
    expect(src.searchParams.get('hls')).toBe('1')
    // Playing is not downloading.
    expect(src.searchParams.get('download')).toBeNull()
  })

  it('TestMediaDetailPageAsksTheStreamForTheEpisodeItWasOpenedFor', async () => {
    // A series episode resolves its own source; sending the show's id with no
    // coordinates would get a film-shaped answer nobody can play. Nothing streams
    // until an episode is chosen.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({
            season_number: 2,
            episodes: [makeEpisode({ episode_number: 5, name: 'Beşinci' })],
          }),
        ],
      }),
    )
    renderDetail(`/media/${SERIES_ID}?type=serie&season=2`)

    await screen.findByText('Beşinci')
    expect(stream.calls()).toBe(0)

    await userEvent.click(screen.getByRole('button', { name: 'S2 B5: Beşinci — izle' }))

    await waitFor(() => expect(stream.calls()).toBe(1))
    expect(stream.url.searchParams.get('type')).toBe('serie')
    expect(stream.url.searchParams.get('season')).toBe('2')
    expect(stream.url.searchParams.get('episode')).toBe('5')
    // The panel names what the rows belong to, so a season with several episodes
    // open does not leave the viewer guessing.
    expect(await screen.findByText('2. sezon 5. bölüm: Beşinci')).toBeInTheDocument()
  })
})

describe('MediaDetailPage player link', () => {
  it('TestMediaDetailPageOffersNoPlayerLinkBeforeASourceIsChosen', async () => {
    // The link IS the playing stream: there is nothing to hand to VLC before the
    // fan-out has answered. Offering it early would copy a URL that 400s on a
    // missing `src`.
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(screen.queryByRole('button', { name: /Oynatıcı bağlantısı/ })).toBeNull()
  })

  it('TestMediaDetailPageCopiesThePlaybackUrlWithAToken', async () => {
    // A shared link is opened in another browser, where the session cookie does
    // not exist, so the stream token has to travel with it.
    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    replyWith('get', DETAIL_URL, movieDetail())
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:5b5d37e41cb3132d', provider: 'provider-a', display: 'Provider A', format: 'mp4' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await openSheet()
    await userEvent.click(await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ }))
    await userEvent.click(await screen.findByRole('button', { name: /Oynatıcı bağlantısı/ }))

    await waitFor(() => {
      expect(writeText).toHaveBeenCalledTimes(1)
    })
    const copied = new URL(String(writeText.mock.calls[0][0]))
    expect(copied.pathname).toBe('/api/stream/play')
    expect(copied.searchParams.get('src')).toBe('provider-a:1080p:5b5d37e41cb3132d')
    expect(copied.searchParams.get('media')).toBe(MOVIE_ID)
    expect(copied.searchParams.get('token')).toBe('stream-token-abc')
    // Sharing is not downloading: a copied link must stay playable.
    expect(copied.searchParams.get('download')).toBeNull()
  })

  it('TestMediaDetailPageFetchesTheStreamTokenOnlyWhenALinkIsAskedFor', async () => {
    // Mount-time fetching is what produced broken links: `streamToken` started
    // as '' and `shareableUrl` omits the parameter for an empty token, so any
    // click before the response landed copied a URL that answers 401 in VLC.
    replyWith('get', DETAIL_URL, movieDetail())
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(callsTo('/auth/stream-token')).toHaveLength(0)

    // The film streams on mount, so the source arrives without an 'İzle' click.
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:5b5d37e41cb3132d', provider: 'provider-a', display: 'Provider A', format: 'mp4' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await openSheet()
    await userEvent.click(await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ }))
    await userEvent.click(screen.getByRole('button', { name: /Oynatıcı bağlantısı/ }))

    await waitFor(() => {
      expect(callsTo('/auth/stream-token')).toHaveLength(1)
    })
    // The token has to name the same title as the link it is appended to.
    expect(callsTo('/auth/stream-token')[0].params).toMatchObject({ media: MOVIE_ID, type: 'movie' })
  })

  it('TestMediaDetailPageTellsTheUserWhenTheCopyFailed', async () => {
    // The old code swallowed the clipboard rejection, so the user believed the
    // link was on their clipboard.
    const writeText = vi
      .spyOn(navigator.clipboard, 'writeText')
      .mockRejectedValue(new Error('denied') as never)
    replyWith('get', DETAIL_URL, movieDetail())
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:5b5d37e41cb3132d', provider: 'provider-a', display: 'Provider A', format: 'mp4' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await openSheet()
    await userEvent.click(await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ }))
    await userEvent.click(await screen.findByRole('button', { name: /Oynatıcı bağlantısı/ }))

    expect(
      await screen.findByText('Oynatıcı bağlantısı kopyalanamadı. Tarayıcının pano iznini kontrol edip tekrar dene.'),
    ).toBeInTheDocument()
    expect(writeText).toHaveBeenCalled()
  })

  it('TestMediaDetailPageSaysSoWhenTheStreamTokenCannotBeFetched', async () => {
    // The failure used to be a console.error: the clipboard still received a
    // tokenless URL and the user was told the link had been copied.
    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    replyWithError('get', '/auth/stream-token', 'boom')
    replyWith('get', DETAIL_URL, movieDetail())
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:5b5d37e41cb3132d', provider: 'provider-a', display: 'Provider A', format: 'mp4' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await openSheet()
    await userEvent.click(await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ }))
    await userEvent.click(await screen.findByRole('button', { name: /Oynatıcı bağlantısı/ }))

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('yetkilendirme kodu alınamadı')
    expect(writeText).not.toHaveBeenCalled()
  })
})

describe('MediaDetailPage accessibility', () => {
  it('TestMediaDetailPageHasNoAxeViolations', async () => {
    const { axe } = await import('../test/axe')
    replyWith('get', DETAIL_URL, movieDetail())
    const { container } = renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(await axe(container)).toHaveNoViolations()
  })

  it('TestMediaDetailPageSourcesPanelHasNoAxeViolations', async () => {
    // The sheet renders inside the page, so the container covers it and the
    // page behind it together.
    const { axe } = await import('../test/axe')
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    const { container } = renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:5b5d37e41cb3132d', provider: 'provider-a', display: 'Provider A' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))

    await openSheet()
    await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ })
    expect(await axe(container)).toHaveNoViolations()
  })
})

describe('MediaDetailPage accessibility of the theatre', () => {
  it('TestMediaDetailPageTheatreHasNoAxeViolations', async () => {
    const { axe } = await import('../test/axe')
    const stream = installNdjsonStream('/api/media/media/tmdb:serie:8/sources/stream')
    stream.install()
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        status: 'Ended',
        cast: [{ id: 1, name: 'Oyuncu', character: 'Dedektif', profile: '', order: 0 }],
        crew: [{ id: 2, name: 'Yazar', profile: '', job: 'Writer', department: 'Writing' }],
      }),
    )
    replyWith('get', `${SERIES_URL}/similar`, { items: [makeMediaItem()] })
    const { container } = renderDetail(`/media/${SERIES_ID}?type=serie`)

    await userEvent.click(await screen.findByRole('button', { name: 'S1 B1: Başlangıç — izle' }))
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-b', display: 'Provider B' }]))
    stream.push(sourceEvent({ id: 'provider-b:1080p:e1', provider: 'provider-b', display: 'Provider B' }))
    await userEvent.click(await screen.findByRole('button', { name: /Provider B · 1080p kaynağını oynat/ }))

    expect(await screen.findByText('Şimdi oynatılıyor')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Video oynatıcı' })).toHaveFocus()
    expect(await axe(container)).toHaveNoViolations()
  })
})

describe('MediaDetailPage theater UX, collapsible sources & library tracking', () => {
  async function playWithExternalSubtitle() {
    const stream = installNdjsonStream('/api/media/media/tmdb:serie:8/sources/stream')
    stream.install()
    replyWith('get', SERIES_URL, seriesDetail({
      seasons: [makeSeason({
        season_number: 1,
        episodes: [
          makeEpisode({ episode_number: 1, name: 'Başlangıç' }),
          makeEpisode({ episode_number: 2, name: 'Devam' }),
        ],
      })],
    }))
    replyWith('get', `${SERIES_URL}/subtitles`, {
      subtitles: [{
        id: 's1', lang: 'tur', srclang: 'tr', label: 'Türkçe · Version A', source: 'addon-1',
        url: '/api/stream/subtitle?id=s1&k=private',
      }],
    })
    renderDetail(`/media/${SERIES_ID}?type=serie`)
    await userEvent.click(await screen.findByRole('button', { name: 'S1 B1: Başlangıç — izle' }))
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:abc', provider: 'provider-a', display: 'Provider A' }))
    await userEvent.click(await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ }))
    await waitFor(() => expect(playerMocks.openTracks).toBeTypeOf('function'))
    act(() => playerMocks.openTracks!())
    await userEvent.click(await screen.findByRole('button', { name: 'Version A' }))
    await userEvent.click(screen.getByRole('button', { name: 'Altyazıyı yarım saniye geciktir' }))
    expect(screen.getByText(/Seçili harici altyazı/)).toBeInTheDocument()
  }

  it('only includes the playing subtitle in the source sheet for that episode', async () => {
    await playWithExternalSubtitle()
    await userEvent.click(screen.getByRole('button', { name: /Kaynağı değiştir/ }))
    await userEvent.click(screen.getByRole('button', { name: /indir ve bağlantı/ }))
    const mp4 = () => new URL(screen.getByRole<HTMLAnchorElement>('link', { name: /MP4 olarak indir/ }).href)
    expect(mp4().searchParams.get('subtitle')).toBe('s1')
    expect(mp4().searchParams.get('subtitleOffset')).toBe('0.5')
    await userEvent.click(screen.getByRole('button', { name: 'Kaynakları gizle' }))

    const next = installNdjsonStream('/api/media/media/tmdb:serie:8/sources/stream')
    next.install()
    await userEvent.click(screen.getByRole('button', { name: 'S1 B2: Devam — izle' }))
    await waitFor(() => expect(next.calls()).toBe(1))
    next.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    next.push(sourceEvent({ id: 'provider-a:1080p:abc', provider: 'provider-a', display: 'Provider A' }))
    await userEvent.click(await screen.findByRole('button', { name: /indir ve bağlantı/ }))
    expect(mp4().searchParams.get('episode')).toBe('2')
    expect(mp4().searchParams.has('subtitle')).toBe(false)
    expect(mp4().searchParams.has('subtitleOffset')).toBe(false)
  })

  it('prepares the selected external subtitle with its delay and only retries without it on request', async () => {
    await playWithExternalSubtitle()
    const save = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined)
    const requests: URL[] = []
    vi.mocked(fetch).mockImplementation(async (input) => {
      requests.push(new URL(String(input), location.origin))
      return requests.length === 1
        ? Response.json({ code: 'download_subtitle_failed' }, { status: 502 })
        : Response.json({ ticket: 'ticket-1' })
    })
    await userEvent.click(screen.getByRole('link', { name: 'İndir (MKV)' }))
    expect(requests).toHaveLength(1)
    expect(Object.fromEntries(requests[0].searchParams)).toEqual({
      media: SERIES_ID, type: 'serie', season: '1', episode: '1', src: 'provider-a:1080p:abc',
      format: 'mkv', prepare: '1', subtitle: 's1', subtitleOffset: '0.5',
    })
    expect(await screen.findByRole('alert')).toHaveTextContent(/altyazı/i)
    expect(save).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: /Altyazısız indir/ }))
    expect(requests).toHaveLength(2)
    expect(Object.fromEntries(requests[1].searchParams)).toEqual({
      media: SERIES_ID, type: 'serie', season: '1', episode: '1', src: 'provider-a:1080p:abc',
      format: 'mkv', prepare: '1',
    })
    expect(save).toHaveBeenCalledOnce()
    expect(save.mock.instances[0]).toHaveAttribute('href', '/api/stream/download?ticket=ticket-1')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('TestMediaDetailPageCollapsesSourcesAfterSelectionAndOffersActiveSourceControls', async () => {
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-a', display: 'Provider A' }]))
    stream.push(sourceEvent({ id: 'provider-a:1080p:abc123', provider: 'provider-a', display: 'Provider A', format: 'hls' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))

    // Select a source: SourcesPanel collapses automatically!
    await openSheet()
    await userEvent.click(await screen.findByRole('button', { name: /Provider A · 1080p kaynağını oynat/ }))

    expect(screen.queryByRole('heading', { name: 'Kaynaklar' })).toBeNull()

    // Active-source bar offers MKV & MP4 downloads and toggle button.
    const mkvLink = screen.getByRole('link', { name: /İndir \(MKV\)/ })
    expect(mkvLink.getAttribute('href')).toContain('/api/stream/download?')
    expect(mkvLink.getAttribute('href')).toContain('format=mkv')
    const mp4Link = screen.getByRole('link', { name: /İndir \(MP4\)/ })
    expect(mp4Link.getAttribute('href')).toContain('format=mp4')

    // The sheet reopens on the same list, with nothing asked twice.
    const toggleBtn = screen.getByRole('button', { name: /Kaynağı değiştir \(1\)/ })
    await userEvent.click(toggleBtn)
    expect(screen.getByRole('heading', { name: 'Kaynaklar' })).toBeInTheDocument()
    expect(stream.calls()).toBe(1)
  })

  it('TestMediaDetailPageProvidesPrevNextEpisodeNavigationBesidePlayerBar', async () => {
    const stream = installNdjsonStream('/api/media/media/tmdb:serie:8/sources/stream')
    stream.install()
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({
            season_number: 1,
            episodes: [
              makeEpisode({ episode_number: 1, name: 'Birinci Bölüm' }),
              makeEpisode({ episode_number: 2, name: 'İkinci Bölüm' }),
            ],
          }),
        ],
      }),
    )
    renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)

    await screen.findByText('Birinci Bölüm')
    await userEvent.click(screen.getByRole('button', { name: 'S1 B1: Birinci Bölüm — izle' }))
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-b', display: 'Provider B' }]))
    stream.push(sourceEvent({ id: 'provider-b:1080p:e1', provider: 'provider-b', display: 'Provider B', format: 'hls' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))

    await userEvent.click(await screen.findByRole('button', { name: /Provider B · 1080p kaynağını oynat/ }))

    // Prev is disabled on episode 1, Next is enabled and opens episode 2 sources.
    expect(screen.getByRole('button', { name: /Önceki bölüm/ })).toBeDisabled()
    const nextBtn = screen.getByRole('button', { name: /Sonraki bölüm/ })
    expect(nextBtn).toBeEnabled()

    await userEvent.click(nextBtn)
    await waitFor(() => expect(stream.calls()).toBe(2))
    expect(stream.url.searchParams.get('season')).toBe('1')
    expect(stream.url.searchParams.get('episode')).toBe('2')
    // Sources panel reopened for the next episode!
    expect(screen.getByRole('heading', { name: 'Kaynaklar' })).toBeInTheDocument()
  })

  it('TestMediaDetailPageMergesResumeIntoThePrimaryActionAndShowsProgressAndLibraryActions', async () => {
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({
            season_number: 1,
            episodes: [
              makeEpisode({ episode_number: 1, name: 'Başlangıç' }),
              makeEpisode({ episode_number: 2, name: 'Devam' }),
            ],
          }),
        ],
      }),
    )
    replyWith('get', `/user/media/${encodeURIComponent(SERIES_ID)}/status`, {
      media_id: SERIES_ID,
      in_watchlist: false,
      is_watched: false,
      collection_ids: [],
      progress: [
        {
          media_id: SERIES_ID,
          media_type: 'serie',
          season: 1,
          episode: 1,
          position_seconds: 2400,
          duration_seconds: 2500,
          progress_percent: 96,
          completed: true,
          title: 'Dizi',
          poster: '',
          backdrop: '',
          updated_at: '2026-11-25T10:00:00Z',
        },
        {
          media_id: SERIES_ID,
          media_type: 'serie',
          season: 1,
          episode: 2,
          position_seconds: 620,
          duration_seconds: 2400,
          progress_percent: 26,
          completed: false,
          title: 'Dizi',
          poster: '',
          backdrop: '',
          updated_at: '2026-11-25T12:00:00Z',
        },
      ],
      latest_progress: {
        media_id: SERIES_ID,
        media_type: 'serie',
        season: 1,
        episode: 2,
        position_seconds: 620,
        duration_seconds: 2400,
        progress_percent: 26,
        completed: false,
        title: 'Dizi',
        poster: '',
        backdrop: '',
        updated_at: '2026-11-25T12:00:00Z',
      },
    })
    replyWith('get', '/user/lists', {
      lists: [
        {
          id: 42,
          slug: 'favori-bilimkurgu',
          name: 'Bilimkurgu',
          kind: 'collection',
          source: 'local',
          item_count: 1,
          created_at: '2026-11-25T00:00:00Z',
          updated_at: '2026-11-25T00:00:00Z',
        },
      ],
    })
    replyWith('put', '/user/lists/watchlist/items', { ok: true })
    replyWith('put', '/user/lists/42/items', { ok: true })

    renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)

    // The one amber button carries where the viewer left off.
    expect(await screen.findByRole('button', { name: 'Devam et (S1 B2, 10:20)' })).toBeInTheDocument()
    expect(screen.getByRole('progressbar', { name: 'İzleme ilerlemesi' })).toHaveAttribute('aria-valuenow', '26')

    // Episode 1 shows the watched mark, Episode 2 shows its progress bar.
    expect(screen.getAllByText('İzlendi')).toHaveLength(2)
    expect(screen.getByRole('progressbar', { name: /Devam izleme ilerlemesi/ })).toHaveAttribute('aria-valuenow', '26')

    // Toggle watchlist
    const watchlistBtn = screen.getByRole('button', { name: 'Sonra izle' })
    await userEvent.click(watchlistBtn)
    await waitFor(() => expect(watchlistBtn).toHaveAttribute('aria-pressed', 'true'))
    expect(callsTo('/user/lists/watchlist/items')).toHaveLength(1)

    // Open collection popover and add to Bilimkurgu
    await userEvent.click(screen.getByRole('button', { name: /Koleksiyon/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Bilimkurgu' }))
    await waitFor(() => expect(callsTo('/user/lists/42/items')).toHaveLength(1))
  })

  describe('with the backend verdict on what to watch next', () => {
    const statusUrl = `/user/media/${encodeURIComponent(SERIES_ID)}/status`
    const base = { media_id: SERIES_ID, in_watchlist: false, is_watched: false, collection_ids: [], progress: [], latest_progress: null }
    const watchedAt = '2026-11-25T10:00:00Z'

    function aSeries(lastAirDate = '2020-01-01') {
      replyWith(
        'get',
        SERIES_URL,
        seriesDetail({
          seasons: [
            makeSeason({
              season_number: 1,
              episodes: [
                makeEpisode({ episode_number: 1, name: 'Başlangıç' }),
                makeEpisode({ episode_number: 2, name: 'Devam' }),
                makeEpisode({ episode_number: 3, name: 'Son', air_date: lastAirDate }),
              ],
            }),
          ],
        }),
      )
      replyWith('get', '/user/lists', { lists: [] })
    }

    it('TestMediaDetailPagePrimaryActionFollowsNextUpAndRefreshesAfterAMark', async () => {
      aSeries()
      replyWith('get', statusUrl, {
        ...base,
        watched_episodes: [{ season: 1, episode: 1, watched_at: watchedAt }],
        next_up: { season: 1, episode: 2, reason: 'next' },
      })
      replyWith('post', `/user/media/${encodeURIComponent(SERIES_ID)}/watched`, {
        watched_episodes: [1, 2].map((episode) => ({ season: 1, episode, watched_at: watchedAt })),
        next_up: { season: 1, episode: 3, reason: 'next' },
      })

      renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)
      expect(await screen.findByRole('button', { name: "S1 B2'yi izle" })).toBeInTheDocument()

      await userEvent.click(screen.getByRole('button', { name: 'S1 B2: Devam — izlendi' }))
      expect(await screen.findByRole('button', { name: "S1 B3'ü izle" })).toBeInTheDocument()
      expect(callsTo(`/user/media/${encodeURIComponent(SERIES_ID)}/watched`)[0].body).toEqual({
        action: 'mark',
        scope: 'episode',
        season: 1,
        episode: 2,
      })
    })

    it('TestMediaDetailPageUpcomingNextUpIsADisabledNotice', async () => {
      aSeries('2999-01-01')
      replyWith('get', statusUrl, {
        ...base,
        watched_episodes: [1, 2].map((episode) => ({ season: 1, episode, watched_at: watchedAt })),
        next_up: { season: 1, episode: 3, reason: 'upcoming', air_date: '2999-01-01' },
      })

      renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)
      expect(await screen.findByRole('button', { name: 'Yeni bölüm: 1 Ocak 2999' })).toBeDisabled()
    })

    it('TestMediaDetailPageCompletedNextUpRestartsFromTheFirstEpisode', async () => {
      aSeries()
      replyWith('get', statusUrl, {
        ...base,
        watched_episodes: [1, 2, 3].map((episode) => ({ season: 1, episode, watched_at: watchedAt })),
        next_up: { season: 0, episode: 0, reason: 'completed' },
      })

      renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)
      expect(await screen.findByRole('button', { name: 'Tamamlandı · Baştan izle' })).toBeEnabled()
    })
  })
})

/** Rejects the way axios does for an answered request. */
function replyWithStatus(url: string, status: number) {
  onRoute('get', url, () => {
    throw Object.assign(new Error(`status ${status}`), { response: { status } })
  })
}

describe('MediaDetailPage failures name their cause', () => {
  it('TestMediaDetailPageSaysA404IsMissingRatherThanBlamingTheConnection', async () => {
    replyWithStatus(DETAIL_URL, 404)
    renderDetail()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('İçerik bulunamadı')
    expect(alert).not.toHaveTextContent(/[Bb]ağlantı/)
    expect(screen.queryByRole('button', { name: 'Tekrar dene' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Geri dön' })).toBeInTheDocument()
  })

  it('TestMediaDetailPageRetriesAServerFailureInPlace', async () => {
    replyWithStatus(DETAIL_URL, 503)
    renderDetail()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('İçerik yüklenemedi')
    expect(alert).toHaveTextContent('Sunucu')

    replyWith('get', DETAIL_URL, movieDetail())
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Yedi' })).toBeInTheDocument()
  })
})

describe('MediaDetailPage source sheet', () => {
  it('TestMediaDetailPageReportsTheFilmsSearchBesideTheClosedSheet', async () => {
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'a', display: 'A' }]))
    stream.push(sourceEvent({ id: 'a:1080p:x', provider: 'a', display: 'A' }))
    stream.push(doneEvent({ count: 1 }))

    expect(await screen.findByText('1 kaynak hazır')).toBeInTheDocument()
  })

  it('TestMediaDetailPageClosesTheSheetOnEscapeAndReturnsFocus', async () => {
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    const play = await screen.findByRole('button', { name: 'İzle' })
    await userEvent.click(play)
    expect(screen.getByRole('dialog', { name: 'Kaynaklar' })).toHaveFocus()

    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(play).toHaveFocus()
  })

  it('TestMediaDetailPageReopensTheSameEpisodeWithoutASecondFanOut', async () => {
    const stream = installNdjsonStream('/api/media/media/tmdb:serie:8/sources/stream')
    stream.install()
    replyWith('get', SERIES_URL, seriesDetail())
    renderDetail(`/media/${SERIES_ID}?type=serie`)

    const episode = await screen.findByRole('button', { name: 'S1 B1: Başlangıç — izle' })
    await userEvent.click(episode)
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'provider-b', display: 'Provider B' }]))
    await userEvent.click(screen.getByRole('button', { name: 'Kaynakları gizle' }))
    await userEvent.click(episode)

    expect(stream.calls()).toBe(1)
    expect(screen.getByRole('dialog', { name: 'Kaynaklar' })).toBeInTheDocument()
  })

  it('TestMediaDetailPageAbortsTheStreamWhenTheTitleChanges', async () => {
    // "Benzer yapımlar" navigates title to title without leaving the route, so the
    // previous title's fan-out must not outlive it.
    const stream = installNdjsonStream(STREAM_PATH)
    stream.install()
    replyWith('get', DETAIL_URL, movieDetail())
    replyWith('get', SERIES_URL, seriesDetail())
    const { navigate } = renderDetail()

    await waitFor(() => expect(stream.calls()).toBe(1))
    navigate(`/media/${SERIES_ID}?type=serie`)

    await screen.findByRole('heading', { level: 1, name: 'Dizi' })
    expect(stream.signals[0].aborted).toBe(true)
    expect(stream.calls()).toBe(1)
  })
})

describe('MediaDetailPage primary action and details', () => {
  it('TestMediaDetailPageOffersTheDeepLinkedEpisode', async () => {
    const scrolled: Element[] = []
    const original = Element.prototype.scrollIntoView
    Element.prototype.scrollIntoView = function scrollIntoView(this: Element) {
      scrolled.push(this)
    }
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({ season_number: 1 }),
          makeSeason({ season_number: 2, episodes: [makeEpisode({ episode_number: 4, name: 'Dördüncü' })] }),
        ],
      }),
    )
    renderDetail(`/media/${SERIES_ID}?type=serie&season=2&ep=4`)

    expect(await screen.findByRole('button', { name: "S2 B4'ü izle" })).toBeInTheDocument()
    expect(scrolled.some((el) => el.textContent?.includes('Dördüncü'))).toBe(true)
    Element.prototype.scrollIntoView = original
  })

  it('TestMediaDetailPageSplitsALongSeasonIntoRanges', async () => {
    replyWith(
      'get',
      SERIES_URL,
      seriesDetail({
        seasons: [
          makeSeason({
            season_number: 1,
            episodes: Array.from({ length: 120 }, (_, i) => makeEpisode({ episode_number: i + 1, name: `Ad ${i + 1}` })),
          }),
        ],
      }),
    )
    renderDetail(`/media/${SERIES_ID}?type=serie&season=1&ep=77`)

    expect(await screen.findByText('Ad 77')).toBeInTheDocument()
    expect(screen.queryByText('Ad 1')).toBeNull()
    expect(screen.getAllByRole('button', { name: /— izle$/ })).toHaveLength(50)

    await userEvent.click(screen.getByRole('button', { name: '101–120' }))
    expect(screen.getByText('Ad 120')).toBeInTheDocument()
  })

  it('TestMediaDetailPageTranslatesTheStatusAndListsTheCrew', async () => {
    replyWith(
      'get',
      DETAIL_URL,
      movieDetail({
        status: 'Released',
        crew: [{ id: 5, name: 'David Fincher', profile: '', job: 'Director', department: 'Directing' }],
      }),
    )
    renderDetail()

    expect(await screen.findByText('Yayında')).toBeInTheDocument()
    expect(screen.queryByText('Released')).toBeNull()
    expect(screen.getByText('Yönetmen')).toBeInTheDocument()
    expect(screen.getByText('David Fincher')).toBeInTheDocument()
  })

  it('TestMediaDetailPageShowsSimilarTitlesAndAbortsThemOnLeave', async () => {
    replyWith('get', DETAIL_URL, movieDetail())
    replyWith('get', `${DETAIL_URL}/similar`, { items: [makeMediaItem({ title: 'Zodiac' })] })
    const { unmount } = renderDetail()

    expect(await screen.findByText('Zodiac')).toBeInTheDocument()
    unmount()
    const call = recordedCalls().find((c) => c.url === `${DETAIL_URL}/similar`)
    expect(call?.signal?.aborted).toBe(true)
  })

  it('TestMediaDetailPageStaysSilentWhenSimilarTitlesFail', async () => {
    replyWith('get', SERIES_URL, seriesDetail())
    replyWithError('get', `${SERIES_URL}/similar`)
    renderDetail(`/media/${SERIES_ID}?type=serie`)

    await screen.findByRole('heading', { level: 1, name: 'Dizi' })
    await waitFor(() => expect(callsTo(`${SERIES_URL}/similar`)).toHaveLength(1))
    expect(screen.queryByText('Benzer yapımlar')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('TestMediaDetailPageClosesTheCollectionMenuOnEscapeAndOutsideClick', async () => {
    replyWith('get', DETAIL_URL, movieDetail())
    renderDetail()

    const trigger = await screen.findByRole('button', { name: /Koleksiyon/ })
    await userEvent.click(trigger)
    expect(screen.getByRole('textbox', { name: 'Yeni koleksiyon adı' })).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('textbox', { name: 'Yeni koleksiyon adı' })).toBeNull()
    expect(trigger).toHaveFocus()

    await userEvent.click(trigger)
    await userEvent.click(screen.getByRole('heading', { level: 1, name: 'Yedi' }))
    expect(screen.queryByRole('textbox', { name: 'Yeni koleksiyon adı' })).toBeNull()
  })
})
