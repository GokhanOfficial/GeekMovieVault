import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import * as favorites from '../api/favorites'
import { makeFavorite, makeFavorites, makeMediaItem } from '../test/factories'
import { renderWithRouter } from '../test/render'
import FavoritesPage from './FavoritesPage'

afterEach(() => {
  vi.restoreAllMocks()
})

describe('unresolved favourites', () => {
  it('are recognised without reading the stand-in wording', async () => {
    const item = makeMediaItem({ id: 'legacy:7', title: 'Reworded stand-in', year: '', poster: '' })
    vi.spyOn(favorites, 'listFavorites').mockResolvedValue({
      data: makeFavorites({ items: [makeFavorite({ media_id: 'legacy:7', resolved: false, item })], unresolved: 1 }),
    } as never)
    renderWithRouter(<FavoritesPage />, '/favorites')
    await screen.findAllByText('Kayıt #legacy:7')
    expect(screen.queryByText('Reworded stand-in')).toBeNull()
  })
})
