import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import LivePage from './LivePage'
import { renderWithRouter } from '../test/render'
import { callsTo, replyWith, replyWithError, resetApiMock } from '../test/apiMock'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

/**
 * The real player pulls in ArtPlayer and hls.js, neither of which a jsdom page can
 * run. What this page owns is WHICH source it hands the player and what it does
 * when the player gives up, so the stand-in shows the src and exposes the failure
 * callback as a button.
 */
vi.mock('../components/media/VideoPlayer', () => ({
  default: ({ src, format, title, onError }: { src: string; format: string; title: string; onError?: (m: string) => void }) => (
    <div>
      <p>{`oynatıcı ${title} ${format}`}</p>
      <p data-testid="src">{src}</p>
      <button type="button" onClick={() => onError?.('yayın açılmadı')}>
        yayını bozar
      </button>
    </div>
  ),
}))

const SOURCES = {
  count: 2,
  partial: false,
  missing_providers: [],
  sources: [
    { id: 'live-provider:1080p:aaaaaaaaaaaaaaaa', provider: '5-live-provider', display: 'Canlı TV', quality: '1080p', format: 'hls', lang: '' },
    { id: 'live-provider:720p:bbbbbbbbbbbbbbbb', provider: '5-live-provider', display: 'Yedek', quality: '720p', format: 'hls', lang: '' },
  ],
}

function renderAt(path: string) {
  return renderWithRouter(
    <Routes>
      <Route path="/live/:token" element={<LivePage />} />
      <Route path="/home" element={<div>ana sayfa</div>} />
    </Routes>,
    path,
  )
}

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('LivePage', () => {
  it('TestLivePageAsksForTheChannelsSourcesByToken', async () => {
    replyWith('get', '/addons/tok-live/sources', SOURCES)

    renderAt('/live/tok-live')

    await screen.findByTestId('src')
    const calls = callsTo('/addons/tok-live/sources')
    expect(calls).toHaveLength(1)
  })

  it('TestLivePagePlaysTheBestSourceThroughTheLivePlayRoute', async () => {
    replyWith('get', '/addons/tok-live/sources', SOURCES)

    renderAt('/live/tok-live')

    const src = await screen.findByTestId('src')
    // The identity is the token, not a media id, and the source id is opaque.
    expect(src.textContent).toBe(
      `/api/stream/live/tok-live/play?src=${encodeURIComponent(SOURCES.sources[0].id)}`,
    )
    expect(screen.getByText('oynatıcı Canlı TV hls')).toBeInTheDocument()
  })

  it('TestLivePageFallsThroughToTheNextSourceWhenOneFails', async () => {
    replyWith('get', '/addons/tok-live/sources', SOURCES)
    renderAt('/live/tok-live')
    await screen.findByTestId('src')

    await userEvent.click(screen.getByRole('button', { name: 'yayını bozar' }))

    expect((await screen.findByTestId('src')).textContent).toContain('bbbbbbbbbbbbbbbb')
  })

  it('TestLivePageSaysSoWhenEverySourceFailed', async () => {
    replyWith('get', '/addons/tok-live/sources', SOURCES)
    renderAt('/live/tok-live')
    await screen.findByTestId('src')

    await userEvent.click(screen.getByRole('button', { name: 'yayını bozar' }))
    await userEvent.click(await screen.findByRole('button', { name: 'yayını bozar' }))

    expect(await screen.findByText('Hiçbir kaynak oynatılamadı')).toBeInTheDocument()
    expect(screen.queryByTestId('src')).toBeNull()

    // Picking a source by hand is an explicit retry of it.
    await userEvent.click(screen.getByRole('button', { name: /Yedek/ }))
    expect((await screen.findByTestId('src')).textContent).toContain('bbbbbbbbbbbbbbbb')
  })

  it('TestLivePageSaysSoWhenTheChannelHasNoSource', async () => {
    replyWith('get', '/addons/tok-live/sources', { sources: [], count: 0, partial: false, missing_providers: [] })

    renderAt('/live/tok-live')

    expect(await screen.findByRole('heading', { name: 'Yayın bulunamadı' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Ana sayfaya dön/ })).toHaveAttribute('href', '/home')
  })

  it('TestLivePageReportsATransportFailureAndRetries', async () => {
    replyWithError('get', '/addons/tok-live/sources')
    renderAt('/live/tok-live')
    expect(await screen.findByRole('alert')).toBeInTheDocument()

    replyWith('get', '/addons/tok-live/sources', SOURCES)
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))

    expect(await screen.findByTestId('src')).toBeInTheDocument()
  })
})
