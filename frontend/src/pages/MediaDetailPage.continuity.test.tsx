import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import MediaDetailPage from './MediaDetailPage'
import { progressHref } from '../components/media/ContinueWatchingRow'
import { callsTo, deferredResponse, onRoute, replyWithError, replyWith, resetApiMock } from '../test/apiMock'
import { doneEvent, installNdjsonStream, readyEvent, sourceEvent } from '../test/ndjsonMock'
import { makeEpisode, makeMediaDetail, makeSeason, makeSource, makeSourcesOut } from '../test/factories'
import type { MediaDetail } from '../api/media'
import type { ProgressItem } from '../api/tracking'

/**
 * Playback-continuity tests for the detail page: the saved provider is reused
 * for episode hops and Continue Watching auto-resume, the episode list keeps
 * the sheet flow, and progress reports name the source they came from.
 *
 * The harness mirrors `MediaDetailPage.test.tsx` (api client, hls.js, AuthContext
 * mocked the same way). The ArtPlayer stand-in differs in one way: it stores the
 * event handlers the player registers, so a test can fire `ready` (the resume
 * seek) and `video:timeupdate` (the throttled progress report) by hand.
 */

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

type Handler = (arg?: unknown) => void

const playerMocks = vi.hoisted(() => ({
  hlsLoadSource: vi.fn(),
  artUrls: [] as string[],
  instances: [] as Array<{
    emit: (name: string) => void
    notice: { show: string }
    currentTime: number
    duration: number
    isDestroy: boolean
  }>,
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
    setting = { find: vi.fn(), add: vi.fn(), update: vi.fn(), remove: vi.fn() }
    handlers = new Map<string, Handler[]>()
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
      playerMocks.instances.push(this)
      if (option.type === 'm3u8' && option.customType?.m3u8) {
        void option.customType.m3u8(video, option.url, this)
      }
    }
    on(name: string, cb: Handler) {
      const list = this.handlers.get(name) ?? []
      list.push(cb)
      this.handlers.set(name, list)
      return this
    }
    once(name: string, cb: Handler) {
      return this.on(name, cb)
    }
    emit(name: string) {
      for (const cb of [...(this.handlers.get(name) ?? [])]) cb()
    }
    toggle = vi.fn()
    switchUrl = vi.fn().mockResolvedValue(undefined)
    destroy = () => {
      this.isDestroy = true
      this.emit('destroy')
    }
  }
  return { default: FakeArtplayer }
})

// The page needs a signed-in user for tracking and the stream token; the real
// context would fire getMe() on mount, so it is replaced. The holder is
// mutable because `vi.mock` factories are fixed for the whole file.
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

const MOVIE_ID = 'tmdb:movie:7'
const SERIES_ID = 'tmdb:serie:8'
const DETAIL_URL = `/media/media/${MOVIE_ID}`
const SERIES_URL = `/media/media/${SERIES_ID}`
const MOVIE_STREAM_PATH = `/api/media/media/${MOVIE_ID}/sources/stream`
const SERIES_STREAM_PATH = `/api/media/media/${SERIES_ID}/sources/stream`
/** The targeted, single-provider `getSources` endpoint (axios, not the stream). */
const TARGETED_MOVIE = `/media/media/${MOVIE_ID}/sources`
const TARGETED_SERIES = `/media/media/${SERIES_ID}/sources`
const STATUS_URL = `/user/media/${encodeURIComponent(MOVIE_ID)}/status`
const SERIES_STATUS_URL = `/user/media/${encodeURIComponent(SERIES_ID)}/status`

type InitialEntry = string | { pathname: string; search?: string; state?: unknown }

/** The router's query string, for the assertions about the address. */
function Address() {
  return <div data-testid="address">{useLocation().search}</div>
}

function renderDetail(initial: InitialEntry) {
  return render(
    <MemoryRouter initialEntries={[initial]}>
      <Routes>
        <Route path="/media/:mediaId" element={<MediaDetailPage />} />
      </Routes>
      <Address />
    </MemoryRouter>,
  )
}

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
      makeSeason({
        season_number: 1,
        episodes: [
          makeEpisode({ episode_number: 1, name: 'Birinci Bölüm' }),
          makeEpisode({ episode_number: 2, name: 'İkinci Bölüm' }),
        ],
      }),
    ],
    ...overrides,
  })
}

const DAY_MS = 86_400_000
/** An ISO timestamp `days` before the real now, as the backend would send it. */
const daysAgo = (days: number): string => new Date(Date.now() - days * DAY_MS).toISOString()

function movieProgress(overrides: Partial<ProgressItem> = {}): ProgressItem {
  return {
    media_id: MOVIE_ID,
    media_type: 'movie',
    season: 0,
    episode: 0,
    position_seconds: 620,
    duration_seconds: 2400,
    progress_percent: 26,
    completed: false,
    title: 'Yedi',
    poster: '',
    backdrop: '',
    updated_at: daysAgo(1),
    ...overrides,
  } satisfies ProgressItem
}

/** A tracking status whose progress rows reuse provider `alpha`. */
function statusWith(progress: ProgressItem[], latest: ProgressItem | null = null) {
  return {
    media_id: MOVIE_ID,
    in_watchlist: false,
    is_watched: false,
    collection_ids: [],
    progress,
    latest_progress: latest ?? progress[0] ?? null,
  }
}

const SAVED_SOURCE = makeSource({
  id: 'alpha:1080p:abc123',
  provider: 'alpha',
  display: 'Alpha',
  quality: '1080p',
  lang: '',
  format: 'mp4',
})

/** Answers the targeted endpoint with `alpha` rows for whichever episode asked. */
function stubTargetedSeries() {
  onRoute('get', TARGETED_SERIES, (call) => ({
    data: makeSourcesOut({
      sources: [
        makeSource({
          id: `alpha:1080p:e${String(call.params?.episode ?? 1)}`,
          provider: 'alpha',
          display: 'Alpha',
          quality: '1080p',
        }),
      ],
    }),
  }))
}

/** The `<video>` element of the player currently in the document, if any. */
function currentVideo(): HTMLVideoElement | null {
  return document.querySelector('video')
}

async function findVideo(): Promise<HTMLVideoElement> {
  return waitFor(() => {
    const video = currentVideo()
    if (!video) throw new Error('no player rendered')
    return video
  })
}

/** The `src` params of the playing stream, as the player URL carries them. */
function videoParams(video: HTMLVideoElement): URLSearchParams {
  return new URL(video.getAttribute('src') ?? '', window.location.origin).searchParams
}

const ORIGINAL_MEDIA_SOURCE = Object.getOwnPropertyDescriptor(window, 'MediaSource')

beforeEach(() => {
  session.user = SIGNED_IN_USER
  resetApiMock()
  playerMocks.hlsLoadSource.mockReset()
  playerMocks.artUrls = []
  playerMocks.instances = []
  Object.defineProperty(window, 'MediaSource', {
    value: class {
      static isTypeSupported() {
        return true
      }
    },
    configurable: true,
    writable: true,
  })
  replyWith('get', '/auth/stream-token', { token: 'stream-token-abc' })
  replyWith('put', '/user/progress', {})
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
  session.user = SIGNED_IN_USER
  if (ORIGINAL_MEDIA_SOURCE) Object.defineProperty(window, 'MediaSource', ORIGINAL_MEDIA_SOURCE)
  else delete (window as { MediaSource?: unknown }).MediaSource
})

describe('MediaDetailPage continuity: episode hops reuse the playing provider', () => {
  async function playFirstEpisode() {
    const stream = installNdjsonStream(SERIES_STREAM_PATH)
    stream.install()
    replyWith('get', SERIES_URL, seriesDetail())
    renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)

    await screen.findByText('Birinci Bölüm')
    await userEvent.click(screen.getByRole('button', { name: 'S1 B1: Birinci Bölüm — izle' }))
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'alpha', display: 'Alpha' }]))
    stream.push(sourceEvent({ id: 'alpha:1080p:e1', provider: 'alpha', display: 'Alpha', format: 'hls' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await userEvent.click(await screen.findByRole('button', { name: /Alpha · 1080p kaynağını oynat/ }))

    await findVideo()
    return stream
  }

  it('TestMediaDetailPageNextAndPreviousSwitchToTheSameProviderWithoutTheSheet', async () => {
    const stream = await playFirstEpisode()
    stubTargetedSeries()

    await userEvent.click(screen.getByRole('button', { name: 'Sonraki bölüm' }))

    const video = await waitFor(() => {
      const element = currentVideo()
      if (!element) throw new Error('no player rendered')
      const params = videoParams(element)
      if (params.get('episode') !== '2') throw new Error('still on episode 1')
      return element
    })
    // Straight to episode 2 on the same provider: no sheet, no new fan-out.
    expect(screen.queryByRole('dialog', { name: 'Kaynaklar' })).toBeNull()
    expect(stream.calls()).toBe(1)
    expect(callsTo(TARGETED_SERIES)).toHaveLength(1)
    expect(callsTo(TARGETED_SERIES)[0].params).toMatchObject({
      type: 'serie',
      season: 1,
      episode: 2,
      provider: 'alpha',
    })
    expect(videoParams(video).get('src')).toBe('alpha:1080p:e2')

    // And back: the Previous button targets the same provider for episode 1.
    await userEvent.click(screen.getByRole('button', { name: 'Önceki bölüm' }))
    const back = await waitFor(() => {
      const element = currentVideo()
      if (!element) throw new Error('no player rendered')
      if (videoParams(element).get('episode') !== '1') throw new Error('still on episode 2')
      return element
    })
    expect(screen.queryByRole('dialog', { name: 'Kaynaklar' })).toBeNull()
    expect(callsTo(TARGETED_SERIES)).toHaveLength(2)
    expect(callsTo(TARGETED_SERIES)[1].params).toMatchObject({ season: 1, episode: 1, provider: 'alpha' })
    expect(videoParams(back).get('src')).toBe('alpha:1080p:e1')
  })

  it('TestMediaDetailPageFallsBackToTheSheetWhenTheTargetedAnswerIsEmpty', async () => {
    const stream = await playFirstEpisode()
    replyWith('get', TARGETED_SERIES, makeSourcesOut({ sources: [], count: 0 }))

    await userEvent.click(screen.getByRole('button', { name: 'Sonraki bölüm' }))

    expect(await screen.findByRole('dialog', { name: 'Kaynaklar' })).toBeInTheDocument()
    // The fallback is the ordinary flow: a fresh fan-out for the new episode.
    await waitFor(() => expect(stream.calls()).toBe(2))
    expect(stream.url.searchParams.get('season')).toBe('1')
    expect(stream.url.searchParams.get('episode')).toBe('2')
  })

  it('TestMediaDetailPageFallsBackToTheSheetWhenTheTargetedFetchFails', async () => {
    const stream = await playFirstEpisode()
    replyWithError('get', TARGETED_SERIES, 'provider down')

    await userEvent.click(screen.getByRole('button', { name: 'Sonraki bölüm' }))

    expect(await screen.findByRole('dialog', { name: 'Kaynaklar' })).toBeInTheDocument()
    await waitFor(() => expect(stream.calls()).toBe(2))
    expect(stream.url.searchParams.get('episode')).toBe('2')
  })
})

describe('MediaDetailPage continuity: Continue Watching auto-resume', () => {
  function stubFreshMovieProgress() {
    replyWith('get', DETAIL_URL, movieDetail())
    replyWith(
      'get',
      STATUS_URL,
      statusWith([
        movieProgress({
          source_provider: 'alpha',
          source_quality: '1080p',
          source_lang: '',
          source_updated_at: daysAgo(1),
        }),
      ]),
    )
    replyWith('get', TARGETED_MOVIE, makeSourcesOut({ sources: [SAVED_SOURCE] }))
  }

  /** Waits for the auto-resumed player and returns its ArtPlayer instance. */
  async function awaitAutoResume() {
    const video = await findVideo()
    // The provider refresh is targeted: one getSources call, provider named.
    await waitFor(() => expect(callsTo(TARGETED_MOVIE)).toHaveLength(1))
    expect(callsTo(TARGETED_MOVIE)[0].params).toMatchObject({ type: 'movie', provider: 'alpha' })
    // The player opened directly: no source sheet ever appeared.
    expect(screen.queryByRole('dialog', { name: 'Kaynaklar' })).toBeNull()
    const instance = playerMocks.instances[playerMocks.instances.length - 1]
    expect(instance).toBeDefined()
    return { video, instance }
  }

  it('TestMediaDetailPageAutoResumeRefreshesTheSavedSourceAndStartsAtTheSavedPosition', async () => {
    stubFreshMovieProgress()
    const stream = installNdjsonStream(MOVIE_STREAM_PATH)
    stream.install()
    // A Continue Watching card navigates with router state.
    renderDetail({ pathname: `/media/${MOVIE_ID}`, search: '?type=movie', state: { autoResume: true } })

    const { video, instance } = await awaitAutoResume()
    expect(videoParams(video).get('src')).toBe(SAVED_SOURCE.id)
    // The general fan-out never started: the targeted refresh replaced it.
    expect(stream.calls()).toBe(0)

    // The player is told to resume where the viewer left off (620s = 10:20).
    instance.emit('ready')
    expect(instance.currentTime).toBe(620)
    expect(instance.notice.show).toContain('Kaldığın yerden devam')
  })

  it('TestMediaDetailPageAutoResumeAlsoStartsFromTheResumeQueryString', async () => {
    stubFreshMovieProgress()
    renderDetail(`/media/${MOVIE_ID}?type=movie&resume=1`)

    const { video } = await awaitAutoResume()
    expect(videoParams(video).get('src')).toBe(SAVED_SOURCE.id)
  })

  it('TestMediaDetailPageClosingTheAutoResumedPlayerDoesNotRetriggerAutoResume', async () => {
    stubFreshMovieProgress()
    renderDetail({ pathname: `/media/${MOVIE_ID}`, search: '?type=movie', state: { autoResume: true } })

    await awaitAutoResume()
    await userEvent.click(screen.getByRole('button', { name: 'Oynatıcıyı kapat' }))

    // Back on the detail stage, and the resume must not fire again.
    expect(await screen.findByRole('button', { name: 'Devam et (10:20)' })).toBeInTheDocument()
    expect(currentVideo()).toBeNull()
    expect(callsTo(TARGETED_MOVIE)).toHaveLength(1)
    expect(screen.queryByRole('dialog', { name: 'Kaynaklar' })).toBeNull()
  })

  it('TestMediaDetailPageAutoResumeFallsBackWhenTheSavedSourceIsExpired', async () => {
    replyWith('get', DETAIL_URL, movieDetail())
    replyWith(
      'get',
      STATUS_URL,
      statusWith([
        movieProgress({
          source_provider: 'alpha',
          updated_at: daysAgo(30),
          source_updated_at: daysAgo(30),
        }),
      ]),
    )
    const stream = installNdjsonStream(MOVIE_STREAM_PATH)
    stream.install()
    renderDetail({ pathname: `/media/${MOVIE_ID}`, search: '?type=movie', state: { autoResume: true } })

    // No player and no targeted refresh: a 30-day-old choice is not trusted.
    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(currentVideo()).toBeNull()
    expect(callsTo(TARGETED_MOVIE)).toHaveLength(0)
    // The movie still gets its ordinary fan-out so the sheet has rows.
    await waitFor(() => expect(stream.calls()).toBe(1))

    // The sheet opens the way it always did: through the primary button.
    await userEvent.click(await screen.findByRole('button', { name: 'Devam et (10:20)' }))
    expect(await screen.findByRole('dialog', { name: 'Kaynaklar' })).toBeInTheDocument()
  })

  it('TestMediaDetailPageAutoResumeFallsBackWithoutASavedProvider', async () => {
    // Progress written before the provider was recorded has nothing to target.
    replyWith('get', DETAIL_URL, movieDetail())
    replyWith('get', STATUS_URL, statusWith([movieProgress()]))
    const stream = installNdjsonStream(MOVIE_STREAM_PATH)
    stream.install()
    renderDetail({ pathname: `/media/${MOVIE_ID}`, search: '?type=movie', state: { autoResume: true } })

    await screen.findByRole('heading', { level: 1, name: 'Yedi' })
    expect(currentVideo()).toBeNull()
    expect(callsTo(TARGETED_MOVIE)).toHaveLength(0)
    await waitFor(() => expect(stream.calls()).toBe(1))

    await userEvent.click(await screen.findByRole('button', { name: 'Devam et (10:20)' }))
    expect(await screen.findByRole('dialog', { name: 'Kaynaklar' })).toBeInTheDocument()
  })
})

describe('MediaDetailPage continuity: the primary CTA and progress reporting', () => {
  it('TestMediaDetailPagePrimaryCtaResumesFromTheSavedProvider', async () => {
    replyWith('get', DETAIL_URL, movieDetail())
    replyWith(
      'get',
      STATUS_URL,
      statusWith([
        movieProgress({
          source_provider: 'alpha',
          source_quality: '1080p',
          source_lang: '',
          source_updated_at: daysAgo(2),
        }),
      ]),
    )
    replyWith('get', TARGETED_MOVIE, makeSourcesOut({ sources: [SAVED_SOURCE] }))
    const stream = installNdjsonStream(MOVIE_STREAM_PATH)
    stream.install()
    // A plain visit (no autoResume state, no ?resume=1): the fan-out starts on
    // mount, and the CTA is what carries the continuity.
    renderDetail(`/media/${MOVIE_ID}?type=movie`)

    await userEvent.click(await screen.findByRole('button', { name: 'Devam et (10:20)' }))

    const video = await findVideo()
    expect(videoParams(video).get('src')).toBe(SAVED_SOURCE.id)
    expect(screen.queryByRole('dialog', { name: 'Kaynaklar' })).toBeNull()
    await waitFor(() => expect(callsTo(TARGETED_MOVIE)).toHaveLength(1))
    expect(callsTo(TARGETED_MOVIE)[0].params).toMatchObject({ type: 'movie', provider: 'alpha' })

    const instance = playerMocks.instances[playerMocks.instances.length - 1]
    instance.emit('ready')
    expect(instance.currentTime).toBe(620)
    expect(instance.notice.show).toContain('Kaldığın yerden devam')
  })

  it('TestMediaDetailPageProgressReportCarriesTheSourceFields', async () => {
    replyWith('get', DETAIL_URL, movieDetail())
    replyWith(
      'get',
      STATUS_URL,
      statusWith([
        movieProgress({
          source_provider: 'alpha',
          source_quality: '1080p',
          source_lang: '',
          source_updated_at: daysAgo(1),
        }),
      ]),
    )
    replyWith('get', TARGETED_MOVIE, makeSourcesOut({ sources: [SAVED_SOURCE] }))
    const stream = installNdjsonStream(MOVIE_STREAM_PATH)
    stream.install()
    renderDetail(`/media/${MOVIE_ID}?type=movie`)

    await userEvent.click(await screen.findByRole('button', { name: 'Devam et (10:20)' }))
    await findVideo()

    // Simulate the throttled heartbeat the player sends while playing.
    const instance = playerMocks.instances[playerMocks.instances.length - 1]
    instance.currentTime = 900
    instance.duration = 2400
    instance.emit('video:timeupdate')

    await waitFor(() => expect(callsTo('/user/progress')).toHaveLength(1))
    expect(callsTo('/user/progress')[0].method).toBe('put')
    expect(callsTo('/user/progress')[0].body).toMatchObject({
      media_id: MOVIE_ID,
      media_type: 'movie',
      season: 0,
      episode: 0,
      position_seconds: 900,
      duration_seconds: 2400,
      source_provider: 'alpha',
      source_quality: '1080p',
      source_lang: '',
    })
  })

  it('TestMediaDetailPageEndedReportCarriesTheSourceFields', async () => {
    replyWith('get', SERIES_URL, seriesDetail())
    replyWith('get', SERIES_STATUS_URL, {
      media_id: SERIES_ID,
      in_watchlist: false,
      is_watched: false,
      collection_ids: [],
      progress: [],
      latest_progress: null,
    })
    const stream = installNdjsonStream(SERIES_STREAM_PATH)
    stream.install()
    stubTargetedSeries()
    renderDetail(`/media/${SERIES_ID}?type=serie&season=1`)

    // An episode hop from the Theatre bar is enough to reach a played episode
    // whose provider was chosen by the targeted refresh.
    await screen.findByText('Birinci Bölüm')
    await userEvent.click(screen.getByRole('button', { name: 'S1 B1: Birinci Bölüm — izle' }))
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'alpha', display: 'Alpha' }]))
    stream.push(sourceEvent({ id: 'alpha:1080p:e1', provider: 'alpha', display: 'Alpha', format: 'hls', quality: '1080p' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await userEvent.click(await screen.findByRole('button', { name: /Alpha · 1080p kaynağını oynat/ }))
    await findVideo()

    const instance = playerMocks.instances[playerMocks.instances.length - 1]
    instance.currentTime = 2400
    instance.duration = 2400
    instance.emit('video:ended')

    // The ended event reports twice by design: the forced heartbeat (still at
    // 2400s) and the completed save (position pinned to 1s, `completed: true`).
    await waitFor(() => expect(callsTo('/user/progress')).toHaveLength(2))
    expect(callsTo('/user/progress')[1].body).toMatchObject({
      media_id: SERIES_ID,
      media_type: 'serie',
      season: 1,
      episode: 1,
      completed: true,
      source_provider: 'alpha',
      source_quality: '1080p',
      source_lang: '',
    })
  })
})

describe('MediaDetailPage opening season', () => {
  const season = (number: number) =>
    makeSeason({ season_number: number, episodes: [1, 2, 3].map((n) => makeEpisode({ episode_number: n, name: `S${number}E${n}` })) })

  const threeSeasons = () => seriesDetail({ seasons: [season(0), season(1), season(2)] })

  const halfWatched = (s: number, e: number) =>
    statusWith([movieProgress({ media_id: SERIES_ID, media_type: 'serie', season: s, episode: e })])

  const chip = (name: string) => screen.getByRole('button', { name })
  const expectOpen = (name: string) => waitFor(() => expect(chip(name)).toHaveAttribute('aria-pressed', 'true'))

  async function renderSeries(query = '', status: unknown = halfWatched(2, 3)) {
    replyWith('get', SERIES_URL, threeSeasons())
    replyWith('get', SERIES_STATUS_URL, status)
    renderDetail(`/media/${SERIES_ID}?type=serie${query}`)
    await screen.findByRole('button', { name: 'Sezon 2' })
  }

  it('opens the season the button resumes', async () => {
    await renderSeries()
    await expectOpen('Sezon 2')
  })

  it('opens the season of the next episode', async () => {
    await renderSeries('', { ...statusWith([]), next_up: { season: 2, episode: 1, reason: 'next' } })
    await expectOpen('Sezon 2')
  })

  it('opens the season of an episode that has not aired yet', async () => {
    await renderSeries('', { ...statusWith([]), next_up: { season: 2, episode: 4, reason: 'upcoming' } })
    await expectOpen('Sezon 2')
  })

  it('opens the specials when they are what is being resumed', async () => {
    await renderSeries('', halfWatched(0, 2))
    await expectOpen('Özel bölümler')
  })

  it('opens the first real season, not the specials, for a new viewer', async () => {
    await renderSeries('', statusWith([]))
    await expectOpen('Sezon 1')
  })

  it('falls back to the first real season when the watched one no longer exists', async () => {
    await renderSeries('', halfWatched(7, 1))
    await expectOpen('Sezon 1')
  })

  it('keeps the season the address names', async () => {
    await renderSeries('&season=1')
    await screen.findByRole('button', { name: /devam/i })
    await expectOpen('Sezon 1')
  })

  it('keeps season 0 when the address names it', async () => {
    await renderSeries('&season=0')
    await screen.findByRole('button', { name: /devam/i })
    await expectOpen('Özel bölümler')
  })

  it('ignores a season in the address that does not exist', async () => {
    await renderSeries('&season=9')
    await expectOpen('Sezon 2')
  })

  it('does not switch away from a season chosen while watch data was loading', async () => {
    const pending = deferredResponse()
    replyWith('get', SERIES_URL, threeSeasons())
    onRoute('get', SERIES_STATUS_URL, () => pending.promise)
    renderDetail(`/media/${SERIES_ID}?type=serie`)
    await userEvent.click(await screen.findByRole('button', { name: 'Sezon 1' }))

    pending.resolve({ data: halfWatched(2, 3) })

    await screen.findByRole('button', { name: /devam/i })
    await expectOpen('Sezon 1')
  })

  /** Picks the listed provider in the open sources sheet, for the episode it was asked for. */
  async function chooseSource(stream: ReturnType<typeof installNdjsonStream>) {
    await waitFor(() => expect(stream.calls()).toBe(1))
    stream.push(readyEvent([{ key: 'alpha', display: 'Alpha' }]))
    stream.push(sourceEvent({ id: 'alpha:1080p:x', provider: 'alpha', display: 'Alpha', format: 'hls' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await userEvent.click(await screen.findByRole('button', { name: /Alpha · 1080p kaynağını oynat/ }))
  }

  const address = () => new URLSearchParams(screen.getByTestId('address').textContent ?? '')

  it('the resume button asks for season 2 and leaves the list there', async () => {
    const stream = installNdjsonStream(SERIES_STREAM_PATH)
    stream.install()
    await renderSeries()
    await userEvent.click(await screen.findByRole('button', { name: /^Devam et.*S2 B3/ }))

    await waitFor(() => expect(stream.calls()).toBe(1))
    expect(stream.url.searchParams.get('season')).toBe('2')
    expect(stream.url.searchParams.get('episode')).toBe('3')
    await expectOpen('Sezon 2')
  })

  it('a season 2 row plays, saves and resumes season 2, and the address follows the player', async () => {
    const stream = installNdjsonStream(SERIES_STREAM_PATH)
    stream.install()
    await renderSeries('&season=2&ep=1&resume=1', statusWith([]))
    await userEvent.click(await screen.findByRole('button', { name: 'S2 B2: S2E2 — izle' }))
    await chooseSource(stream)

    const video = await findVideo()
    expect(videoParams(video).get('season')).toBe('2')
    expect(videoParams(video).get('episode')).toBe('2')
    await waitFor(() => expect(address().get('ep')).toBe('2'))
    expect(address().get('season')).toBe('2')
    expect(address().get('type')).toBe('serie')
    expect(address().has('resume')).toBe(false)

    const player = playerMocks.instances[playerMocks.instances.length - 1]
    player.currentTime = 100
    act(() => player.emit('video:timeupdate'))
    await waitFor(() => expect(callsTo('/user/progress').length).toBeGreaterThan(0))
    expect(callsTo('/user/progress')[0].body).toMatchObject({ season: 2, episode: 2 })
  })

  it('a reload on the written address returns to that episode', async () => {
    await renderSeries('&season=2&ep=2', statusWith([]))
    await expectOpen('Sezon 2')
    expect(screen.getByRole('button', { name: /^S2 B2[^ :]* izle$/ })).toBeInTheDocument()
  })

  it('a Continue watching link to a special keeps season 0', async () => {
    const special = movieProgress({ media_id: SERIES_ID, media_type: 'serie', season: 0, episode: 2 })
    expect(progressHref(special)).toBe(`/media/${SERIES_ID}?type=serie&season=0&ep=2`)

    replyWith('get', SERIES_URL, threeSeasons())
    replyWith('get', SERIES_STATUS_URL, halfWatched(0, 2))
    renderDetail(progressHref(special))
    await screen.findByRole('button', { name: 'Sezon 2' })
    await expectOpen('Özel bölümler')
  })

  it('a film link still carries no episode', () => {
    expect(progressHref(movieProgress())).toBe(`/media/${MOVIE_ID}?type=movie`)
  })
})
