import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router-dom'
import LibraryPage from './LibraryPage'
import { callsTo, deferredResponse, onRoute, replyWith, replyWithError, resetApiMock } from '../test/apiMock'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

function Where() {
  const { search } = useLocation()
  return <output data-testid="where">{search}</output>
}

function renderLibrary(initialEntry = '/library') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <LibraryPage />
      <Where />
    </MemoryRouter>,
  )
}

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('LibraryPage', () => {
  it('renders Continue Watching by default with badges, remaining time, next-episode links, and remove action', async () => {
    replyWith('get', '/user/continue-watching', {
      items: [
        {
          media_id: 'tmdb:movie:603',
          media_type: 'movie',
          season: 0,
          episode: 0,
          position_seconds: 3600,
          duration_seconds: 5040,
          progress_percent: 71,
          completed: false,
          title: 'The Matrix',
          poster: '/matrix.jpg',
          backdrop: '/matrix-bg.jpg',
          updated_at: '2026-11-25T10:00:00Z',
        },
        {
          media_id: 'tmdb:serie:1396',
          media_type: 'serie',
          season: 1,
          episode: 3,
          position_seconds: 2800,
          duration_seconds: 2900,
          progress_percent: 96,
          completed: true,
          title: 'Breaking Bad',
          poster: '/bb.jpg',
          backdrop: '/bb-bg.jpg',
          updated_at: '2026-11-25T11:00:00Z',
          next_season: 1,
          next_episode: 4,
        },
      ],
    })
    replyWith('delete', `/user/progress/${encodeURIComponent('tmdb:movie:603')}`, { ok: true, deleted: 1 })

    renderLibrary()

    expect(await screen.findByText('The Matrix')).toBeInTheDocument()
    expect(screen.getByText('24 dk kaldı')).toBeInTheDocument()
    expect(screen.getByText('Breaking Bad')).toBeInTheDocument()
    expect(screen.getByText('S1 B4')).toBeInTheDocument()
    expect(screen.getByText('Sonraki bölüm')).toBeInTheDocument()

    // Next-episode link points to S1E4 directly.
    const bbLink = screen.getByRole('link', { name: /Breaking Bad/ })
    expect(bbLink).toHaveAttribute('href', '/media/tmdb:serie:1396?type=serie&season=1&ep=4')

    // Link to /settings integration page is always available.
    const settingsLink = screen.getByRole('link', { name: /Trakt, SIMKL ve MDBList eşitlemesi/ })
    expect(settingsLink).toHaveAttribute('href', '/settings')

    // Remove item from Continue Watching.
    await userEvent.click(screen.getByRole('button', { name: 'The Matrix — devam et listesinden çıkar' }))
    await waitFor(() => {
      expect(callsTo(`/user/progress/${encodeURIComponent('tmdb:movie:603')}`)).toHaveLength(1)
    })
    expect(screen.queryByText('The Matrix')).toBeNull()
  })

  it('switches to Watchlist and Watched tabs and removes a Watchlist item', async () => {
    replyWith('get', '/user/continue-watching', { items: [] })
    replyWith('get', '/user/lists/watchlist/items', {
      list: {
        id: 1,
        slug: 'watchlist',
        name: 'Watchlist',
        kind: 'watchlist',
        source: 'local',
        item_count: 1,
        created_at: '2026-11-25T10:00:00Z',
        updated_at: '2026-11-25T10:00:00Z',
      },
      items: [
        {
          media_id: 'tmdb:movie:157336',
          media_type: 'movie',
          title: 'Interstellar',
          poster: '/interstellar.jpg',
          year: '2014',
          vote_average: 8.6,
          added_at: '2026-11-25T10:00:00Z',
        },
      ],
    })
    replyWith('delete', `/user/lists/watchlist/items/${encodeURIComponent('tmdb:movie:157336')}`, { ok: true })
    replyWith('get', '/user/lists/watched/items', {
      list: null,
      items: [
        {
          media_id: 'tmdb:movie:27205',
          media_type: 'movie',
          title: 'Inception',
          poster: '/inception.jpg',
          year: '2010',
          vote_average: 8.4,
          added_at: '2026-11-25T10:00:00Z',
        },
      ],
    })

    renderLibrary()
    await screen.findByText(/Yarım kalan bir şey yok/)

    await userEvent.click(screen.getByRole('tab', { name: /^Daha sonra izle/ }))
    expect(await screen.findByText('Interstellar')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Interstellar — daha sonra izle listesinden çıkar' }))
    await waitFor(() => {
      expect(callsTo(`/user/lists/watchlist/items/${encodeURIComponent('tmdb:movie:157336')}`)).toHaveLength(1)
    })
    expect(screen.queryByText('Interstellar')).toBeNull()

    await userEvent.click(screen.getByRole('tab', { name: /^İzlenenler/ }))
    expect(await screen.findByText('Inception')).toBeInTheDocument()
  })

  it('manages Collections (source badges, create local collection, open items, delete local collection) and Favorites tab', async () => {
    replyWith('get', '/user/continue-watching', { items: [] })
    replyWith('get', '/user/lists', {
      lists: [
        {
          id: 1,
          slug: 'watchlist',
          name: 'Watchlist',
          kind: 'watchlist',
          source: 'local',
          item_count: 0,
          created_at: '2026-11-25T10:00:00Z',
          updated_at: '2026-11-25T10:00:00Z',
        },
        {
          id: 10,
          slug: 'sci-fi',
          name: 'Bilim Kurgu',
          kind: 'collection',
          source: 'local',
          item_count: 1,
          created_at: '2026-11-25T10:00:00Z',
          updated_at: '2026-11-25T10:00:00Z',
        },
        {
          id: 11,
          slug: 'top-mdb',
          name: 'MDBList Top 50',
          kind: 'collection',
          source: 'mdblist',
          item_count: 50,
          created_at: '2026-11-25T10:00:00Z',
          updated_at: '2026-11-25T10:00:00Z',
        },
      ],
    })
    replyWith('post', '/user/lists', {
      list: {
        id: 12,
        slug: 'klasikler',
        name: 'Klasikler',
        kind: 'collection',
        source: 'local',
        item_count: 0,
        created_at: '2026-11-25T12:00:00Z',
        updated_at: '2026-11-25T12:00:00Z',
      },
    })
    replyWith('get', '/user/lists/10/items', {
      list: {
        id: 10,
        slug: 'sci-fi',
        name: 'Bilim Kurgu',
        kind: 'collection',
        source: 'local',
        item_count: 1,
        created_at: '2026-11-25T10:00:00Z',
        updated_at: '2026-11-25T10:00:00Z',
      },
      items: [
        {
          media_id: 'tmdb:movie:78',
          media_type: 'movie',
          title: 'Blade Runner',
          poster: '/br.jpg',
          year: '1982',
          vote_average: 8.1,
          added_at: '2026-11-25T10:00:00Z',
        },
      ],
    })
    replyWith('delete', '/user/lists/12', { ok: true })
    replyWith('get', '/favorites', {
      items: [
        {
          id: 1,
          user_id: 1,
          media_id: 'tmdb:anime:85937',
          media_type: 'anime',
          created_at: '2026-11-25T10:00:00Z',
          resolved: true,
          genres: [],
          item: {
            id: 'tmdb:anime:85937',
            title: 'Demon Slayer',
            type: 'anime',
            year: '2019',
            poster: '/ds.jpg',
            backdrop: '',
            overview: '',
            vote_average: 8.7,
            release_date: '',
            original_title: '',
            genre_ids: [],
            genres: [],
            runtime: 24,
          },
        },
      ],
      counts: {},
      total: 1,
      counted: 1,
      sort: 'created_at',
      type: '',
      upstream_calls: 0,
      unresolved: 0,
      degraded: false,
    })

    renderLibrary()
    await screen.findByText(/Yarım kalan bir şey yok/)

    await userEvent.click(screen.getByRole('tab', { name: /^Koleksiyonlar/ }))
    expect(await screen.findByText('Bilim Kurgu')).toBeInTheDocument()
    expect(screen.getByText('MDBList Top 50')).toBeInTheDocument()
    expect(screen.getByText('Yerel')).toBeInTheDocument()
    expect(screen.getByText('MDBList')).toBeInTheDocument()

    // Create a new local collection.
    await userEvent.click(screen.getByRole('button', { name: 'Yeni koleksiyon' }))
    expect(screen.getByLabelText('Yeni koleksiyon adı')).toHaveFocus()
    await userEvent.type(screen.getByLabelText('Yeni koleksiyon adı'), 'Klasikler')
    await userEvent.click(screen.getByRole('button', { name: 'Oluştur' }))
    expect(await screen.findByText('Klasikler')).toBeInTheDocument()
    expect(callsTo('/user/lists').filter((c) => c.method === 'post')[0]?.body).toEqual({ name: 'Klasikler' })

    // Delete the newly created local collection.
    await userEvent.click(screen.getByRole('button', { name: 'Klasikler koleksiyonunu sil' }))
    expect(callsTo('/user/lists/12').filter((c) => c.method === 'delete')).toHaveLength(0)
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Koleksiyonu sil' }))
    await waitFor(() => {
      expect(callsTo('/user/lists/12').filter((c) => c.method === 'delete')).toHaveLength(1)
    })
    expect(screen.queryByText('Klasikler')).toBeNull()

    // Open a collection to load its items.
    await userEvent.click(screen.getByText('Bilim Kurgu'))
    expect(await screen.findByText('Blade Runner')).toBeInTheDocument()

    // Switch to Favorites tab.
    await userEvent.click(screen.getByRole('tab', { name: /^Favoriler/ }))
    expect(await screen.findByText('Demon Slayer')).toBeInTheDocument()
  })
})

function makeList(id: number, overrides: Record<string, unknown> = {}) {
  return {
    id,
    slug: `liste-${id}`,
    name: `Liste ${id}`,
    kind: 'collection',
    source: 'local',
    item_count: 2,
    created_at: '2026-11-25T10:00:00Z',
    updated_at: '2026-11-25T10:00:00Z',
    ...overrides,
  }
}

function makeRow(id: number) {
  return {
    media_id: `tmdb:movie:${id}`,
    media_type: 'movie',
    title: `Film ${id}`,
    poster: `/p${id}.jpg`,
    year: '2001',
    vote_average: 7,
    added_at: '2026-11-25T10:00:00Z',
  }
}

describe('LibraryPage tabs', () => {
  it('follows the URL, and writes it', async () => {
    replyWith('get', '/user/lists/watched/items', { list: null, items: [makeRow(1)] })
    replyWith('get', '/user/lists/watchlist/items', { list: null, items: [makeRow(2)] })
    renderLibrary('/library?tab=watched')

    expect(await screen.findByText('Film 1')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: /^İzlenenler/ })).toHaveAttribute('aria-selected', 'true')

    await userEvent.click(screen.getByRole('tab', { name: /^Daha sonra izle/ }))
    expect(await screen.findByText('Film 2')).toBeInTheDocument()
    expect(screen.getByTestId('where')).toHaveTextContent('?tab=watchlist')
  })

  it('moves between tabs with the arrow keys, and only the open one is a tab stop', async () => {
    replyWith('get', '/user/continue-watching', { items: [] })
    replyWith('get', '/user/lists/watchlist/items', { list: null, items: [] })
    replyWith('get', '/favorites', { items: [], counts: {}, total: 0, unresolved: 0 })
    renderLibrary()
    const tabs = screen.getAllByRole('tab')
    expect(tabs.map((tab) => tab.tabIndex)).toEqual([0, -1, -1, -1, -1])

    tabs[0].focus()
    await userEvent.keyboard('{ArrowRight}')
    expect(tabs[1]).toHaveFocus()
    expect(tabs[1]).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('tabpanel')).toHaveAttribute('aria-labelledby', tabs[1].id)

    await userEvent.keyboard('{End}')
    expect(tabs[4]).toHaveFocus()
    await userEvent.keyboard('{ArrowRight}')
    expect(tabs[0]).toHaveFocus()
    expect(screen.getByTestId('where')).toBeEmptyDOMElement()
  })

  it('counts the tabs the list summary knows about, and leaves the rest bare', async () => {
    replyWith('get', '/user/continue-watching', { items: [] })
    replyWith('get', '/user/lists', {
      lists: [
        makeList(1, { kind: 'watchlist', item_count: 18 }),
        makeList(2, { kind: 'watched', item_count: 28 }),
        makeList(3),
      ],
    })
    renderLibrary()

    expect(await screen.findByRole('tab', { name: 'Daha sonra izle 18' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'İzlenenler 28' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Koleksiyonlar 1' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Favoriler' })).toBeInTheDocument()
  })

  it('offers a retry when a tab fails', async () => {
    replyWithError('get', '/user/lists/watched/items', 'boom')
    renderLibrary('/library?tab=watched')
    const retry = within(await screen.findByRole('alert')).getByRole('button', { name: 'Tekrar dene' })

    replyWith('get', '/user/lists/watched/items', { list: null, items: [makeRow(1)] })
    await userEvent.click(retry)
    expect(await screen.findByText('Film 1')).toBeInTheDocument()
  })

  it('has no axe violations', async () => {
    const { axe } = await import('../test/axe')
    replyWith('get', '/user/lists', { lists: [makeList(3), makeList(4, { source: 'trakt', item_count: 0 })] })
    replyWith('get', '/user/lists/3/items', { list: makeList(3), items: [makeRow(1)] })
    const { container } = renderLibrary('/library?tab=collections')
    await screen.findByText('Liste 4')

    expect(await axe(container)).toHaveNoViolations()
  })
})

describe('LibraryPage favourites tab', () => {
  it('confirms before removing, like the favourites page it embeds', async () => {
    replyWith('get', '/favorites', {
      items: [
        {
          id: 1,
          user_id: 1,
          media_id: 'tmdb:movie:5',
          media_type: 'movie',
          created_at: '2026-11-25T10:00:00Z',
          resolved: true,
          genres: [],
          item: { ...makeRow(5), id: 'tmdb:movie:5', type: 'movie' },
        },
      ],
      counts: {},
      total: 1,
      unresolved: 0,
    })
    replyWith('delete', '/favorites/tmdb:movie:5/movie', { ok: true })
    renderLibrary('/library?tab=favorites')

    expect(await screen.findByRole('tab', { name: 'Favoriler 1' })).toBeInTheDocument()
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1)
    await userEvent.click(screen.getByRole('button', { name: 'Film 5 — favorilerden çıkar' }))
    expect(callsTo('/favorites/tmdb:movie:5/movie')).toHaveLength(0)
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Kaldır' }))

    expect(await screen.findByText('Henüz favori eklemedin')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Favoriler 0' })).toBeInTheDocument()
    expect(callsTo('/favorites')).toHaveLength(1)
  })
})

describe('LibraryPage collections', () => {
  it('opens a collection from its own URL and offers removal only on local ones', async () => {
    replyWith('get', '/user/lists', { lists: [makeList(3, { source: 'trakt' })] })
    replyWith('get', '/user/lists/3/items', { list: makeList(3, { source: 'trakt' }), items: [makeRow(1)] })
    renderLibrary('/library?tab=collections&list=3')

    expect(await screen.findByRole('heading', { level: 2, name: 'Liste 3' })).toBeInTheDocument()
    expect(await screen.findByText('Film 1')).toBeInTheDocument()
    expect(screen.getByText('Trakt')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /koleksiyonundan çıkar/ })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Koleksiyonu sil' })).toBeNull()

    await userEvent.click(screen.getByRole('link', { name: 'Tüm koleksiyonlar' }))
    expect(await screen.findByRole('link', { name: 'Liste 3, 2 içerik' })).toBeInTheDocument()
  })

  it('removes an item and keeps the tile count in step', async () => {
    replyWith('get', '/user/lists', { lists: [makeList(3)] })
    replyWith('get', '/user/lists/3/items', { list: makeList(3), items: [makeRow(1), makeRow(2)] })
    replyWith('delete', `/user/lists/3/items/${encodeURIComponent('tmdb:movie:1')}`, { ok: true })
    renderLibrary('/library?tab=collections&list=3')

    await userEvent.click(await screen.findByRole('button', { name: 'Film 1 — Liste 3 koleksiyonundan çıkar' }))
    await waitFor(() => expect(screen.queryByText('Film 1')).toBeNull())
    await userEvent.click(screen.getByRole('link', { name: 'Tüm koleksiyonlar' }))
    expect(await screen.findByRole('link', { name: 'Liste 3, 1 içerik' })).toBeInTheDocument()
  })

  it('previews a bounded number of collections and asks for each once', async () => {
    // There is no preview endpoint: without the cap, fifty synced lists would be
    // fifty full item requests on one tab press.
    const lists = Array.from({ length: 30 }, (_, i) => makeList(i + 1, { item_count: i === 0 ? 0 : 5 }))
    replyWith('get', '/user/lists', { lists })
    for (const list of lists) replyWith('get', `/user/lists/${list.id}/items`, { list, items: [makeRow(list.id)] })
    renderLibrary('/library?tab=collections')
    await screen.findByText('Liste 30')

    await waitFor(() => expect(callsTo('/user/lists/13/items')).toHaveLength(1))
    const asked = lists.filter((list) => callsTo(`/user/lists/${list.id}/items`).length > 0)
    expect(asked).toHaveLength(12)
    expect(callsTo('/user/lists/1/items')).toHaveLength(0)
    for (const list of asked) expect(callsTo(`/user/lists/${list.id}/items`)).toHaveLength(1)
  })

  it('stops previewing when the tab is left', async () => {
    const signals: Array<{ aborted: boolean }> = []
    replyWith('get', '/user/lists', { lists: [makeList(3)] })
    replyWith('get', '/user/continue-watching', { items: [] })
    onRoute('get', '/user/lists/3/items', (call) => {
      if (call.signal) signals.push(call.signal as { aborted: boolean })
      return new Promise(() => undefined)
    })
    renderLibrary('/library?tab=collections')
    await waitFor(() => expect(signals).toHaveLength(1))

    await userEvent.click(screen.getByRole('tab', { name: /^Devam et/ }))
    expect(signals[0].aborted).toBe(true)
  })

  it('keeps the dialog open and says why when a collection cannot be created', async () => {
    replyWith('get', '/user/lists', { lists: [] })
    replyWithError('post', '/user/lists', 'boom')
    renderLibrary('/library?tab=collections')

    await userEvent.click(await screen.findByRole('button', { name: 'Yeni koleksiyon' }))
    await userEvent.type(screen.getByLabelText('Yeni koleksiyon adı'), 'Klasikler{Enter}')
    expect(await within(screen.getByRole('dialog')).findByRole('alert')).toHaveTextContent('Koleksiyon oluşturulamadı')
    expect(screen.getByLabelText('Yeni koleksiyon adı')).toHaveValue('Klasikler')
  })

  it('does not stick on collection skeleton when focus fires during initial collection load', async () => {
    replyWith('get', '/user/lists', { lists: [makeList(3)] })
    const first = deferredResponse()
    const second = deferredResponse()
    let step = 0
    onRoute('get', '/user/lists/3/items', () => {
      step += 1
      return step === 1 ? first.promise : second.promise
    })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    renderLibrary('/library?tab=collections&list=3')

    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))

    const payload = { data: { list: makeList(3), items: [makeRow(1)] } }
    first.resolve(payload)
    second.resolve(payload)

    expect(await screen.findByText('Film 1')).toBeInTheDocument()
  })

  it('does not let a delayed focus refresh resurrect a removed watchlist item', async () => {
    const staleRefresh = deferredResponse()
    let step = 0
    replyWith('get', '/user/lists', { lists: [] })
    onRoute('get', '/user/lists/watchlist/items', () => {
      step += 1
      if (step === 1) return { data: { list: null, items: [makeRow(1), makeRow(2)] } }
      return staleRefresh.promise
    })
    replyWith('delete', `/user/lists/watchlist/items/${encodeURIComponent('tmdb:movie:1')}`, { ok: true })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    renderLibrary('/library?tab=watchlist')
    expect(await screen.findByText('Film 1')).toBeInTheDocument()
    expect(screen.getByText('Film 2')).toBeInTheDocument()

    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => expect(callsTo('/user/lists/watchlist/items')).toHaveLength(2))

    await userEvent.click(screen.getByRole('button', { name: 'Film 1 — daha sonra izle listesinden çıkar' }))
    await waitFor(() => expect(screen.queryByText('Film 1')).toBeNull())

    await act(async () => {
      staleRefresh.resolve({ data: { list: null, items: [makeRow(1), makeRow(2)] } })
      await Promise.resolve()
    })

    expect(screen.queryByText('Film 1')).toBeNull()
    expect(screen.getByText('Film 2')).toBeInTheDocument()
  })
})
