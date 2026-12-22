import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import HomePage from './HomePage'
import { act, renderWithRouter } from '../test/render'
import { axe } from '../test/axe'
import {
  deferredResponse,
  onRoute,
  replyWith,
  replyWithError,
  resetApiMock,
  type RecordedCall,
} from '../test/apiMock'
import { makeAddonCard, makeAddonShelf, makeHomeData, makeMediaItem, makeShelf } from '../test/factories'
import type { HomeData } from '../api/media'

// The client module is what every api/* call goes through; mocking it keeps the
// request building (URL, params) under test as well as the page.
vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

// Counts MediaCard renders. The infinite-render regression is only observable
// as "this component rendered an absurd number of times", and a mock is the
// only way to count renders of a component the page owns internally.
const renderCount = vi.hoisted(() => ({ mediaCard: 0 }))
vi.mock('../components/media/MediaCard', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../components/media/MediaCard')>()
  const Counting = (props: React.ComponentProps<typeof actual.default>) => {
    renderCount.mediaCard += 1
    return actual.default(props)
  }
  return { ...actual, default: Counting }
})

const HERO_ITEM = makeMediaItem({ id: 'tmdb:movie:101', title: 'Gölge', type: 'movie', vote_average: 8.4, runtime: 134 })

function homeWith(overrides: Partial<HomeData> = {}): HomeData {
  return makeHomeData({
    hero: { item: HERO_ITEM, backdrop: '/backdrop/hero.jpg', badge: 'Öne çıkan' },
    shelves: [
      makeShelf({
        key: 'new_releases',
        title: 'Son Filmler',
        items: [makeMediaItem({ id: 'tmdb:movie:11', title: 'Kırmızı' })],
      }),
    ],
    ...overrides,
  })
}

beforeEach(() => {
  resetApiMock()
  renderCount.mediaCard = 0
  // Pages log their own errors before rendering the error state; keep the test
  // output readable without silencing the assertion that matters.
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('HomePage loading state', () => {
  it('TestHomePageMarksTheLoadingContainerAsBusy', () => {
    // aria-busy is the signal for "results are on the way" and must be on the
    // container that will hold them, not on a leaf.
    const home = deferredResponse()
    onRoute('get', '/media/home', () => home.promise)

    const { container } = renderWithRouter(<HomePage />, '/home')

    expect(container.querySelector('[aria-busy="true"]')).not.toBeNull()
  })
})

describe('HomePage hero', () => {
  /**
   * The hero has exactly one action now.
   *
   * It used to have two, "Detaylar" and "Yeni Sekmede İzle", and the second
   * one opened a `/api/stream/proxy` URL straight from the catalogue payload.
   * That was only possible because the retired upstream shipped a `videos[]`
   * array with every card. A source is resolved on demand now (a provider
   * fan-out taking seconds, choosing between several candidates), so there is
   * nothing to hand a new tab until a source has been picked. The guard is that
   * the hero offers no second destination, in either direction: no external
   * window and no button that claims to play.
   */
  it('TestHomePageHeroSendsTheUserToTheDetailPage', async () => {
    replyWith('get', '/media/home', homeWith())
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    renderWithRouter(<HomePage />, '/home')

    const detailLink = await screen.findByRole('link', { name: 'Filme git' })
    expect(detailLink).toHaveAttribute('href', '/media/tmdb:movie:101?type=movie')

    // Exactly one link in the action row, and nothing that opens a new tab.
    expect(within(detailLink.closest('div') as HTMLElement).getAllByRole('link')).toHaveLength(1)
    expect(open).not.toHaveBeenCalled()
  })

  it('TestHomePageHeroHasNoDirectPlayAction', async () => {
    // The catalogue payload carries no stream URL any more, so a play button
    // here could only ever guess. Assert the absence rather than leaving the
    // next reader to wonder whether it was an oversight.
    replyWith('get', '/media/home', homeWith())
    const { container } = renderWithRouter(<HomePage />, '/home')

    await screen.findByRole('heading', { level: 1, name: 'Gölge' })
    const hero = within(container.querySelector('section') as HTMLElement)
    // The only buttons are the ones that change which title is featured.
    for (const button of hero.queryAllByRole('button')) {
      expect(['Gölge', 'Kırmızı']).toContain(button.getAttribute('aria-label'))
    }
    expect(hero.queryByRole('button', { name: /izle|oynat/i })).toBeNull()
    expect(hero.queryByText(/Yeni Sekmede İzle/)).toBeNull()
    expect(container.innerHTML).not.toContain('/api/stream/')
  })

  it('TestHomePageShowsHeroMetadataAndGenres', async () => {
    replyWith('get', '/media/home', homeWith())
    const { container } = renderWithRouter(<HomePage />, '/home')

    expect(await screen.findByRole('heading', { level: 1, name: 'Gölge' })).toBeInTheDocument()
    const hero = within(container.querySelector('section') as HTMLElement)
    expect(hero.getByText('Film')).toBeInTheDocument()
    expect(hero.getByText('2026')).toBeInTheDocument()
    expect(hero.getByText('2 sa 14 dk')).toBeInTheDocument()
    expect(hero.getByText('8.4')).toBeInTheDocument()
    expect(hero.getByText(HERO_ITEM.overview)).toBeInTheDocument()
    expect(hero.getByText('Dram')).toBeInTheDocument()
  })
})

describe('HomePage render stability', () => {
  it('TestHomePageSettlesWhenASectionComesBackEmpty', async () => {
    // The regression: rows were fed `data?.latest_movies || []`, which allocates
    // a *new* array on every render; the effect that copied it into row state
    // then re-ran forever (setState → render → fresh [] → effect) and a single
    // failed upstream section pinned the page in a spinner. With a frozen EMPTY
    // the reference is stable, so a bounded number of renders is observable.
    replyWith(
      'get',
      '/media/home',
      makeHomeData({
        hero: null,
        shelves: [
          makeShelf({ key: 'anime', title: 'Son Animeler', items: [] }),
          makeShelf({ key: 'new_releases', title: 'Son Filmler', items: [makeMediaItem({ id: 'tmdb:movie:11' })] }),
        ],
        meta: makeHomeData().meta,
      }),
    )

    renderWithRouter(<HomePage />, '/home')
    await screen.findByRole('heading', { name: 'Yeni eklenenler' })

    // One row of one card: a handful of renders is normal (initial, data
    // arrival, breakpoint effect), thousands is the loop.
    expect(renderCount.mediaCard).toBeLessThan(20)
  })

  it('TestHomePageSettlesWhenEverySectionIsEmpty', async () => {
    replyWith('get', '/media/home', makeHomeData({ shelves: [], hero: null }))
    renderWithRouter(<HomePage />, '/home')

    expect(await screen.findByRole('link', { name: 'Keşfet' })).toBeInTheDocument()
    expect(renderCount.mediaCard).toBe(0)
  })

  it('TestHomePageRendersALegacyBackendThatHasNoShelves', async () => {
    // An older backend answers the nine fixed keys and no /shelves; the page
    // must still build rows out of them.
    replyWith(
      'get',
      '/media/home',
      makeHomeData({
        shelves: [],
        latest_movies: [makeMediaItem({ id: 'tmdb:movie:21', title: 'Eski Film' })],
        latest_series: [],
      }),
    )

    renderWithRouter(<HomePage />, '/home')

    expect(await screen.findByRole('heading', { name: 'Son filmler' })).toBeInTheDocument()
    expect(screen.getByText('Eski Film')).toBeInTheDocument()
  })

  it('TestHomePageShowsTheDegradedNoticeWhenASectionFailed', async () => {
    replyWith(
      'get',
      '/media/home',
      homeWith({
        meta: { ...makeHomeData().meta, degraded: true, failed_sections: ['korean_series'] },
      }),
    )
    renderWithRouter(<HomePage />, '/home')

    expect(await screen.findByRole('status')).toHaveTextContent(/Bazı içerik kaynakları yanıt vermedi/)
  })
})

describe('HomePage error handling', () => {
  it('TestHomePageOffersRetryOnFailure', async () => {
    replyWithError('get', '/media/home', 'boom')
    renderWithRouter(<HomePage />, '/home')

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(/Ana sayfa yüklenemedi/)
    const retry = screen.getByRole('button', { name: 'Tekrar dene' })
    expect(retry).toBeInTheDocument()

    // The retry has to actually work, not just be visible.
    replyWith('get', '/media/home', homeWith())
    await userEvent.click(retry)

    await waitFor(() => {
      expect(screen.queryByRole('alert')).toBeNull()
    })
    expect(await screen.findByRole('heading', { level: 1, name: 'Gölge' })).toBeInTheDocument()
  })

  it('TestHomePageFallsBackToTheEmptyStateWhenTheUpstreamIsDegraded', async () => {
    replyWith(
      'get',
      '/media/home',
      makeHomeData({ shelves: [], hero: null, meta: { ...makeHomeData().meta, degraded: true } }),
    )
    renderWithRouter(<HomePage />, '/home')

    expect(await screen.findByText(/İçerik kaynağına şu anda ulaşılamıyor/)).toBeInTheDocument()
  })
})

describe('HomePage paging', () => {
  /** jsdom has no layout; the row decides by how much of it is left to scroll. */
  function layOut(clientWidth: number, scrollWidth: number) {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(clientWidth)
    vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockReturnValue(scrollWidth)
    const scrollBy = vi.fn()
    Object.defineProperty(HTMLElement.prototype, 'scrollBy', { configurable: true, writable: true, value: scrollBy })
    return scrollBy
  }

  afterEach(() => {
    Reflect.deleteProperty(HTMLElement.prototype, 'scrollBy')
  })

  it('TestHomePageScrollsThroughLocalItemsBeforeCallingTheApi', async () => {
    // With plenty left to scroll the next click must not fire a request.
    const scrollBy = layOut(400, 1600)
    const items = Array.from({ length: 8 }, (_, i) => makeMediaItem({ id: `tmdb:movie:${30 + i}`, title: `Film ${i}` }))
    replyWith('get', '/media/home', makeHomeData({ shelves: [makeShelf({ title: 'Son Filmler', items })] }))
    const search = vi.fn()
    onRoute('get', '/media/search', search)

    renderWithRouter(<HomePage />, '/home')
    const next = await screen.findByRole('button', { name: 'Yeni eklenenler, sonraki öğeler' })
    const row = within(screen.getByRole('region', { name: 'Yeni eklenenler' }))

    await userEvent.click(next)

    expect(scrollBy).toHaveBeenCalledTimes(1)
    expect(scrollBy.mock.calls[0][0].left).toBeGreaterThan(0)
    expect(search).not.toHaveBeenCalled()
    expect(row.getAllByRole('listitem')).toHaveLength(8)
  })

  it('TestHomePageRequestsTheNextPageWhenTheRowRunsOutOfItems', async () => {
    // Nothing left to scroll, so moving on must ask the API for page 2.
    layOut(400, 200)
    replyWith(
      'get',
      '/media/home',
      makeHomeData({ shelves: [makeShelf({ title: 'Son Filmler', items: [makeMediaItem({ id: 'tmdb:movie:41' })] })] }),
    )
    const search = vi.fn((_call: RecordedCall) => ({
      data: { items: [makeMediaItem({ id: 'tmdb:movie:42', title: 'Sayfa İki' })] },
    }))
    onRoute('get', '/media/search', search)

    renderWithRouter(<HomePage />, '/home')
    const next = await screen.findByRole('button', { name: 'Yeni eklenenler, sonraki öğeler' })
    await userEvent.click(next)

    await waitFor(() => {
      expect(search).toHaveBeenCalledTimes(1)
    })
    const [call] = search.mock.calls[0] as [RecordedCall]
    expect(call.params).toMatchObject({ q: '', page: 2 })
    expect(await screen.findByText('Sayfa İki')).toBeInTheDocument()
  })

  it('TestHomePageFetchesOnceWhileScrollingNearTheEnd', async () => {
    // Touch and trackpad never press the arrow; scrolling has to page too, and a
    // burst of scroll events must not become a burst of requests.
    layOut(400, 600)
    replyWith(
      'get',
      '/media/home',
      makeHomeData({ shelves: [makeShelf({ title: 'Son Filmler', items: [makeMediaItem({ id: 'tmdb:movie:41' })] })] }),
    )
    const page = deferredResponse()
    const search = vi.fn(() => page.promise)
    onRoute('get', '/media/search', search)

    renderWithRouter(<HomePage />, '/home')
    const row = within(await screen.findByRole('region', { name: 'Yeni eklenenler' })).getByRole('list')
    fireEvent.scroll(row)
    fireEvent.scroll(row)
    fireEvent.scroll(row)

    expect(search).toHaveBeenCalledTimes(1)
    await act(async () => {
      page.resolve({ data: { items: [] } })
    })
    fireEvent.scroll(row)
    expect(search).toHaveBeenCalledTimes(1)
  })

  it('TestHomePageRanksTheTopTenInAnOrderedList', async () => {
    const items = Array.from({ length: 14 }, (_, i) => makeMediaItem({ id: `tmdb:movie:${60 + i}`, title: `Sıra ${i + 1}` }))
    replyWith(
      'get',
      '/media/home',
      makeHomeData({ shelves: [makeShelf({ key: 'top_rated', title: 'En Yüksek Puanlılar', variant: 'top10', items })] }),
    )
    renderWithRouter(<HomePage />, '/home')

    const list = within(await screen.findByRole('region', { name: 'En yüksek puanlılar' })).getByRole('list')
    expect(list.tagName).toBe('OL')
    expect(within(list).getAllByRole('listitem')).toHaveLength(10)
  })
})

describe('HomePage addon shelves', () => {
  /**
   * Addon shelves are a SEPARATE array from `shelves[]`, and the link they carry is
   * `/addon/{token}` rather than `/media/{id}`.
   *
   * Both halves are the point. An addon card's id is the addon's (`tt14173636`), not
   * a media id, so a `/media/{id}` href would render a detail page that 404s — the
   * tile-that-goes-nowhere failure this whole route exists to prevent. And folding
   * these rows into `shelves[]` would change which branch an existing client takes,
   * which is why the backend adds a key instead of appending to the array.
   */
  it('TestHomePageRendersAddonShelvesUnderTheExistingRows', async () => {
    replyWith(
      'get',
      '/media/home',
      homeWith({
        addon_shelves: [
          makeAddonShelf({
            key: 'addon:1:top',
            title: 'Katalog Popüler',
            items: [makeAddonCard({ token: 'tok-abc', title: 'Send Help' })],
          }),
        ],
      })
    )

    renderWithRouter(<HomePage />, '/home')

    // The row heading and the card are both present…
    expect(await screen.findByRole('heading', { level: 2, name: 'Katalog Popüler' })).toBeInTheDocument()
    const card = screen.getByRole('link', { name: /Send Help/ })

    // …and the card points at the resolver, not at a detail page.
    expect(card).toHaveAttribute('href', expect.stringContaining('/addon/'))
    expect(card.getAttribute('href')).not.toContain('/media/')
    expect(card.getAttribute('href')).toContain('tok-abc')
  })

  it('TestHomePageIgnoresAnAbsentAddonShelfArray', async () => {
    // A build without addon support sends no key at all. That must render the nine
    // legacy rows and nothing else — not a crash, and not an empty section.
    replyWith('get', '/media/home', homeWith())

    renderWithRouter(<HomePage />, '/home')
    await screen.findByRole('heading', { level: 2, name: 'Yeni eklenenler' })

    expect(screen.queryByRole('link', { name: /addon/i })).toBeNull()
    expect(document.querySelectorAll('a[href*="/addon/"]')).toHaveLength(0)
  })

  it('TestHomePageDropsAnEmptyAddonShelf', async () => {
    // The server drops an empty shelf, and the client must not resurrect one: a
    // heading with no cards under it is worse than one row fewer.
    replyWith(
      'get',
      '/media/home',
      homeWith({ addon_shelves: [makeAddonShelf({ title: 'Boş Raf', items: [] })] })
    )

    renderWithRouter(<HomePage />, '/home')
    await screen.findByRole('heading', { level: 2, name: 'Yeni eklenenler' })

    expect(screen.queryByRole('heading', { level: 2, name: 'Boş Raf' })).toBeNull()
  })

  function replyWithCatalogs() {
    replyWith(
      'get',
      '/media/home',
      homeWith({
        addon_shelves: [
          makeAddonShelf({
            key: 'addon:1:nvk-pop',
            title: '🔥 Şu An Popüler',
            items: [makeAddonCard({ token: 'tok-pop', title: 'Popüler Film' })],
          }),
        ],
        addon_catalogs: [
          {
            key: 'addon:1:nvk-pop',
            manifest_id: '1',
            manifest_label: 'İzlemeli.com Katalog',
            catalog_id: 'nvk-pop',
            type: 'movie',
            name: '🔥 Şu An Popüler',
            via: 'http',
          },
          {
            key: 'addon:1:nvk-aksiyon',
            manifest_id: '1',
            manifest_label: 'İzlemeli.com Katalog',
            catalog_id: 'nvk-aksiyon',
            type: 'movie',
            name: '💥 Aksiyon',
            via: 'http',
          },
        ],
      }),
    )
  }

  it('TestHomePageAddonCatalogPickerLoadsSelectedGenre', async () => {
    replyWithCatalogs()
    const catalogCall = vi.fn((_call: RecordedCall) => ({
      data: {
        shelf: makeAddonShelf({
          key: 'addon:1:nvk-aksiyon',
          title: '💥 Aksiyon',
          items: [makeAddonCard({ token: 'tok-act', title: 'Demir Adam' })],
        }),
        page: 1,
        has_next: false,
        total: 1,
      },
    }))
    onRoute('get', '/media/addon/catalog', catalogCall)

    renderWithRouter(<HomePage />, '/home')

    // In addon mode, featured addon shelves show and TMDB default rows stay hidden.
    expect(await screen.findByRole('heading', { level: 2, name: 'Şu An Popüler' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 2, name: 'Yeni eklenenler' })).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: 'Aksiyon' }))

    expect(await screen.findByRole('link', { name: /Demir Adam/ })).toHaveAttribute('href', '/addon/tok-act')
    expect(catalogCall).toHaveBeenCalledTimes(1)
    const [call] = catalogCall.mock.calls[0] as [RecordedCall]
    expect(call.params).toMatchObject({ manifest_id: '1', catalog_id: 'nvk-aksiyon', type: 'movie', page: 1 })
  })

  it('TestHomePageFindsACatalogInTheIndexAndComesBack', async () => {
    replyWithCatalogs()
    replyWith('get', '/media/addon/catalog', {
      shelf: makeAddonShelf({ items: [makeAddonCard({ token: 'tok-act', title: 'Demir Adam' })] }),
      page: 1,
      has_next: false,
      total: 1,
    })
    const { container } = renderWithRouter(<HomePage />, '/home')

    const opener = await screen.findByRole('button', { name: 'Tüm kataloglar' })
    await userEvent.click(opener)
    const dialog = screen.getByRole('dialog', { name: 'Kataloglar' })
    await userEvent.type(within(dialog).getByRole('searchbox'), 'AKS')
    expect(within(dialog).queryByRole('button', { name: 'Şu An Popüler' })).toBeNull()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Aksiyon' }))

    expect(screen.queryByRole('dialog')).toBeNull()
    expect(opener).toHaveFocus()
    expect(await screen.findByRole('link', { name: /Demir Adam/ })).toBeInTheDocument()
    // The grid takes the shelves' place…
    expect(screen.queryByRole('link', { name: /Popüler Film/ })).toBeNull()
    expect(await axe(container)).toHaveNoViolations()

    // …and gives it back.
    await userEvent.click(screen.getByRole('button', { name: 'Öne çıkanlara dön' }))
    expect(screen.getByRole('link', { name: /Popüler Film/ })).toBeInTheDocument()
  })

  it('TestHomePageClosesTheCatalogIndexOnEscape', async () => {
    replyWithCatalogs()
    renderWithRouter(<HomePage />, '/home')
    const opener = await screen.findByRole('button', { name: 'Tüm kataloglar' })
    await userEvent.click(opener)
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(opener).toHaveFocus()
  })

  it('TestHomePageRetriesAFailedCatalog', async () => {
    replyWithCatalogs()
    replyWithError('get', '/media/addon/catalog', 'boom')
    renderWithRouter(<HomePage />, '/home')
    await userEvent.click(await screen.findByRole('button', { name: 'Aksiyon' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Katalog yüklenemedi')

    replyWith('get', '/media/addon/catalog', {
      shelf: makeAddonShelf({ items: [makeAddonCard({ token: 'tok-act', title: 'Demir Adam' })] }),
      page: 1,
      has_next: false,
      total: 1,
    })
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(await screen.findByRole('link', { name: /Demir Adam/ })).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('TestHomePageAppendsTheNextCatalogPage', async () => {
    replyWithCatalogs()
    onRoute('get', '/media/addon/catalog', (call: RecordedCall) => {
      const page = Number(call.params?.page)
      return {
        data: {
          shelf: makeAddonShelf({ items: [makeAddonCard({ token: `tok-${page}`, title: `Sayfa ${page}` })] }),
          page,
          has_next: page < 2,
          total: 2,
        },
      }
    })
    renderWithRouter(<HomePage />, '/home')
    await userEvent.click(await screen.findByRole('button', { name: 'Aksiyon' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Daha fazla' }))

    expect(await screen.findByRole('link', { name: /Sayfa 2/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Sayfa 1/ })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Daha fazla' })).toBeNull()
  })
})

describe('HomePage hero rotation', () => {
  it('TestHomePageLetsTheViewerChooseTheFeaturedTitle', async () => {
    replyWith('get', '/media/home', homeWith())
    const { container } = renderWithRouter(<HomePage />, '/home')
    await screen.findByRole('heading', { level: 1, name: 'Gölge' })
    expect(screen.getByRole('button', { name: 'Gölge' })).toHaveAttribute('aria-pressed', 'true')

    await userEvent.click(screen.getByRole('button', { name: 'Kırmızı' }))

    expect(screen.getByRole('heading', { level: 1, name: 'Kırmızı' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Filme git' })).toHaveAttribute('href', '/media/tmdb:movie:11?type=movie')
    expect(await axe(container)).toHaveNoViolations()
  })

  it('TestHomePageShowsAnUntranslatedHeroOnlyWhenItIsAllThereIs', async () => {
    const foreign = makeMediaItem({ id: 'tmdb:serie:9', title: '今天是太阳雨', type: 'serie' })
    replyWith('get', '/media/home', homeWith({ hero: { item: foreign, backdrop: '/b.jpg' } }))
    const first = renderWithRouter(<HomePage />, '/home')
    expect(await screen.findByRole('heading', { level: 1, name: 'Kırmızı' })).toBeInTheDocument()
    first.unmount()

    replyWith('get', '/media/home', homeWith({ hero: { item: foreign, backdrop: '/b.jpg' }, shelves: [] }))
    renderWithRouter(<HomePage />, '/home')
    expect(await screen.findByRole('heading', { level: 1, name: '今天是太阳雨' })).toBeInTheDocument()
  })
})
