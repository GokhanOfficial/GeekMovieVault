import { afterEach, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import { Route, Routes } from 'react-router-dom'
import LivePage from './LivePage'
import { registerLocale, resetI18n, setLanguage } from '../i18n'
import { act, renderWithRouter } from '../test/render'
import { replyWith, resetApiMock } from '../test/apiMock'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

afterEach(() => {
  resetI18n()
  resetApiMock()
})

it('re-renders the empty channel in another language', async () => {
  replyWith('get', '/addons/tok-live/sources', { count: 0, partial: false, missing_providers: [], sources: [] })
  registerLocale('en', async () => ({ default: { live: { noSourcesTitle: 'No stream found' } } }))
  renderWithRouter(
    <Routes>
      <Route path="/live/:token" element={<LivePage />} />
    </Routes>,
    '/live/tok-live',
  )
  await screen.findByRole('heading', { name: 'Yayın bulunamadı' })

  await act(async () => {
    await setLanguage('en')
  })

  expect(screen.getByRole('heading', { name: 'No stream found' })).toBeInTheDocument()
})
