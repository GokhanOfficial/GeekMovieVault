import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router-dom'
import SearchPalette from './SearchPalette'
import { axe } from '../../test/axe'
import { act, renderWithRouter } from '../../test/render'
import { callsTo, deferredResponse, onRoute, replyWithError, resetApiMock } from '../../test/apiMock'
import { makeMediaItem, makeSearchOut } from '../../test/factories'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const SEARCH_URL = '/media/search'

function Where() {
  const { pathname, search } = useLocation()
  return <output data-testid="where">{pathname + search}</output>
}

function renderPalette(onClose = vi.fn()) {
  renderWithRouter(
    <>
      <SearchPalette open onClose={onClose} />
      <Routes>
        <Route path="*" element={<Where />} />
      </Routes>
    </>,
  )
  return onClose
}

beforeEach(() => {
  resetApiMock()
  localStorage.clear()
})

describe('SearchPalette', () => {
  it('TestSearchPaletteOpensTheHighlightedTitleAndRemembersTheTerm', async () => {
    onRoute('get', SEARCH_URL, () => ({
      data: makeSearchOut({
        items: [
          makeMediaItem({ id: 'tmdb:movie:1', title: 'Dune', year: '1984', vote_average: 6.2 }),
          makeMediaItem({ id: 'tmdb:movie:2', title: 'Dune: Çöl Gezegeni', year: '2021', vote_average: 7.8 }),
        ],
      }),
    }))
    const onClose = renderPalette()
    await userEvent.type(screen.getByRole('combobox'), 'dune')
    const option = await screen.findByRole('option', { name: /Çöl Gezegeni/ })
    expect(option).toHaveTextContent('2021')
    expect(option).toHaveTextContent('7.8')

    await userEvent.keyboard('{ArrowDown}')
    expect(option).toHaveAttribute('aria-selected', 'true')
    await userEvent.keyboard('{Enter}')

    expect(onClose).toHaveBeenCalled()
    expect(screen.getByTestId('where')).toHaveTextContent('/media/tmdb:movie:2?type=movie')
    expect(localStorage.getItem('recent-searches')).toBe('["dune"]')
  })

  it('TestSearchPaletteLastRowLeadsToTheResultPage', async () => {
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [makeMediaItem({ title: 'Dune' })] }) }))
    renderPalette()
    await userEvent.type(screen.getByRole('combobox'), 'dune')
    await userEvent.click(await screen.findByRole('option', { name: '“dune” için tüm sonuçları göster' }))

    expect(screen.getByTestId('where')).toHaveTextContent('/search?q=dune')
  })

  it('TestSearchPaletteRepeatsARecentSearch', async () => {
    localStorage.setItem('recent-searches', JSON.stringify(['matrix', 'dark']))
    onRoute('get', SEARCH_URL, () => ({ data: makeSearchOut({ items: [makeMediaItem({ title: 'Dark' })] }) }))
    renderPalette()
    expect(screen.getByRole('listbox', { name: 'Son aramalar' })).toBeInTheDocument()

    await userEvent.keyboard('{ArrowDown}{Enter}')
    expect(screen.getByRole('combobox')).toHaveValue('dark')
    await waitFor(() => expect(callsTo(SEARCH_URL)[0]?.params?.q).toBe('dark'))
    expect(screen.getByRole('listbox', { name: 'Sonuçlar' })).toBeInTheDocument()
  })

  it('TestSearchPaletteClearsRecentSearches', async () => {
    localStorage.setItem('recent-searches', JSON.stringify(['matrix']))
    renderPalette()
    await userEvent.click(screen.getByRole('option', { name: 'Son aramaları temizle' }))

    expect(screen.queryByRole('listbox')).toBeNull()
    expect(localStorage.getItem('recent-searches')).toBeNull()
  })

  it('TestSearchPaletteSaysSoWhenTheSearchFails', async () => {
    replyWithError('get', SEARCH_URL, 'boom')
    renderPalette()
    await userEvent.type(screen.getByRole('combobox'), 'dune')

    expect(await screen.findByRole('option', { name: /Arama yapılamadı/ })).toBeInTheDocument()
  })

  it('TestSearchPaletteHasNoAxeViolations', async () => {
    localStorage.setItem('recent-searches', JSON.stringify(['matrix']))
    renderPalette()

    expect(await axe(screen.getByRole('dialog'))).toHaveNoViolations()
  })

  it('TestSearchPaletteEnterDuringDebounceSearchesNewTermInsteadOfOpeningStaleResult', async () => {
    onRoute('get', SEARCH_URL, (call) => ({
      data: makeSearchOut({
        items:
          call.params?.q === 'dune'
            ? [makeMediaItem({ id: 'tmdb:movie:1', title: 'Dune' })]
            : [makeMediaItem({ id: 'tmdb:movie:2', title: 'Matrix' })],
      }),
    }))
    renderPalette()
    const input = screen.getByRole('combobox')
    await userEvent.type(input, 'dune')
    await screen.findByRole('option', { name: /Dune/ })

    // Append to the query (never clearing below 2 chars) and press Enter before the 220ms debounce fires.
    await userEvent.type(input, '2{Enter}')

    expect(screen.getByTestId('where')).toHaveTextContent('/search?q=dune2')
  })

  it('TestSearchPaletteDropsOutOfOrderResponse', async () => {
    const first = deferredResponse()
    const second = deferredResponse()
    onRoute('get', SEARCH_URL, (call) => {
      if (call.params?.q === 'first') return first.promise
      if (call.params?.q === 'second') return second.promise
      return { data: makeSearchOut({ items: [] }) }
    })

    renderPalette()
    const input = screen.getByRole('combobox')
    await userEvent.type(input, 'first')
    await waitFor(() => expect(callsTo(SEARCH_URL)).toHaveLength(1))

    await userEvent.clear(input)
    await userEvent.type(input, 'second')
    await waitFor(() => expect(callsTo(SEARCH_URL)).toHaveLength(2))

    await act(async () => {
      second.resolve({ data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:2', title: 'Second Hit' })] }) })
    })
    expect(await screen.findByRole('option', { name: /Second Hit/ })).toBeInTheDocument()

    await act(async () => {
      first.resolve({ data: makeSearchOut({ items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'First Hit' })] }) })
    })
    expect(screen.queryByRole('option', { name: /First Hit/ })).toBeNull()
    expect(screen.getByRole('option', { name: /Second Hit/ })).toBeInTheDocument()
  })
})
