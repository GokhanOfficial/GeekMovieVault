import { afterEach, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import BrowsePage from './BrowsePage'
import { registerLocale, resetI18n, setLanguage } from '../i18n'
import { act, renderWithRouter } from '../test/render'
import { replyWith, resetApiMock } from '../test/apiMock'
import { makeBrowseOut, makeGenresOut } from '../test/factories'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

afterEach(() => {
  resetI18n()
  resetApiMock()
})

it('re-words the filters and a stored server notice in another language', async () => {
  replyWith('get', '/media/genres', makeGenresOut())
  replyWith(
    'get',
    '/media/browse',
    makeBrowseOut({ items: [], applied_filters: { ...makeBrowseOut().applied_filters, type: 'movie', limit: 20 } }),
  )
  registerLocale('en', async () => ({
    default: { browse: { limitChanged: 'Page size {applied}, not {requested}.', reset: 'Reset filters' } },
  }))
  renderWithRouter(<BrowsePage />, '/discover?min_vote=7')
  await screen.findByText('Sunucu sayfa boyutunu 24 yerine 20 olarak uyguladı.')

  await act(async () => {
    await setLanguage('en')
  })

  expect(screen.getByText('Page size 20, not 24.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Reset filters' })).toBeInTheDocument()
})
