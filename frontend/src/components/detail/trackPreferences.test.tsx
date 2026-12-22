import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import type { MediaType, StreamSource, SubtitleTrack } from '../../api/media'
import type { TrackChoice } from '../../api/preferences'
import { callsTo, deferredResponse, onRoute, replyWith, replyWithError, resetApiMock } from '../../test/apiMock'
import { makeEpisode, makeMediaDetail, makeSeason } from '../../test/factories'
import type { VideoPlayerProps } from '../media/VideoPlayer'
import MediaDetailView from './MediaDetailView'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})
vi.mock('../../auth/AuthContext', () => ({ useAuth: () => ({ user: { id: 1, username: 'tester' } }) }))

/** Every render of the player, so that a list shown for a single frame is seen too. */
const renders = vi.hoisted(() => [] as unknown[])
vi.mock('../media/VideoPlayer', () => ({
  default: (props: VideoPlayerProps) => {
    renders.push(props)
    return null
  },
}))
const player = () => renders[renders.length - 1] as VideoPlayerProps

const ID = 'tmdb:serie:8'
const SUBTITLES_URL = `/media/media/${ID}/subtitles`
const CHOICE_URL = `/user/track-choice/${ID}`
const PICK: TrackChoice = { audio: { lang: 'en', name: 'English' } }

const source = (id: string): StreamSource => ({
  id, provider: 'provider-a', display: '', quality: '1080p', format: 'hls', lang: 'TR Dublaj',
  info: { id, directPlayable: false, videoCodec: 'hevc' },
})
const subtitle = (id: string): SubtitleTrack => ({
  id, lang: 'tur', srclang: 'tr', release: id, label: id, source: 'addon-1', url: `/${id}`,
})

function open(type: MediaType = 'serie') {
  const detail = makeMediaDetail({
    id: ID,
    type,
    seasons: [makeSeason({ season_number: 1, episodes: [1, 2].map((n) => makeEpisode({ episode_number: n })) })],
  })
  return render(
    <MemoryRouter initialEntries={[{ pathname: '/', state: { autoResume: true } }]}>
      <MediaDetailView data={detail} type={type} wantedSeason={1} wantedEpisode={1} />
    </MemoryRouter>,
  )
}

beforeEach(() => {
  resetApiMock()
  renders.length = 0
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  replyWith('get', `/user/media/${encodeURIComponent(ID)}/status`, {
    media_id: ID,
    in_watchlist: false,
    is_watched: false,
    collection_ids: [],
    watched_episodes: [],
    next_up: null,
    progress: [1, 2].map((episode) => ({
      media_id: ID, media_type: 'serie', season: 1, episode, position_seconds: 100, duration_seconds: 1000,
      progress_percent: 10, completed: false, title: '', poster: '', backdrop: '',
      updated_at: new Date().toISOString(), source_provider: 'provider-a', source_updated_at: new Date().toISOString(),
    })),
    latest_progress: null,
  })
  replyWith('get', '/user/lists', { lists: [] })
  onRoute('get', `/media/media/${ID}/sources`, (call) => ({
    data: { sources: [source(`e${call.params?.episode as number}`)], count: 1 },
  }))
  onRoute('get', SUBTITLES_URL, (call) => ({ data: { subtitles: [subtitle(`for-${call.params?.episode as number}`)] } }))
  replyWith('get', '/user/preferences', {
    ui_language: null,
    remember_tracks: true,
    playback: { movie: { audio: ['de', ''], subtitle: ['', ''] }, series: { audio: ['tr', 'en'], subtitle: ['tr', ''] } },
  })
  replyWith('get', CHOICE_URL, { choice: null })
  replyWith('put', CHOICE_URL, { choice: null })
})
afterEach(() => vi.restoreAllMocks())

describe('track preferences on the title page', () => {
  it('tells the player about the group, the source and the episode', async () => {
    open()
    await waitFor(() => expect(renders.length > 0 && player().tracks?.ready).toBe(true))
    expect(player().tracks).toMatchObject({
      defaults: { audio: ['tr', 'en'] },
      choice: {},
      playing: { name: '1080p hevc', audioLang: 'tr', season: 1, episode: 1 },
    })
    expect(callsTo('/user/preferences')).toHaveLength(1)
  })

  it('never hands the subtitles of one episode to the next', async () => {
    open()
    await waitFor(() => expect(renders.length > 0 && player().subtitlesSettled).toBe(true))
    expect(player().subtitles?.map((entry) => entry.id)).toEqual(['for-1'])

    const next = deferredResponse()
    onRoute('get', SUBTITLES_URL, () => next.promise)
    await act(async () => player().onNext?.())
    await waitFor(() => expect(player().tracks?.playing.episode).toBe(2))
    const second = (renders as VideoPlayerProps[]).filter((props) => props.tracks?.playing.episode === 2)
    expect(second.every((props) => props.subtitles?.length === 0 && props.subtitlesSettled === false)).toBe(true)

    await act(async () => next.resolve({ data: { subtitles: [subtitle('for-2')] } }))
    expect(player().subtitles?.map((entry) => entry.id)).toEqual(['for-2'])
    expect(player().subtitlesSettled).toBe(true)
  })

  it('counts a failed subtitle request as settled', async () => {
    replyWithError('get', SUBTITLES_URL)
    open()
    await waitFor(() => expect(renders.length > 0 && player().subtitlesSettled).toBe(true))
    expect(player().subtitles).toEqual([])
  })

  it('plays before the preferences are there, and opens the next episode with a pick that is still being saved', async () => {
    const preferences = deferredResponse()
    onRoute('get', '/user/preferences', () => preferences.promise)
    onRoute('put', CHOICE_URL, () => deferredResponse().promise)
    open()
    await waitFor(() => expect(renders.length).toBeGreaterThan(0))
    expect(player().tracks?.ready).toBe(false)
    act(() => player().tracks?.onPick(PICK))
    await act(async () =>
      preferences.resolve({
        data: { ui_language: null, remember_tracks: true, playback: { movie: {}, series: { audio: ['tr', ''], subtitle: ['', ''] } } },
      }),
    )
    await act(async () => player().onNext?.())
    await waitFor(() => expect(player().tracks?.playing.episode).toBe(2))
    expect(player().tracks?.choice).toEqual(PICK)
    expect(callsTo(CHOICE_URL).filter((call) => call.method === 'put')).toHaveLength(1)
  })
})
