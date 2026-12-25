import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { MediaType } from '../../api/media'
import type { MediaTrackingStatus, ProgressItem, WatchedRequest, WatchedResult } from '../../api/tracking'
import { callsTo, deferredResponse, onRoute, replyWith, resetApiMock } from '../../test/apiMock'
import { makeEpisode, makeMediaDetail, makeSeason } from '../../test/factories'
import EpisodeBrowser from './EpisodeBrowser'
import LibraryActions from './LibraryActions'
import StatusToast from './StatusToast'
import { useTitleLibrary } from './useTitleLibrary'
import { airedEpisodes, applyWatch, expandScope, restoreKeys, watchedKeySet } from './watchedState'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const ID = 'tmdb:serie:63639'
const STATUS_URL = `/user/media/${encodeURIComponent(ID)}/status`
const WATCHED_URL = `/user/media/${encodeURIComponent(ID)}/watched`
const FAIL = 'İzlendi durumu güncellenemedi. Tekrar dene.'

const detail = makeMediaDetail({
  id: ID,
  type: 'serie',
  seasons: [
    makeSeason({
      season_number: 1,
      episodes: [
        makeEpisode({ episode_number: 1, name: 'Bir' }),
        makeEpisode({ episode_number: 2, name: 'İki' }),
        makeEpisode({ episode_number: 3, name: 'Üç' }),
        makeEpisode({ episode_number: 4, name: 'Dört', air_date: '2999-01-01' }),
      ],
    }),
    makeSeason({ season_number: 2, episodes: [makeEpisode({ episode_number: 1, name: 'Yeni' })] }),
  ],
})

const watchedAt = '2026-01-01T00:00:00Z'
const ep = (episode: number, season = 1) => ({ season, episode, watched_at: watchedAt })

function status(patch: Partial<MediaTrackingStatus> = {}) {
  return {
    media_id: ID,
    in_watchlist: false,
    is_watched: false,
    collection_ids: [],
    progress: [],
    latest_progress: null,
    watched_episodes: [ep(1)],
    next_up: { season: 1, episode: 2, reason: 'next' },
    ...patch,
  }
}

function Harness({
  type = 'serie',
  selectedSeason = 0,
  batch,
  media = detail,
}: {
  type?: MediaType
  selectedSeason?: number
  /** Marks fired in the same tick, the way two quick gestures would. */
  batch?: WatchedRequest[]
  media?: typeof detail
}) {
  const library = useTitleLibrary(media, type, true)
  return (
    <>
      {batch && (
        <button type="button" onClick={() => batch.forEach((request) => void library.markWatched(request))}>
          toplu
        </button>
      )}
      <LibraryActions library={library} />
      <EpisodeBrowser
        seasons={media.seasons ?? []}
        selectedSeason={selectedSeason}
        onSelectSeason={() => undefined}
        progressMap={library.progressMap}
        watchedKeys={library.watchedKeys}
        onMark={library.trackingLoaded ? (request) => void library.markWatched(request) : undefined}
        onOpen={opened}
      />
      <p data-testid="next-up">{JSON.stringify(library.nextUp)}</p>
      <StatusToast message={library.status} onClear={() => library.setStatus('')} />
    </>
  )
}

const opened = vi.fn()

async function setup(opts: { status?: Partial<MediaTrackingStatus>; type?: MediaType } = {}) {
  replyWith('get', STATUS_URL, status(opts.status))
  replyWith('get', '/user/lists', { lists: [] })
  const user = userEvent.setup()
  render(<Harness type={opts.type} />)
  await screen.findByRole('button', { name: 'S1 B1: Bir — izlendi' })
  return user
}

const CODE: Record<string, number> = { Bir: 1, İki: 2, Üç: 3, Dört: 4 }
const toggle = (name: string) => screen.getByRole('button', { name: `S1 B${CODE[name]}: ${name} — izlendi` })

/** The POST is held open so the optimistic state can be looked at. */
function holdPost() {
  const deferred = deferredResponse()
  onRoute('post', WATCHED_URL, () => deferred.promise)
  return deferred
}

beforeEach(() => {
  resetApiMock()
  opened.mockReset()
})
afterEach(() => resetApiMock())

describe('EpisodeRow watched toggle', () => {
  it('TestEpisodeRowShowsWatchedFromTheWatchedListNotOnlyProgress', async () => {
    await setup()
    expect(toggle('Bir')).toHaveAttribute('aria-pressed', 'true')
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'false')
    // The strip's label plus the one watched row.
    expect(screen.getAllByText('İzlendi')).toHaveLength(2)
  })

  it('TestEpisodeRowKeepsTheCheckOffUnairedEpisodes', async () => {
    await setup()
    expect(screen.queryByRole('button', { name: 'S1 B4: Dört — izlendi' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'S1 B4: Dört — izle' })).toBeInTheDocument()
  })

  it('TestEpisodeRowStillPlaysFromTheOverlayButton', async () => {
    const user = await setup()
    await user.click(screen.getByRole('button', { name: 'S1 B2: İki — izle' }))
    expect(opened).toHaveBeenCalledWith(1, 2)
    expect(callsTo(WATCHED_URL)).toHaveLength(0)
  })

  it('TestEpisodeRowMarksOptimisticallyThenAdoptsTheServerAnswer', async () => {
    const user = await setup()
    const post = holdPost()

    await user.click(toggle('İki'))
    // Before the server has answered.
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true')
    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'mark', scope: 'episode', season: 1, episode: 2 })

    const answer: WatchedResult = {
      watched_episodes: [ep(1), ep(2)],
      next_up: { season: 1, episode: 3, reason: 'next' },
    }
    await act(async () => post.resolve({ data: answer }))
    await waitFor(() => expect(screen.getByTestId('next-up')).toHaveTextContent('"episode":3'))
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('status')).toHaveTextContent('Bölüm izlendi olarak işaretlendi.')
  })

  it('TestEpisodeRowRollsBackAndSaysSoWhenTheServerRefuses', async () => {
    const user = await setup()
    const post = holdPost()

    await user.click(toggle('İki'))
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true')

    await act(async () => post.reject(new Error('502')))
    await waitFor(() => expect(toggle('İki')).toHaveAttribute('aria-pressed', 'false'))
    expect(screen.getByRole('status')).toHaveTextContent(FAIL)
    // Untouched episodes keep their state; the verdict is the one from before.
    expect(toggle('Bir')).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByTestId('next-up')).toHaveTextContent('"episode":2')
  })

  it('TestEpisodeRowUnmarksAWatchedEpisode', async () => {
    const user = await setup()
    const post = holdPost()
    await user.click(toggle('Bir'))
    expect(toggle('Bir')).toHaveAttribute('aria-pressed', 'false')
    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'unmark', scope: 'episode', season: 1, episode: 1 })
    await act(async () => post.resolve({ data: { watched_episodes: [], next_up: { season: 1, episode: 1, reason: 'start' } } }))
    await waitFor(() => expect(screen.getByTestId('next-up')).toHaveTextContent('"start"'))
  })

  it('TestEpisodeRowRollsBackWithTheServersReasonWhenNothingCouldBeMarked', async () => {
    const user = await setup()
    onRoute('post', WATCHED_URL, () => {
      throw Object.assign(new Error('404'), {
        response: { status: 404, data: { error: 'episode not found or not aired' } },
      })
    })
    await user.click(toggle('İki'))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Bölüm bulunamadı ya da henüz yayınlanmadı.'))
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'false')
  })

  it('TestEpisodeRowUnmarkAlsoClearsFinishedPlaybackAndRestoresItOnFailure', async () => {
    const finished: ProgressItem = {
      media_id: ID,
      media_type: 'serie' as MediaType,
      season: 1,
      episode: 2,
      position_seconds: 2400,
      duration_seconds: 2500,
      progress_percent: 96,
      completed: true,
      title: '',
      poster: '',
      backdrop: '',
      updated_at: watchedAt,
    }
    const user = await setup({ status: { progress: [finished], watched_episodes: [ep(1), ep(2)] } })
    const post = holdPost()
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true')

    await user.click(toggle('İki'))
    // Neither the list nor the finished playback keeps the check alive.
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'false')

    await act(async () => post.reject(new Error('502')))
    await waitFor(() => expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true'))
  })

  it('TestEpisodeRowToggleWorksFromTheKeyboard', async () => {
    const user = await setup()
    holdPost()
    toggle('İki').focus()
    await user.keyboard('{Enter}')
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true')
    await user.keyboard(' ')
    // The second press is a second request, queued behind the first.
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'false')
  })

  it('TestEpisodeRowMenuMarksEverythingUpToHere', async () => {
    const user = await setup()
    holdPost()
    await user.click(screen.getByRole('button', { name: 'S1 B3: Üç — diğer işlemler' }))
    await user.click(screen.getByRole('menuitem', { name: 'Buraya kadar izlendi' }))

    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'mark', scope: 'through', season: 1, episode: 3 })
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true')
    expect(toggle('Üç')).toHaveAttribute('aria-pressed', 'true')
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })

  it('TestEpisodeRowMenuClosesOnEscapeAndGivesFocusBack', async () => {
    const user = await setup()
    const button = screen.getByRole('button', { name: 'S1 B2: İki — diğer işlemler' })
    await user.click(button)
    expect(button).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('menuitem', { name: 'Buraya kadar izlendi' })).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
    expect(button).toHaveFocus()
  })

  it('TestEpisodeRowIsOnlyABadgeBeforeTheWatchedListLoads', async () => {
    replyWith('get', STATUS_URL, status())
    onRoute('get', STATUS_URL, () => new Promise(() => undefined))
    replyWith('get', '/user/lists', { lists: [] })
    render(<Harness />)
    expect(await screen.findByRole('button', { name: 'S1 B1: Bir — izle' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'S1 B1: Bir — izlendi' })).not.toBeInTheDocument()
  })
})

describe('queued marks', () => {
  it('TestMarkWatchedFailureOfALaterCallDoesNotUndoAnEarlierSuccess', async () => {
    replyWith('get', STATUS_URL, status())
    replyWith('get', '/user/lists', { lists: [] })
    const first = deferredResponse()
    const second = deferredResponse()
    onRoute('post', WATCHED_URL, (call) => ((call.body as WatchedRequest).action === 'mark' ? first.promise : second.promise))
    const user = userEvent.setup()
    render(
      <Harness
        batch={[
          { action: 'mark', scope: 'episode', season: 1, episode: 2 },
          { action: 'unmark', scope: 'episode', season: 1, episode: 2 },
        ]}
      />,
    )
    await screen.findByRole('button', { name: 'S1 B1: Bir — izlendi' })
    await user.click(screen.getByRole('button', { name: 'toplu' }))
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'false')

    await act(async () => first.resolve({ data: { watched_episodes: [ep(1), ep(2)], next_up: null } }))
    await act(async () => second.reject(new Error('502')))

    // The second call fell back to what the server last confirmed: İki is watched.
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(FAIL))
    expect(toggle('İki')).toHaveAttribute('aria-pressed', 'true')
    expect(toggle('Bir')).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('deep link', () => {
  it('TestEpisodeBrowserScrollsToTheLinkedEpisodeOnceItsRowMounts', () => {
    const scroll = vi.fn()
    Element.prototype.scrollIntoView = scroll
    const props = {
      seasons: detail.seasons ?? [],
      onSelectSeason: () => undefined,
      progressMap: new Map(),
      watchedKeys: new Set<string>(),
      wanted: { season: 2, episode: 1 },
      onOpen: opened,
    }
    // The linked season is not the one on screen yet: its row does not exist.
    const { rerender } = render(<EpisodeBrowser {...props} selectedSeason={0} />)
    expect(scroll).not.toHaveBeenCalled()

    rerender(<EpisodeBrowser {...props} selectedSeason={1} />)
    expect(scroll).toHaveBeenCalledTimes(1)

    // Coming back later must not yank the page again.
    rerender(<EpisodeBrowser {...props} selectedSeason={0} />)
    rerender(<EpisodeBrowser {...props} selectedSeason={1} />)
    expect(scroll).toHaveBeenCalledTimes(1)
  })
})

describe('status shapes', () => {
  it('TestWatchedEpisodesNullFromTheServerRendersAsNothingWatched', async () => {
    replyWith('get', STATUS_URL, { ...status(), watched_episodes: null, next_up: null })
    replyWith('get', '/user/lists', { lists: [] })
    render(<Harness />)
    expect(await screen.findByRole('button', { name: 'S1 B1: Bir — izlendi' })).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByTestId('next-up')).toHaveTextContent('null')
  })

  it('TestAnOldBackendWithoutTheFieldsFallsBackToFinishedPlayback', async () => {
    const { watched_episodes: _w, next_up: _n, ...old } = status()
    void _w
    void _n
    const finished = { ...progressOf(1), completed: true }
    replyWith('get', STATUS_URL, { ...old, progress: [finished] })
    replyWith('get', '/user/lists', { lists: [] })
    render(<Harness />)
    expect(await screen.findByRole('button', { name: 'S1 B1: Bir — izlendi' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('TestAnEpisodeWithoutANameIsStillNamedByItsCode', async () => {
    const nameless = makeMediaDetail({
      id: ID,
      type: 'serie',
      seasons: [makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 1, name: '' })] })],
    })
    replyWith('get', STATUS_URL, status())
    replyWith('get', '/user/lists', { lists: [] })
    render(<Harness media={nameless} />)
    expect(await screen.findByRole('button', { name: 'S1 B1 — izlendi' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'S1 B1 — izle' })).toBeInTheDocument()
  })
})

describe('season actions', () => {
  it('TestSeasonActionMarksTheWholeSeason', async () => {
    const user = await setup()
    holdPost()
    const group = screen.getByRole('group', { name: /işlemleri$/ })
    await user.click(within(group).getByRole('button', { name: 'Sezonu izlendi işaretle' }))

    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'mark', scope: 'season', season: 1 })
    for (const name of ['Bir', 'İki', 'Üç']) expect(toggle(name)).toHaveAttribute('aria-pressed', 'true')
    // Everything aired is now watched, so there is nothing left to mark.
    expect(within(group).getByRole('button', { name: 'Sezonu izlendi işaretle' })).toBeDisabled()
  })

  it('TestSeasonActionUnmarksTheWholeSeasonAndRollsBackOnFailure', async () => {
    const user = await setup({ status: { watched_episodes: [ep(1), ep(2), ep(3), ep(1, 2)] } })
    const post = holdPost()
    await user.click(screen.getByRole('button', { name: 'İzlenmedi yap' }))

    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'unmark', scope: 'season', season: 1 })
    for (const name of ['Bir', 'İki', 'Üç']) expect(toggle(name)).toHaveAttribute('aria-pressed', 'false')

    await act(async () => post.reject(new Error('boom')))
    await waitFor(() => expect(toggle('Bir')).toHaveAttribute('aria-pressed', 'true'))
    for (const name of ['İki', 'Üç']) expect(toggle(name)).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('status')).toHaveTextContent(FAIL)
  })

  it('TestSeasonActionUnmarkIsOffWhenNothingIsWatched', async () => {
    await setup({ status: { watched_episodes: [] } })
    expect(screen.getByRole('button', { name: 'İzlenmedi yap' })).toBeDisabled()
  })
})

describe('whole-title watched', () => {
  it('TestShowWatchedAsksBeforeMarkingASeries', async () => {
    const user = await setup()
    holdPost()
    await user.click(screen.getByRole('button', { name: 'İzlendi' }))

    const dialog = screen.getByRole('dialog', { name: 'Tüm bölümler izlendi olsun mu?' })
    expect(callsTo(WATCHED_URL)).toHaveLength(0)

    await user.click(within(dialog).getByRole('button', { name: 'Vazgeç' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(callsTo(WATCHED_URL)).toHaveLength(0)

    await user.click(screen.getByRole('button', { name: 'İzlendi' }))
    await user.click(screen.getByRole('button', { name: 'Tümünü işaretle' }))
    expect(callsTo(WATCHED_URL)).toHaveLength(1)
    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'mark', scope: 'show' })
    // Season 1 aired episodes are all marked straight away.
    for (const name of ['Bir', 'İki', 'Üç']) expect(toggle(name)).toHaveAttribute('aria-pressed', 'true')
  })

  it('TestShowWatchedFlipsTheStripOnceTheServerConfirms', async () => {
    const user = await setup()
    const post = holdPost()
    await user.click(screen.getByRole('button', { name: 'İzlendi' }))
    await user.click(screen.getByRole('button', { name: 'Tümünü işaretle' }))

    await act(async () =>
      post.resolve({
        data: { watched_episodes: [ep(1), ep(2), ep(3), ep(1, 2)], next_up: { season: 0, episode: 0, reason: 'completed' } },
      }),
    )
    await waitFor(() => expect(screen.getByRole('button', { name: 'İzlendi' })).toHaveAttribute('aria-pressed', 'true'))
    expect(screen.getByTestId('next-up')).toHaveTextContent('completed')
  })

  it('TestShowWatchedOffersUnmarkWhenTheSeriesIsAlreadyWatched', async () => {
    const user = await setup({ status: { is_watched: true, watched_episodes: [ep(1), ep(2), ep(3), ep(1, 2)] } })
    holdPost()
    await waitFor(() => expect(screen.getByRole('button', { name: 'İzlendi' })).toHaveAttribute('aria-pressed', 'true'))
    await user.click(screen.getByRole('button', { name: 'İzlendi' }))
    const dialog = screen.getByRole('dialog', { name: 'İzlendi işareti kaldırılsın mı?' })
    await user.click(within(dialog).getByRole('button', { name: 'İzlenmedi yap' }))
    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'unmark', scope: 'show' })
  })

  it('TestShowWatchedFailureLeavesTheStripAndTheEpisodesAsTheyWere', async () => {
    const user = await setup({ status: { is_watched: true, watched_episodes: [ep(1), ep(2), ep(3), ep(1, 2)] } })
    const post = holdPost()
    await user.click(screen.getByRole('button', { name: 'İzlendi' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'İzlenmedi yap' }))
    expect(toggle('Bir')).toHaveAttribute('aria-pressed', 'false')

    await act(async () => post.reject(new Error('502')))
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent(FAIL))
    expect(screen.getByRole('button', { name: 'İzlendi' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'İzlendi' })).toBeEnabled()
    for (const name of ['Bir', 'İki', 'Üç']) expect(toggle(name)).toHaveAttribute('aria-pressed', 'true')
  })

  it('TestShowWatchedStillCallsTheBackendWhenNoEpisodeIsDated', async () => {
    const undated = makeMediaDetail({
      id: ID,
      type: 'serie',
      seasons: [makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 1, air_date: '' })] })],
    })
    replyWith('get', STATUS_URL, status({ watched_episodes: [] }))
    replyWith('get', '/user/lists', { lists: [] })
    replyWith('post', WATCHED_URL, { watched_episodes: [], next_up: null })
    const user = userEvent.setup()
    render(<Harness media={undated} />)
    await waitFor(() => expect(callsTo(STATUS_URL)).toHaveLength(1))
    await user.click(screen.getByRole('button', { name: 'İzlendi' }))
    await user.click(screen.getByRole('button', { name: 'Tümünü işaretle' }))
    await waitFor(() => expect(callsTo(WATCHED_URL)).toHaveLength(1))
    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'mark', scope: 'show' })
  })

  it('TestShowWatchedKeepsTheOldToggleForAFilm', async () => {
    replyWith('get', `/user/media/${encodeURIComponent('tmdb:movie:1')}/status`, status({ media_id: 'tmdb:movie:1' }))
    replyWith('get', '/user/lists', { lists: [] })
    replyWith('put', '/user/lists/watched/items', {})
    const film = makeMediaDetail({ id: 'tmdb:movie:1', type: 'movie' })
    function Film() {
      const library = useTitleLibrary(film, 'movie', true)
      return <LibraryActions library={library} />
    }
    const user = userEvent.setup()
    render(<Film />)
    await user.click(screen.getByRole('button', { name: 'İzlendi' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('button', { name: 'İzlendi' })).toHaveAttribute('aria-pressed', 'true'))
    expect(callsTo('/user/lists/watched/items')).toHaveLength(1)
  })
})

function progressOf(episode: number): ProgressItem {
  return {
    media_id: ID,
    media_type: 'serie',
    season: 1,
    episode,
    position_seconds: 0,
    duration_seconds: 0,
    progress_percent: 0,
    completed: false,
    title: '',
    poster: '',
    backdrop: '',
    updated_at: watchedAt,
  }
}

describe('watchedState', () => {
  const seasons = detail.seasons ?? []
  const now = new Date('2026-06-01T12:00:00Z')

  it('TestAiredEpisodesSkipsSpecialsUndatedAndFuture', () => {
    const list = airedEpisodes(
      [
        makeSeason({ season_number: 0, episodes: [makeEpisode({ episode_number: 1 })] }),
        makeSeason({
          season_number: 1,
          episodes: [
            makeEpisode({ episode_number: 1 }),
            makeEpisode({ episode_number: 2, air_date: '' }),
            makeEpisode({ episode_number: 3, air_date: '2026-06-02' }),
            makeEpisode({ episode_number: 4, air_date: '2026-06-01' }),
          ],
        }),
      ],
      now,
    )
    expect(list).toEqual([
      { season: 1, episode: 1 },
      { season: 1, episode: 4 },
    ])
  })

  it('TestExpandScopeFollowsTheBackendRules', () => {
    const aired = airedEpisodes(seasons, now)
    expect(expandScope(aired, { action: 'mark', scope: 'through', season: 1, episode: 2 })).toEqual([
      { season: 1, episode: 1 },
      { season: 1, episode: 2 },
    ])
    expect(expandScope(aired, { action: 'mark', scope: 'through', season: 2, episode: 1 })).toHaveLength(4)
    expect(expandScope(aired, { action: 'mark', scope: 'season', season: 2 })).toEqual([{ season: 2, episode: 1 }])
    expect(expandScope(aired, { action: 'mark', scope: 'episode', season: 1, episode: 4 })).toEqual([])
    expect(expandScope(aired, { action: 'mark', scope: 'show' })).toEqual(aired)
  })

  it('TestApplyAndRestoreOnlyTouchTheNamedEpisodes', () => {
    const before = [ep(1), ep(2)]
    const marked = applyWatch(before, [{ season: 1, episode: 3 }], 'mark')
    expect(marked.map((w) => w.episode)).toEqual([1, 2, 3])
    const unmarked = applyWatch(marked, [{ season: 1, episode: 1 }], 'unmark')
    expect(unmarked.map((w) => w.episode)).toEqual([2, 3])
    const back = restoreKeys(unmarked, before, [{ season: 1, episode: 1 }])
    expect(back.map((w) => w.episode).sort()).toEqual([1, 2, 3])
  })

  it('TestWatchedKeySetIsTheUnionOfTheListAndFinishedPlayback', () => {
    const done = { season: 1, episode: 5, completed: true } as MediaTrackingStatus['progress'][number]
    const open = { season: 1, episode: 6, completed: false } as MediaTrackingStatus['progress'][number]
    expect([...watchedKeySet({ watched_episodes: [ep(1)], progress: [done, open] })].sort()).toEqual(['1:1', '1:5'])
    expect([...watchedKeySet({ watched_episodes: null, progress: [done] })]).toEqual(['1:5'])
    expect(watchedKeySet(null).size).toBe(0)
  })
})

describe('specials', () => {
  const media = {
    ...detail,
    seasons: [
      makeSeason({ season_number: 0, episodes: [makeEpisode({ episode_number: 1, name: 'Ek' })] }),
      ...(detail.seasons ?? []),
    ],
  }

  async function setupSpecials() {
    replyWith('get', STATUS_URL, status({ is_watched: true }))
    replyWith('get', '/user/lists', { lists: [] })
    render(<Harness media={media} />)
    await screen.findByRole('button', { name: 'S0 B1: Ek — izlendi' })
    return userEvent.setup()
  }

  it('TestASpecialCanBeMarkedAndSaysNothingAboutTheShow', async () => {
    const user = await setupSpecials()
    const post = holdPost()
    await user.click(screen.getByRole('button', { name: 'S0 B1: Ek — izlendi' }))
    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'mark', scope: 'episode', season: 0, episode: 1 })
    expect(screen.getByRole('button', { name: 'S0 B1: Ek — izlendi' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.queryByRole('button', { name: /S0 B1.*diğer işlemler/ })).not.toBeInTheDocument()
    // The server answers with the special alone: the show stays as it was.
    await act(async () => post.resolve({ data: { watched_episodes: [ep(1, 0)], next_up: status().next_up } }))
    expect(screen.getByRole('button', { name: /^İzlendi$/ })).toBeInTheDocument()
  })

  it('TestTheSpecialsCanBeMarkedAsASeason', async () => {
    const user = await setupSpecials()
    holdPost()
    await user.click(screen.getByRole('button', { name: 'Sezonu izlendi işaretle' }))
    expect(callsTo(WATCHED_URL)[0].body).toEqual({ action: 'mark', scope: 'season', season: 0 })
  })
})
