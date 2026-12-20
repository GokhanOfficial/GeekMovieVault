import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation, useParams, useSearchParams } from 'react-router-dom'
import AddonPage from './AddonPage'
import { renderWithRouter } from '../test/render'
import { onRoute, replyWith, replyWithError, resetApiMock, callsTo } from '../test/apiMock'

/**
 * Stand-in for the detail page. It renders the id AND the `?type=` it was asked
 * for, because a redirect that drops the type is the failure mode this route
 * has to avoid: the detail page then guesses, and a series id fetched as a film
 * is a 404 from TMDB.
 */
function DetailStub() {
  const { mediaId = '' } = useParams<{ mediaId: string }>()
  const [params] = useSearchParams()
  return <div>{`detay sayfası ${mediaId} ${params.get('type') ?? 'tip yok'}`}</div>
}

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

/** Stand-in for the live player route; renders what it was handed. */
function LiveStub() {
  const { token = '' } = useParams<{ token: string }>()
  const location = useLocation()
  const title = (location.state as { title?: string } | null)?.title ?? ''
  return <div>{`canlı sayfa ${token} ${title}`}</div>
}

/**
 * The route is exercised through a real `<Routes>` rather than by handing the page
 * its token as a prop, because the token's home is the PATH (`/addon/:token`) and a
 * page that read it any other way would pass a prop-based test while 404ing in the
 * app.
 */
function renderAt(path: string) {
  return renderWithRouter(
    <Routes>
      <Route path="/addon/:token" element={<AddonPage />} />
      <Route path="/media/:mediaId" element={<DetailStub />} />
      <Route path="/live/:token" element={<LiveStub />} />
      <Route path="/home" element={<div>ana sayfa</div>} />
    </Routes>,
    path
  )
}

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('AddonPage', () => {
  it('TestAddonPageNavigatesToTheResolvedMediaID', async () => {
    replyWith('get', '/addons/tok-abc', { media_id: 'tmdb:movie:950028', type: 'movie' })

    renderAt('/addon/tok-abc')

    // The detail page renders, which means the navigate happened — and it carries
    // the id the server resolved, not the card's token.
    expect(await screen.findByText(/detay sayfası tmdb:movie:950028/)).toBeInTheDocument()
  })

  it('TestAddonPageSendsTheTypeWithTheMediaID', async () => {
    // Without `?type=`, the detail page has to guess, and a series id asked for as a
    // film is a 404 from TMDB. The type the catalogue decided is the only thing that
    // knows.
    replyWith('get', '/addons/tok-serie', { media_id: 'tmdb:serie:1396', type: 'serie' })

    renderAt('/addon/tok-serie')

    expect(await screen.findByText(/detay sayfası tmdb:serie:1396 serie/)).toBeInTheDocument()
  })

  it('TestAddonPageSendsALiveChannelToTheLivePlayer', async () => {
    // A live-TV card has no TMDB title, so there is no media id to open. The card's
    // own token is what the player route needs, and the title travels along so the
    // page can name the channel before its sources have loaded.
    replyWith('get', '/addons/tok-live', { type: 'serie', title: 'TRT 1 HD', live: true })

    renderAt('/addon/tok-live')

    expect(await screen.findByText('canlı sayfa tok-live TRT 1 HD')).toBeInTheDocument()
    expect(screen.queryByText(/detay sayfası/)).toBeNull()
  })

  it('TestAddonPageRendersNotFoundOnAddonUnresolved', async () => {
    // The failure this route exists to prevent: a card that resolves to nothing must
    // SAY so. Bouncing silently to the home page, or rendering a blank screen, both
    // look like the click did nothing.
    const err = Object.assign(new Error('404'), {
      response: { status: 404, data: { code: 'addon_unresolved', error: 'Bu başlık TMDB\'de bulunamadı' } },
    })
    onRoute('get', '/addons/tok-missing', () => {
      throw err
    })

    renderAt('/addon/tok-missing')

    expect(await screen.findByRole('heading', { name: "TMDB'de bulunamadı" })).toBeInTheDocument()
    // And a way back, rather than a dead end.
    expect(screen.getByRole('link', { name: /Ana sayfaya dön/ })).toHaveAttribute('href', '/home')
    // It must NOT have bounced to home on its own.
    expect(screen.queryByText('ana sayfa')).toBeNull()
  })

  it('TestAddonPageReportsATransportFailureWithoutClaimingTheTitleIsMissing', async () => {
    // A 404 means "TMDB has no such title"; a 502 or a dead network means "we could
    // not ask". Showing the first for the second sends the viewer looking for a
    // different title.
    replyWithError('get', '/addons/tok-broken')

    renderAt('/addon/tok-broken')

    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: "TMDB'de bulunamadı" })).toBeNull()
  })

  it('TestAddonPageRequestsTheTokenVerbatim', async () => {
    // The token is base64url and travels in a path segment. Anything that mangles it
    // (a query param, a double encode) produces a 400 for a card that is perfectly
    // valid, and the failure looks like a bad card.
    replyWith('get', '/addons/tok_abc-123', { media_id: 'tmdb:movie:603', type: 'movie' })

    renderAt('/addon/tok_abc-123')
    await screen.findByText(/detay sayfası tmdb:movie:603/)

    const calls = callsTo('/addons/tok_abc-123')
    expect(calls).toHaveLength(1)
    expect(calls[0].params).toBeUndefined()
  })

  it('TestAddonPageTreatsA200WithNoMediaIDAsAFailure', async () => {
    // A 200 whose body has no media_id is not a success. Navigating on it would
    // produce `/media/undefined` — the same "goes nowhere" failure in a different
    // dress, and one that renders as a detail page error rather than as this route's
    // honest message.
    replyWith('get', '/addons/tok-empty', {})

    renderAt('/addon/tok-empty')

    // `waitFor`, not a bare query: the navigate would be asynchronous, so asserting
    // synchronously could pass against a page that simply had not redirected yet.
    await waitFor(() => {
      expect(screen.queryByText(/detay sayfası/)).toBeNull()
    })
    expect(await screen.findByRole('alert')).toBeInTheDocument()
  })

  it('TestAddonPageRetriesATransportFailure', async () => {
    replyWithError('get', '/addons/tok-broken')
    renderAt('/addon/tok-broken')
    await screen.findByRole('alert')

    replyWith('get', '/addons/tok-broken', { media_id: 'tmdb:movie:603', type: 'movie' })
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))

    expect(await screen.findByText(/detay sayfası tmdb:movie:603/)).toBeInTheDocument()
  })
})
