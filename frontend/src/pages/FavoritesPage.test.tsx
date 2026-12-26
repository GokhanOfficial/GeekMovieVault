import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import FavoritesPage from './FavoritesPage'
import { renderWithRouter } from '../test/render'
import { callsTo, deferredResponse, onRoute, recordedCalls, replyWith, replyWithError, resetApiMock } from '../test/apiMock'
import { makeFavorite, makeFavorites, makeMediaItem } from '../test/factories'

// Mocking the axios instance (rather than each api/* function) means the
// request the page actually issues — path, count, order — is what is asserted.
vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

function favoritesPayload(count: number) {
  const items = Array.from({ length: count }, (_, i) =>
    makeFavorite({ id: i + 1, item: makeMediaItem({ id: `tmdb:movie:${100 + i}`, title: `Favori ${i + 1}` }) }),
  )
  return makeFavorites({ items, total: count })
}

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('FavoritesPage request pattern', () => {
  it('TestFavoritesPageRequestsTheListOnceAndNoDetailPerRow', async () => {
    // The N+1 regression: the page looped over the favourites and called
    // getMediaDetail() for each one — 20 favourites meant 20 upstream detail
    // calls, each dragging every season, episode and video source along, just to
    // print a poster and a title. GET /favorites already ships the whole
    // MediaItem, so the correct call count is one.
    replyWith('get', '/favorites', favoritesPayload(20))

    renderWithRouter(<FavoritesPage />, '/favorites')
    await screen.findByRole('heading', { level: 1, name: 'Favorilerim' })

    expect(callsTo('/favorites')).toHaveLength(1)
    expect(recordedCalls().filter((call) => call.url.startsWith('/media/media/'))).toEqual([])
  })

  it('TestFavoritesPageRendersTwentyCardsFromASingleResponse', async () => {
    replyWith('get', '/favorites', favoritesPayload(20))
    renderWithRouter(<FavoritesPage />, '/favorites')

    await screen.findByText('Favori 20')
    expect(screen.getAllByRole('link')).toHaveLength(20)
    expect(screen.getByRole('status')).toHaveTextContent('20 içerik')
  })

  it('TestFavoritesPageDoesNotRefetchWhenReopeningTheConfirmDialog', async () => {
    replyWith('get', '/favorites', favoritesPayload(3))
    replyWith('delete', '/favorites/tmdb:movie:100/movie', { ok: true })
    renderWithRouter(<FavoritesPage />, '/favorites')

    await screen.findByText('Favori 1')
    const openButton = screen.getAllByRole('button', { name: /favorilerden çıkar/ })[0]
    await userEvent.click(openButton)
    await userEvent.click(await screen.findByRole('button', { name: 'Vazgeç' }))

    // Cancelling is a local state change; it must not hit the API again.
    expect(callsTo('/favorites')).toHaveLength(1)
  })

  it('TestFavoritesPageRefusesASecondReloadWhileOneIsStillRunning', async () => {
    // Two overlapping GETs race, and the response that lands last wins — so a
    // slow first attempt silently overwrites the newer data. The retry button
    // used to call load() with no guard and no signal; the second click is now
    // refused instead of queued, because it wants the same thing.
    //
    // Both clicks happen inside one act(), which is the only way to reach the
    // window: React batches the re-render, so the button is still mounted for
    // the second dispatch.
    const retry = deferredResponse()
    let attempt = 0
    onRoute('get', '/favorites', () => {
      attempt += 1
      if (attempt === 1) throw new Error('boom')
      return retry.promise
    })
    renderWithRouter(<FavoritesPage />, '/favorites')

    const button = await screen.findByRole('button', { name: 'Tekrar dene' })
    act(() => {
      button.click()
      button.click()
    })

    // One failed mount load plus exactly one retry — not three calls.
    expect(callsTo('/favorites')).toHaveLength(2)

    await act(async () => {
      retry.resolve({ data: favoritesPayload(1) })
    })
    expect(await screen.findByText('Favori 1')).toBeInTheDocument()
  })

  it('TestFavoritesPageCancelsThePendingRetryWhenTheUserLeaves', async () => {
    // The retry used to be issued with no AbortSignal at all, so leaving the
    // page mid-request let it run to completion and write into a component that
    // no longer existed. The mount load was the only one that was cancellable.
    const retry = deferredResponse()
    let attempt = 0
    onRoute('get', '/favorites', () => {
      attempt += 1
      if (attempt === 1) throw new Error('boom')
      return retry.promise
    })
    const { unmount } = renderWithRouter(<FavoritesPage />, '/favorites')

    await userEvent.click(await screen.findByRole('button', { name: 'Tekrar dene' }))

    const pending = callsTo('/favorites')[1]
    expect(pending?.signal).not.toBeNull()
    expect(pending?.signal?.aborted).toBe(false)

    unmount()

    expect(pending?.signal?.aborted).toBe(true)
  })

  it('TestFavoritesPageCanRetryAgainAfterAFailedAttempt', async () => {
    // The other half of the guard: a *refused* second click must not leave the
    // page stuck. The flag has to be released when the request settles, or the
    // second genuine retry would be refused as "already in flight" and the
    // skeleton would never resolve into an error the user can retry again.
    let attempt = 0
    onRoute('get', '/favorites', () => {
      attempt += 1
      if (attempt < 3) throw new Error('boom')
      return { data: favoritesPayload(1) }
    })
    renderWithRouter(<FavoritesPage />, '/favorites')

    await userEvent.click(await screen.findByRole('button', { name: 'Tekrar dene' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Tekrar dene' }))

    expect(await screen.findByText('Favori 1')).toBeInTheDocument()
    expect(callsTo('/favorites')).toHaveLength(3)
  })
})

describe('FavoritesPage removal', () => {
  it('TestFavoritesPageRemovesAFavouriteThroughTheConfirmDialog', async () => {
    replyWith('get', '/favorites', favoritesPayload(2))
    replyWith('delete', '/favorites/tmdb:movie:100/movie', { ok: true })
    renderWithRouter(<FavoritesPage />, '/favorites')

    await screen.findByText('Favori 1')
    await userEvent.click(screen.getByRole('button', { name: 'Favori 1 — favorilerden çıkar' }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Favorilerden çıkarılsın mı?')).toBeInTheDocument()
    expect(within(dialog).getByText(/Favori 1 favorilerinden çıkarılacak/)).toBeInTheDocument()

    await userEvent.click(within(dialog).getByRole('button', { name: 'Kaldır' }))

    await waitFor(() => {
      expect(screen.queryByText('Favori 1')).toBeNull()
    })
    expect(screen.getByText('Favori 2')).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('1 içerik')
    expect(callsTo('/favorites/tmdb:movie:100/movie')).toHaveLength(1)
  })

  it('TestFavoritesPageKeepsTheCardWhenTheDeleteFails', async () => {
    // Removing optimistically without a rollback would make the favourite look
    // gone until the next reload.
    replyWith('get', '/favorites', favoritesPayload(1))
    replyWithError('delete', '/favorites/tmdb:movie:100/movie', 'boom')
    renderWithRouter(<FavoritesPage />, '/favorites')

    await screen.findByText('Favori 1')
    await userEvent.click(screen.getByRole('button', { name: 'Favori 1 — favorilerden çıkar' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Kaldır' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Favorilerden çıkarılamadı')
    expect(screen.getByText('Favori 1')).toBeInTheDocument()
  })
})

describe('FavoritesPage states', () => {
  it('TestFavoritesPageShowsTheEmptyStateWithoutCards', async () => {
    replyWith('get', '/favorites', makeFavorites({ items: [], total: 0 }))
    renderWithRouter(<FavoritesPage />, '/favorites')

    expect(await screen.findByText(/Henüz favori eklemedin/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Keşfet/ })).toHaveAttribute('href', '/discover')
  })

  it('TestFavoritesPageOffersRetryWhenTheListFails', async () => {
    replyWithError('get', '/favorites', 'boom')
    renderWithRouter(<FavoritesPage />, '/favorites')

    expect(await screen.findByRole('alert')).toHaveTextContent(/Favoriler yüklenemedi/)

    replyWith('get', '/favorites', favoritesPayload(1))
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))

    expect(await screen.findByText('Favori 1')).toBeInTheDocument()
    expect(callsTo('/favorites')).toHaveLength(2)
  })

  it('TestFavoritesPageDropsTheUnresolvedNoticeTogetherWithTheRowItDescribes', async () => {
    // `unresolved` is rendered in the page header, and the removal used to
    // filter `items` and decrement `total` only. Deleting the one unresolved
    // favourite therefore left the page announcing "1 kayıt çözümlenemedi" over
    // a grid that no longer contained an unresolved row — a counter describing a
    // list that is gone, with no reload needed to see it.
    const unresolved = makeFavorite({
      id: 7,
      resolved: false,
      item: makeMediaItem({ id: 'tmdb:movie:555', title: 'Bilinmeyen', year: '' }),
    })
    const resolved = makeFavorite({ id: 8, item: makeMediaItem({ id: 'tmdb:movie:111', title: 'Favori 2' }) })
    replyWith(
      'get',
      '/favorites',
      makeFavorites({ items: [unresolved, resolved], total: 2, counted: 2, unresolved: 1, counts: { dram: 2 } }),
    )
    replyWith('delete', '/favorites/tmdb:movie:555/movie', { ok: true })
    renderWithRouter(<FavoritesPage />, '/favorites')

    await screen.findByText('Bilinmeyen')
    expect(screen.getByRole('status')).toHaveTextContent('1 kayıt çözümlenemedi')

    await userEvent.click(screen.getByRole('button', { name: 'Bilinmeyen — favorilerden çıkar' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Kaldır' }))

    await waitFor(() => {
      expect(screen.queryByText('Bilinmeyen')).toBeNull()
    })
    expect(screen.getByRole('status')).toHaveTextContent('1 içerik')
    expect(screen.getByRole('status')).not.toHaveTextContent('çözümlenemedi')
  })

  it('TestFavoritesPageLabelsUnresolvedRowsInsteadOfShowingAnEmptyYear', async () => {
    // A row the upstream could not resolve has no metadata; showing an empty
    // caption read like a bug, so it carries the record id instead.
    const unresolved = makeFavorite({
      id: 9,
      resolved: false,
      item: makeMediaItem({ id: 'tmdb:movie:555', title: 'Bilinmeyen', year: '' }),
    })
    replyWith('get', '/favorites', makeFavorites({ items: [unresolved], total: 1, unresolved: 1 }))
    renderWithRouter(<FavoritesPage />, '/favorites')

    expect(await screen.findByText('Kayıt #tmdb:movie:555')).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('1 kayıt çözümlenemedi')
  })

  it('TestFavoritesPageBadgesEachCardWithItsTypeAndRating', async () => {
    replyWith(
      'get',
      '/favorites',
      makeFavorites({
        items: [
          makeFavorite({
            item: makeMediaItem({ id: 'tmdb:serie:1', title: 'Bir Dizi', type: 'serie', vote_average: 7.6 }),
          }),
        ],
      }),
    )
    renderWithRouter(<FavoritesPage />, '/favorites')

    await screen.findByText('Bir Dizi')
    // Scoped to the card: the type chip and the rating chip both live in the
    // image overlay, and a page-wide query cannot tell them from the title.
    const card = screen.getByRole('link', { name: 'Bir Dizi — Dizi detaylarını aç' })
    expect(within(card).getByText('Dizi')).toBeInTheDocument()
    expect(within(card).getByText('7.6')).toBeInTheDocument()
  })
})

describe('FavoritesPage unresolved records', () => {
  const NAMELESS = 'Bu öğe artık kullanılamıyor'

  function replyWithMixedList(): void {
    replyWith(
      'get',
      '/favorites',
      makeFavorites({
        items: [
          makeFavorite({ id: 1, resolved: false, item: makeMediaItem({ id: 'legacy:4101', title: NAMELESS, year: '', poster: '' }) }),
          makeFavorite({ id: 2, item: makeMediaItem({ id: 'tmdb:movie:111', title: 'Favori 2' }) }),
        ],
        total: 2,
        unresolved: 1,
      }),
    )
  }

  it('TestFavoritesPageListsThemAfterTheGridInsteadOfAsEmptyPosters', async () => {
    replyWithMixedList()
    renderWithRouter(<FavoritesPage />, '/favorites')

    const section = await screen.findByRole('region', { name: 'Artık açılamayan kayıtlar' })
    expect(within(section).getAllByRole('listitem')).toHaveLength(1)
    // The only link is the card that leads somewhere.
    expect(screen.getAllByRole('link')).toHaveLength(1)
    expect(screen.queryByText('Poster yok')).toBeNull()
    expect(screen.getByRole('link').compareDocumentPosition(section)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it('TestFavoritesPageTellsNamelessRecordsApartByTheirId', async () => {
    // The server gives every one of them the same title, so a list of remove
    // buttons named after it would be a list of identical buttons.
    replyWithMixedList()
    replyWith('delete', '/favorites/legacy:4101/movie', { ok: true })
    renderWithRouter(<FavoritesPage />, '/favorites')

    await userEvent.click(await screen.findByRole('button', { name: 'Kayıt #legacy:4101 — favorilerden çıkar' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Kaldır' }))

    await waitFor(() => expect(screen.queryByRole('region', { name: 'Artık açılamayan kayıtlar' })).toBeNull())
    expect(callsTo('/favorites/legacy:4101/movie')).toHaveLength(1)
    expect(screen.getByText('Favori 2')).toBeInTheDocument()
  })
})

describe('FavoritesPage embedded', () => {
  it('TestFavoritesPageEmbeddedHasNoPageTitleAndReportsItsCount', async () => {
    replyWith('get', '/favorites', favoritesPayload(3))
    replyWith('delete', '/favorites/tmdb:movie:100/movie', { ok: true })
    const onCount = vi.fn()
    renderWithRouter(<FavoritesPage embedded onCount={onCount} />, '/library')

    await screen.findByText('Favori 1')
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
    expect(onCount).toHaveBeenLastCalledWith(3)

    await userEvent.click(screen.getByRole('button', { name: 'Favori 1 — favorilerden çıkar' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Kaldır' }))
    await waitFor(() => expect(onCount).toHaveBeenLastCalledWith(2))
  })
})

describe('FavoritesPage request params', () => {
  it('TestFavoritesPageAsksForTheDefaultSortOnly', async () => {
    // Guards against a client-side sort creeping in as a parameter the backend
    // would then have to support.
    onRoute('get', '/favorites', () => ({ data: favoritesPayload(1) }))
    renderWithRouter(<FavoritesPage />, '/favorites')

    await screen.findByText('Favori 1')
    expect(callsTo('/favorites')[0].params).toEqual({})
  })

  it('does not let a delayed focus refresh resurrect a removed favorite', async () => {
    const initial = favoritesPayload(2)
    const staleRefresh = deferredResponse()
    let step = 0
    onRoute('get', '/favorites', () => {
      step += 1
      if (step === 1) return { data: initial }
      return staleRefresh.promise
    })
    replyWith('delete', `/favorites/${initial.items[0].media_id}/${initial.items[0].media_type}`, { ok: true })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    renderWithRouter(<FavoritesPage />, '/favorites')
    expect(await screen.findByText('Favori 1')).toBeInTheDocument()
    expect(screen.getByText('Favori 2')).toBeInTheDocument()

    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => expect(callsTo('/favorites')).toHaveLength(2))

    await userEvent.click(screen.getByRole('button', { name: 'Favori 1 — favorilerden çıkar' }))
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Kaldır' }))
    await waitFor(() => expect(screen.queryByText('Favori 1')).toBeNull())

    await act(async () => {
      staleRefresh.resolve({ data: initial })
      await Promise.resolve()
    })

    expect(screen.queryByText('Favori 1')).toBeNull()
    expect(screen.getByText('Favori 2')).toBeInTheDocument()
  })
})
