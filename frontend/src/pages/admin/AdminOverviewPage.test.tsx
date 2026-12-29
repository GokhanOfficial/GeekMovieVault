import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import AdminOverviewPage from './AdminOverviewPage'
import { axe } from '../../test/axe'
import { callsTo, deferredResponse, onRoute, replyWith, resetApiMock } from '../../test/apiMock'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const OVERVIEW_URL = '/admin/overview'

function overview(overrides: Record<string, unknown> = {}) {
  return {
    user_count: 2,
    admin_count: 1,
    total_downloads: 7,
    total_downloaded_gb: 3.5,
    total_page_visits: 41,
    active_stream_sessions: 1,
    cache: {},
    user_metrics: [],
    ...overrides,
  }
}

/**
 * `axios.isAxiosError` is a duck-type on `isAxiosError === true`, so this is
 * what the page sees for a real 403/429 without dragging in an adapter.
 */
function httpError(status: number): Error {
  return Object.assign(new Error(`status ${status}`), {
    isAxiosError: true,
    response: { status, data: { detail: 'sunucu cevabı' } },
  })
}

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('AdminOverviewPage', () => {
  it('TestAdminOverviewPageRendersTheMetrics', async () => {
    replyWith('get', OVERVIEW_URL, overview())
    render(<AdminOverviewPage />)

    expect(await screen.findByText('41')).toBeInTheDocument()
    expect(screen.getByText('3,5 GB')).toBeInTheDocument()
    expect(screen.getByText('1 yönetici')).toBeInTheDocument()
  })

  it('TestAdminOverviewPageSaysTheUserHasNoPermissionOnA403', async () => {
    // 401/403 and 5xx were one boolean, so an account without admin rights was
    // told the dashboard "could not be loaded" — a server-side truth they
    // cannot act on, and the opposite of what actually happened.
    onRoute('get', OVERVIEW_URL, () => {
      throw httpError(403)
    })
    render(<AdminOverviewPage />)

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('yönetici yetkisi gerekiyor')
    expect(alert).not.toHaveTextContent('yüklenemedi')
  })

  it('TestAdminOverviewPageTreatsA401TheSameWay', async () => {
    onRoute('get', OVERVIEW_URL, () => {
      throw httpError(401)
    })
    render(<AdminOverviewPage />)

    expect(await screen.findByRole('alert')).toHaveTextContent('yönetici yetkisi gerekiyor')
  })

  it('TestAdminOverviewPageSurvivesAnOverviewWithoutMetrics', async () => {
    // `user_metrics` is optional in practice; a null there used to throw on `.map`.
    onRoute('get', OVERVIEW_URL, () => ({ data: { ...overview(), user_metrics: null } }))
    render(<AdminOverviewPage />)

    expect(await screen.findByText('41')).toBeInTheDocument()
  })

  it('TestAdminOverviewPageCancelsTheOverviewRequestOnUnmount', async () => {
    replyWith('get', OVERVIEW_URL, overview())
    const { unmount } = render(<AdminOverviewPage />)

    expect(await screen.findByText('41')).toBeInTheDocument()
    const call = callsTo(OVERVIEW_URL)[0]
    expect(call?.signal).not.toBeNull()

    unmount()

    expect(call?.signal?.aborted).toBe(true)
  })

  it('TestAdminOverviewPageSaysASummaryFailureIsNotTheEndAndRetries', async () => {
    let fail = true
    onRoute('get', OVERVIEW_URL, () => {
      if (fail) throw httpError(429)
      return { data: overview() }
    })
    render(<AdminOverviewPage />)

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Yönetim özeti yüklenemedi')
    expect(alert).toHaveTextContent('Kullanıcılar ve manifestler bundan etkilenmez')

    fail = false
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(await screen.findByText('41')).toBeInTheDocument()
  })

  it('TestAdminOverviewPageRanksProvidersByTotalTraffic', async () => {
    const metric = (key: string, streamed: number, downloaded: number) => ({
      provider_key: key,
      provider_name: key,
      bytes_streamed: streamed,
      bytes_downloaded: downloaded,
      total_bytes: streamed + downloaded,
      total_gb: 0,
      streamed_gb: 0,
      downloaded_gb: 0,
      play_count: streamed ? 4 : 0,
      download_count: downloaded ? 2 : 0,
      last_used_at: null,
    })
    const rest = Array.from({ length: 10 }, (_, i) => metric(`az${i}`, 10 - i, 0))
    replyWith(
      'get',
      OVERVIEW_URL,
      overview({
        provider_metrics: [metric('Küçük', 1024 ** 2, 0), ...rest, metric('Büyük', 1024 ** 3, 1024 ** 3)],
      }),
    )
    const { container } = render(<AdminOverviewPage />)

    const list = await screen.findByRole('region', { name: 'Sağlayıcı trafiği' })
    const rows = () => within(within(list).getAllByRole('list').slice(-1)[0]).getAllByRole('listitem')
    expect(rows()[0]).toHaveTextContent('Büyük')
    expect(rows()[0]).toHaveTextContent('2 GB')
    expect(rows()[0]).toHaveTextContent('4 oynatma (1 GB), 2 indirme (1 GB)')
    expect(rows()[1]).toHaveTextContent('Küçük')
    expect(rows()[1]).not.toHaveTextContent('indirme')

    // The long tail waits behind one button.
    expect(rows()).toHaveLength(10)
    await userEvent.click(within(list).getByRole('button', { name: '12 sağlayıcının tümünü göster' }))
    expect(rows()).toHaveLength(12)

    expect(await axe(container)).toHaveNoViolations()
  })

  it('TestAdminOverviewPageDoesNotStickOnSkeletonWhenFocusFiresDuringInitialLoad', async () => {
    const first = deferredResponse()
    const second = deferredResponse()
    let call = 0
    onRoute('get', OVERVIEW_URL, () => {
      call += 1
      return call === 1 ? first.promise : second.promise
    })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    render(<AdminOverviewPage />)
    expect(document.querySelector('[aria-busy="true"]')).not.toBeNull()

    // Focus/visibility return while the initial request is still in flight.
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))

    first.resolve({ data: overview() })
    second.resolve({ data: overview() })

    expect(await screen.findByText('41')).toBeInTheDocument()
    expect(document.querySelector('[aria-busy="true"]')).toBeNull()
  })
})
