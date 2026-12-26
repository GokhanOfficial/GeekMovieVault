import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import SearchPage from './SearchPage'
import { act, renderRoute } from '../test/render'
import {
  callsTo,
  deferredResponse,
  onRoute,
  replyWith,
  replyWithError,
  resetApiMock,
  type RecordedCall,
} from '../test/apiMock'
import { makeGenre, makeGenresOut, makeMediaItem, makeSearchOut, resetFactoryIds } from '../test/factories'
import { fireIntersection, observedTargets, resetIntersectionObservers } from '../test/intersection'
import type { MediaItem } from '../api/media'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const SEARCH_URL = '/media/search'

function renderSearch(initialPath = '/search?q=batman') {
  return renderRoute(
    <Routes>
      <Route path="/search" element={<SearchPage />} />
    </Routes>,
    initialPath,
  )
}

function searchCalls(): RecordedCall[] {
  return callsTo(SEARCH_URL)
}

/** The one element the infinite-scroll observer is watching. */
function sentinel(): Element {
  const [target] = observedTargets()
  if (!target) throw new Error('no element is being observed; the sentinel is not mounted')
  return target
}

beforeEach(() => {
  resetApiMock()
  resetIntersectionObservers()
  resetFactoryIds()
  localStorage.clear()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('SearchPage paging', () => {
  it('TestSearchPageDropsAPageFromTheQueryTheUserAlreadyLeft', async () => {
    // The regression: `loadMore` called searchMedia() with no AbortSignal, so
    // nothing cancelled it when the query changed. "batman" page 2 landed in
    // the "superman" grid, and its `setPage(2)` meant "superman" page 2 was
    // never requested at all.
    const batmanPageTwo = deferredResponse()
    onRoute('get', SEARCH_URL, (call) => {
      const q = call.params?.q
      const page = call.params?.page
      if (q === 'batman' && page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'Batman Sayfa Bir' })], has_next: true }) }
      }
      if (q === 'batman' && page === 2) return batmanPageTwo.promise
      if (q === 'superman' && page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:2', title: 'Superman Sayfa Bir' })], has_next: true }) }
      }
      return { data: makeSearchOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderSearch()
    await screen.findByText('Batman Sayfa Bir')

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await waitFor(() => {
      expect(searchCalls().filter((call) => call.params?.page === 2)).toHaveLength(1)
    })

    navigate('/search?q=superman')
    await screen.findByText('Superman Sayfa Bir')

    // The old query's page 2 arrives *after* the new query's page 1.
    await act(async () => {
      batmanPageTwo.resolve({
        data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:3', title: 'Batman Sayfa Iki' })], page: 2, has_next: true }),
      })
    })

    expect(screen.queryByText('Batman Sayfa Iki')).toBeNull()
    expect(screen.queryByText('Batman Sayfa Bir')).toBeNull()
    expect(screen.getByText('Superman Sayfa Bir')).toBeInTheDocument()
  })

  it('TestSearchPageAsksTheNewQueryForItsOwnSecondPage', async () => {
    // The permanent damage of the race above: `page` had been advanced by the
    // abandoned request, so the next "load more" jumped to page 3 and the new
    // query's page 2 was skipped forever.
    const batmanPageTwo = deferredResponse()
    onRoute('get', SEARCH_URL, (call) => {
      const q = call.params?.q
      const page = call.params?.page
      if (q === 'batman' && page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'Batman Sayfa Bir' })], has_next: true }) }
      }
      if (q === 'batman' && page === 2) return batmanPageTwo.promise
      if (q === 'superman' && page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:2', title: 'Superman Sayfa Bir' })], has_next: true }) }
      }
      if (q === 'superman' && page === 2) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:4', title: 'Superman Sayfa Iki' })], page: 2, has_next: false }) }
      }
      return { data: makeSearchOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderSearch()
    await screen.findByText('Batman Sayfa Bir')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await waitFor(() => {
      expect(searchCalls().filter((call) => call.params?.page === 2)).toHaveLength(1)
    })

    navigate('/search?q=superman')
    await screen.findByText('Superman Sayfa Bir')
    await act(async () => {
      batmanPageTwo.resolve({ data: makeSearchOut({ items: [], page: 2, has_next: true }) })
    })

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    expect(await screen.findByText('Superman Sayfa Iki')).toBeInTheDocument()
    const supermanCalls = searchCalls().filter((call) => call.params?.q === 'superman')
    expect(supermanCalls.map((call) => call.params?.page)).toEqual([1, 2])
  })

  it('TestSearchPageCancelsThePendingPageWhenTheQueryChanges', async () => {
    // The AbortController only helps if the signal actually reaches the request.
    const batmanPageTwo = deferredResponse()
    onRoute('get', SEARCH_URL, (call) => {
      const q = call.params?.q
      const page = call.params?.page
      if (q === 'batman' && page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'Batman Sayfa Bir' })], has_next: true }) }
      }
      if (q === 'batman' && page === 2) return batmanPageTwo.promise
      return { data: makeSearchOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderSearch()
    await screen.findByText('Batman Sayfa Bir')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    const pending = searchCalls().find((call) => call.params?.page === 2)
    expect(pending?.signal).not.toBeNull()
    expect(pending?.signal?.aborted).toBe(false)

    navigate('/search?q=superman')

    expect(pending?.signal?.aborted).toBe(true)
  })

  it('TestSearchPageLoadsTheNewQueryFromTheRemountedSentinel', async () => {
    // The "wasted intersection" defect. The sentinel is unmounted with the
    // skeleton and remounted with the new results, and a fresh
    // IntersectionObserver always reports its initial state — so the first
    // event of the new query arrived while the abandoned page-2 request was
    // still marked in flight. The old handler disarmed the gate *before*
    // calling loadMore(), so that event was consumed by a no-op: the gate was
    // closed and nothing had been loaded.
    const batmanPageTwo = deferredResponse()
    onRoute('get', SEARCH_URL, (call) => {
      const q = call.params?.q
      const page = call.params?.page
      if (q === 'batman' && page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'Batman Sayfa Bir' })], has_next: true }) }
      }
      if (q === 'batman' && page === 2) return batmanPageTwo.promise
      if (q === 'superman' && page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:2', title: 'Superman Sayfa Bir' })], has_next: true }) }
      }
      if (q === 'superman' && page === 2) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:4', title: 'Superman Sayfa Iki' })], page: 2, has_next: false }) }
      }
      return { data: makeSearchOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderSearch()
    await screen.findByText('Batman Sayfa Bir')

    act(() => fireIntersection(sentinel(), true))
    await waitFor(() => {
      expect(searchCalls().filter((call) => call.params?.page === 2)).toHaveLength(1)
    })

    navigate('/search?q=superman')
    await screen.findByText('Superman Sayfa Bir')

    // The remounted sentinel reports its initial intersection. Page 2 of the
    // *new* query must load from it.
    act(() => fireIntersection(sentinel(), true))

    expect(await screen.findByText('Superman Sayfa Iki')).toBeInTheDocument()
    expect(screen.queryByText('Batman Sayfa Bir')).toBeNull()
  })

  it('TestSearchPageStopsPagingWhenTheUpstreamRepeatsTheSameRows', async () => {
    onRoute('get', SEARCH_URL, (call) => {
      const page = call.params?.page
      // Page 2 sends back the row page 1 already showed: asking again would
      // loop on duplicates forever.
      return {
        data: makeSearchOut({
          items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'Batman Sayfa Bir' })],
          page: page as number,
          has_next: true,
        }),
      }
    })

    renderSearch()
    await screen.findByText('Batman Sayfa Bir')

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Daha fazla göster' })).toBeNull()
    })
  })

  it('TestSearchPageStopsPagingOnAnEmptyPage', async () => {
    onRoute('get', SEARCH_URL, (call) => {
      if (call.params?.page === 1) {
        return { data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'Batman Sayfa Bir' })], has_next: true }) }
      }
      return { data: makeSearchOut({ items: [], has_next: true }) }
    })

    renderSearch()
    await screen.findByText('Batman Sayfa Bir')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Daha fazla göster' })).toBeNull()
    })
  })

  it('TestSearchPageDistinguishesAFailedSearchFromAnEmptyResult', async () => {
    // A network failure used to clear the list, which looked exactly like
    // "no results for your query".
    replyWithError('get', SEARCH_URL, 'boom')
    renderSearch()

    expect(await screen.findByRole('alert')).toHaveTextContent('Arama yapılamadı')
    expect(screen.queryByText(/için sonuç bulunamadı/)).toBeNull()
  })
})

describe('SearchPage type filter validation', () => {
  it('TestSearchPageIgnoresAnUnknownTypeInsteadOfForwardingIt', async () => {
    // `?type=Movie` used to be cast straight to MediaType and sent as-is. The
    // backend answers 400 and the page reported "check your connection", which
    // points at the network for what is a bad URL.
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [], has_next: false }) }))
    renderSearch('/search?q=batman&type=Movie')

    await waitFor(() => {
      expect(searchCalls()).toHaveLength(1)
    })
    expect(searchCalls()[0].params?.q).toBe('batman')
    expect(searchCalls()[0].params?.type).toBeUndefined()
    // "Hepsi" is the only tab that can be active for an unrecognised value.
    expect(screen.getByRole('button', { name: 'Hepsi' })).toHaveAttribute('aria-pressed', 'true')
    expect(await screen.findByText(/için sonuç bulunamadı/)).toBeInTheDocument()
  })

  it('TestSearchPageForwardsAValidTypeFilter', async () => {
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [], has_next: false }) }))
    renderSearch('/search?q=batman&type=serie')

    await waitFor(() => {
      expect(searchCalls()).toHaveLength(1)
    })
    expect(searchCalls()[0].params).toMatchObject({ q: 'batman', type: 'serie', page: 1 })
    expect(screen.getByRole('button', { name: 'Diziler' })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('SearchPage result cards', () => {
  const MOVIE: MediaItem = makeMediaItem({ id: 'tmdb:movie:42', title: 'Yıldız Savaşı', type: 'movie' })

  function searchWithMovie(): void {
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [MOVIE], has_next: false }) }))
  }

  it('TestSearchPageCardLinksToTheDetailPageOnly', async () => {
    searchWithMovie()
    renderSearch()

    const link = await screen.findByRole('link', { name: /Yıldız Savaşı/ })
    expect(link).toHaveAttribute('href', '/media/tmdb:movie:42?type=movie')
  })
})

describe('SearchPage query input', () => {
  it('TestSearchPageDrivesTheSearchFromTheInput', async () => {
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [], has_next: false }) }))
    const { navigate } = renderSearch('/search')
    await screen.findByText(/Aramak için bir şeyler yaz/)

    await userEvent.type(screen.getByRole('searchbox', { name: 'Film, dizi ve anime ara' }), 'batman')

    // The URL is the single source of truth, so the debounce writing `q` is
    // what actually starts the search.
    await waitFor(
      () => {
        expect(searchCalls()[0]?.params?.q).toBe('batman')
      },
      { timeout: 3000 },
    )
    expect(navigate).toBeTypeOf('function')
  })

  it('TestSearchPageClearsResultsWhenTheQueryIsEmptied', async () => {
    onRoute('get', SEARCH_URL, (call) => {
      if (call.params?.q === 'batman') {
        return { data: makeSearchOut({ items: [makeMediaItem({ title: 'Batman' })], has_next: false }) }
      }
      return { data: makeSearchOut({ items: [], has_next: false }) }
    })
    const { navigate } = renderSearch()

    await screen.findByText('Batman')

    navigate('/search')
    expect(await screen.findByText(/Aramak için bir şeyler yaz/)).toBeInTheDocument()
    expect(screen.queryByText('Batman')).toBeNull()
    // Nothing is requested for an empty query.
    expect(searchCalls().every((call) => call.params?.q === 'batman')).toBe(true)
  })
})

describe('SearchPage idle state', () => {
  it('TestSearchPageOffersGenresAsDiscoverLinks', async () => {
    replyWith(
      'get',
      '/media/genres',
      makeGenresOut({
        genres: [makeGenre({ key: 'crime', label_tr: 'Suc' }), makeGenre({ key: 'western', label_tr: 'Batı', enabled: false })],
      }),
    )
    renderSearch('/search')

    expect(await screen.findByRole('link', { name: 'Suç' })).toHaveAttribute('href', '/discover?genre=crime&type=movie')
    expect(screen.queryByRole('link', { name: 'Batı' })).toBeNull()
    expect(searchCalls()).toHaveLength(0)
  })

  it('TestSearchPageRemembersASubmittedSearchAndRepeatsIt', async () => {
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [], has_next: false }) }))
    const { navigate } = renderSearch('/search')
    await userEvent.type(screen.getByRole('searchbox'), 'dune{Enter}')
    // Enter does not wait for the debounce.
    await waitFor(() => expect(searchCalls()[0]?.params?.q).toBe('dune'), { timeout: 300 })

    navigate('/search')
    await userEvent.click(await screen.findByRole('button', { name: 'dune' }))
    await waitFor(() => expect(searchCalls()).toHaveLength(2))
  })

  it('TestSearchPageForgetsOneOrAllRecentSearches', async () => {
    localStorage.setItem('recent-searches', JSON.stringify(['dune', 'batman']))
    renderSearch('/search')

    await userEvent.click(screen.getByRole('button', { name: 'dune aramasını geçmişten sil' }))
    expect(screen.queryByRole('button', { name: 'dune' })).toBeNull()
    expect(screen.getByRole('button', { name: 'batman' })).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Temizle' }))
    expect(screen.queryByRole('heading', { name: 'Son aramalar' })).toBeNull()
    expect(localStorage.getItem('recent-searches')).toBeNull()
  })

  it('TestSearchPageDoesNotRememberHalfTypedWords', async () => {
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [], has_next: false }) }))
    renderSearch('/search')
    await userEvent.type(screen.getByRole('searchbox'), 'bat')
    await waitFor(() => expect(searchCalls()).toHaveLength(1), { timeout: 3000 })

    expect(localStorage.getItem('recent-searches')).toBeNull()
  })
})

describe('SearchPage results', () => {
  it('TestSearchPageNamesTheOriginalTitleWhenThatIsWhatMatched', async () => {
    onRoute('get', SEARCH_URL, () => ({
      data: makeSearchOut({
        items: [
          makeMediaItem({ title: 'Başlangıç', original_title: 'Inception', year: '2010' }),
          makeMediaItem({ title: 'Inception: İş', original_title: 'Inception: The Job', year: '2011' }),
        ],
        has_next: false,
      }),
    }))
    renderSearch('/search?q=inception')

    expect(await screen.findByText('Inception, 2010')).toBeInTheDocument()
    expect(screen.queryByText(/The Job/)).toBeNull()
  })

  it('TestSearchPageRetriesAFailedSearch', async () => {
    replyWithError('get', SEARCH_URL, 'boom')
    renderSearch()
    const retry = within(await screen.findByRole('alert')).getByRole('button', { name: 'Tekrar dene' })

    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [makeMediaItem({ title: 'Batman' })], has_next: false }) }))
    await userEvent.click(retry)
    expect(await screen.findByText('Batman')).toBeInTheDocument()
  })

  it('TestSearchPageReportsAFailedPageAndKeepsTheRows', async () => {
    onRoute('get', SEARCH_URL, (call) => {
      if (call.params?.page === 1) return { data: makeSearchOut({ items: [makeMediaItem({ title: 'Batman' })], has_next: true }) }
      throw new Error('boom')
    })
    renderSearch()
    await screen.findByText('Batman')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Daha fazla sonuç yüklenemedi')
    expect(screen.getByText('Batman')).toBeInTheDocument()
  })

  it('TestSearchPageOffersToWidenAnEmptyTypedSearch', async () => {
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [], has_next: false }) }))
    renderSearch('/search?q=batman&type=serie')

    expect(await screen.findByText(/“batman” için dizilerde sonuç bulunamadı/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Hepsinde ara' }))
    await waitFor(() => expect(searchCalls()[searchCalls().length - 1]?.params?.type).toBeUndefined())
  })

  it('TestSearchPageHasNoAxeViolations', async () => {
    const { axe } = await import('../test/axe')
    localStorage.setItem('recent-searches', JSON.stringify(['dune']))
    replyWith('get', '/media/genres', makeGenresOut({ genres: [makeGenre({ key: 'crime' })] }))
    const { container } = renderSearch('/search')
    await screen.findByRole('link', { name: 'Suç' })

    expect(await axe(container)).toHaveNoViolations()
  })

  it('TestSearchPagePreservesTrailingSpaceAcrossDebounce', async () => {
    replyWith('get', '/media/genres', makeGenresOut({ genres: [] }))
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [], has_next: false }) }))
    renderSearch('/search')

    const input = screen.getByRole('searchbox')
    await userEvent.type(input, 'amber ')
    // Wait past the 400ms debounce that writes `?q=amber` into the URL.
    await waitFor(() => expect(searchCalls().some((c) => c.params?.q === 'amber')).toBe(true), { timeout: 2000 })
    expect(input).toHaveValue('amber ')

    await userEvent.type(input, 'krill')
    expect(input).toHaveValue('amber krill')
  })

  it('TestSearchPageDropsStaleFirstPageResponse', async () => {
    const first = deferredResponse()
    const second = deferredResponse()
    onRoute('get', SEARCH_URL, (call) => {
      if (call.params?.q === 'first') return first.promise
      if (call.params?.q === 'second') return second.promise
      return { data: makeSearchOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderSearch('/search?q=first')
    await waitFor(() => expect(searchCalls()).toHaveLength(1))

    navigate('/search?q=second')
    await waitFor(() => expect(searchCalls()).toHaveLength(2))

    await act(async () => {
      second.resolve({ data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:2', title: 'Second Title' })] }) })
    })
    expect(await screen.findByText('Second Title')).toBeInTheDocument()

    // Even if the first request resolves after abort lost the socket race, it must not overwrite.
    await act(async () => {
      first.resolve({ data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'First Title' })] }) })
    })
    expect(screen.queryByText('First Title')).toBeNull()
    expect(screen.getByText('Second Title')).toBeInTheDocument()
  })
})
