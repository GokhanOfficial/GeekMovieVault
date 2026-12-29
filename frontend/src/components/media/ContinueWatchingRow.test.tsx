import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithRouter } from '../../test/render'
import { axe } from '../../test/axe'
import { callsTo, deferredResponse, onRoute, replyWith, replyWithError, resetApiMock } from '../../test/apiMock'
import { makeProgressItem } from '../../test/factories'
import ContinueWatchingRow, { ContinueWatchingCard } from './ContinueWatchingRow'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const base = makeProgressItem()

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('ContinueWatchingCard', () => {
  it('shows the episode, the time left and the progress', async () => {
    const { container } = renderWithRouter(<ContinueWatchingCard item={base} onRemove={() => undefined} />)
    expect(screen.getByText('S1 B5')).toBeInTheDocument()
    expect(screen.getByText('47 dk kaldı')).toBeInTheDocument()
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '1')
    expect(screen.getByRole('link')).toHaveAttribute('href', '/media/tmdb:serie:1396?type=serie&season=1&ep=5')
    expect(await axe(container)).toHaveNoViolations()
  })

  it('points a finished episode at the next one, without a full bar', () => {
    renderWithRouter(
      <ContinueWatchingCard item={{ ...base, completed: true, progress_percent: 100, next_season: 2, next_episode: 1 }} />,
    )
    expect(screen.getByText('S2 B1')).toBeInTheDocument()
    expect(screen.getByText('Sonraki bölüm')).toBeInTheDocument()
    expect(screen.queryByRole('progressbar')).toBeNull()
    expect(screen.getByRole('link')).toHaveAttribute('href', '/media/tmdb:serie:1396?type=serie&season=2&ep=1')
  })

  it('does not label a film as an episode', () => {
    renderWithRouter(<ContinueWatchingCard item={{ ...base, media_id: 'tmdb:movie:1', media_type: 'movie', season: 0, episode: 0 }} />)
    expect(screen.queryByText(/^S\d/)).toBeNull()
    expect(screen.queryByText('Film')).toBeNull()
  })
})

describe('ContinueWatchingRow lifecycle', () => {
  it('fetches items on mount, removes on click, and keeps the row intact if delete fails', async () => {
    const second = makeProgressItem({ media_id: 'tmdb:movie:603', media_type: 'movie', season: 0, episode: 0, title: 'The Matrix' })
    replyWith('get', '/user/continue-watching', { items: [base, second] })
    replyWith('delete', `/user/progress/${encodeURIComponent(base.media_id)}`, { ok: true })
    replyWithError('delete', `/user/progress/${encodeURIComponent(second.media_id)}`, 'boom')

    renderWithRouter(<ContinueWatchingRow limit={8} />)

    expect(await screen.findByText('Breaking Bad')).toBeInTheDocument()
    expect(screen.getByText('The Matrix')).toBeInTheDocument()
    expect(callsTo('/user/continue-watching')[0]?.params).toEqual({ limit: 8 })

    await userEvent.click(screen.getByRole('button', { name: 'Breaking Bad — devam et listesinden çıkar' }))
    await waitFor(() => expect(screen.queryByText('Breaking Bad')).toBeNull())

    // Failed delete keeps the item rendered and re-enables the button.
    const matrixRemove = screen.getByRole('button', { name: 'The Matrix — devam et listesinden çıkar' })
    await userEvent.click(matrixRemove)
    await waitFor(() => expect(matrixRemove).toBeEnabled())
    expect(screen.getByText('The Matrix')).toBeInTheDocument()
  })

  it('aborts the in-flight request on unmount and renders nothing when fetch fails', async () => {
    const pending = deferredResponse()
    onRoute('get', '/user/continue-watching', () => pending.promise)
    const { unmount } = renderWithRouter(<ContinueWatchingRow />)
    unmount()
    expect(callsTo('/user/continue-watching')[0]?.signal?.aborted).toBe(true)
    pending.resolve({ data: { items: [base] } })

    resetApiMock()
    replyWithError('get', '/user/continue-watching', 'offline')
    const { container } = renderWithRouter(<ContinueWatchingRow />)
    await waitFor(() => expect(callsTo('/user/continue-watching')).toHaveLength(1))
    expect(container).toBeEmptyDOMElement()
  })

  it('refreshes silently when returning to a hidden tab', async () => {
    const added = makeProgressItem({ media_id: 'tmdb:movie:777', media_type: 'movie', season: 0, episode: 0, title: 'Arrived Later' })
    let step = 0
    onRoute('get', '/user/continue-watching', () => {
      step += 1
      return { data: { items: step === 1 ? [base] : [added, base] } }
    })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    renderWithRouter(<ContinueWatchingRow />)
    expect(await screen.findByText('Breaking Bad')).toBeInTheDocument()
    expect(screen.queryByText('Arrived Later')).toBeNull()

    // Simulate switching away and coming back 2 seconds later.
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))

    expect(await screen.findByText('Arrived Later')).toBeInTheDocument()
    expect(callsTo('/user/continue-watching')).toHaveLength(2)
  })

  it('does not let a delayed focus refresh resurrect a deleted item', async () => {
    const second = makeProgressItem({ media_id: 'tmdb:movie:603', media_type: 'movie', season: 0, episode: 0, title: 'The Matrix' })
    const focusRefresh = deferredResponse()
    let getCount = 0
    onRoute('get', '/user/continue-watching', () => {
      getCount += 1
      if (getCount === 1) return { data: { items: [base, second] } }
      return focusRefresh.promise
    })
    replyWith('delete', `/user/progress/${encodeURIComponent(base.media_id)}`, { ok: true })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    renderWithRouter(<ContinueWatchingRow />)
    expect(await screen.findByText('Breaking Bad')).toBeInTheDocument()
    expect(screen.getByText('The Matrix')).toBeInTheDocument()

    // Trigger a silent focus refresh that stays in flight while the user deletes Breaking Bad.
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => expect(callsTo('/user/continue-watching')).toHaveLength(2))

    await userEvent.click(screen.getByRole('button', { name: 'Breaking Bad — devam et listesinden çıkar' }))
    await waitFor(() => expect(screen.queryByText('Breaking Bad')).toBeNull())

    // The stale pre-delete focus response arrives late: Breaking Bad must stay gone.
    await act(async () => {
      focusRefresh.resolve({ data: { items: [base, second] } })
      await Promise.resolve()
    })

    expect(screen.queryByText('Breaking Bad')).toBeNull()
    expect(screen.getByText('The Matrix')).toBeInTheDocument()
  })
})
