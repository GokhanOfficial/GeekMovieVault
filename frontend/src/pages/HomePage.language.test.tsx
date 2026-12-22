import { afterEach, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import HomePage from './HomePage'
import { registerLocale, resetI18n, setLanguage } from '../i18n'
import { act, renderWithRouter } from '../test/render'
import { replyWith, resetApiMock } from '../test/apiMock'
import { makeHomeData, makeMediaItem, makeShelf } from '../test/factories'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

afterEach(() => {
  resetI18n()
  resetApiMock()
})

it('re-titles the shelves by key in another language and keeps unknown titles', async () => {
  const items = [makeMediaItem()]
  replyWith(
    'get',
    '/media/home',
    makeHomeData({
      shelves: [
        makeShelf({ key: 'top_rated', title: 'En Yüksek Puanlılar', items }),
        makeShelf({ key: 'operator_pick', title: 'Haftanın seçkisi', items }),
      ],
    }),
  )
  registerLocale('en', async () => ({
    default: { home: { shelf: { top_rated: 'Top rated' }, rail: { next: '{title}: next' } } },
  }))
  renderWithRouter(<HomePage />)
  await screen.findByRole('heading', { name: 'En yüksek puanlılar' })

  await act(async () => {
    await setLanguage('en')
  })

  expect(screen.getByRole('heading', { name: 'Top rated' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Top rated: next' })).toBeInTheDocument()
  expect(screen.getByRole('heading', { name: 'Haftanın seçkisi' })).toBeInTheDocument()
})
