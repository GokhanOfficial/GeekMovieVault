import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { axe } from '../../test/axe'
import { onRoute, replyWith, resetApiMock } from '../../test/apiMock'
import type { ProviderScore } from '../../api/admin'
import AdminOverviewPage from '../../pages/admin/AdminOverviewPage'
import { ProviderScores } from './ProviderScores'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

/**
 * A row with defaults that render compactly: no attempts means no counts line,
 * no last_attempt_at means no relative-time line. Every probe overrides the
 * fields it is asserting on.
 */
function score(overrides: Partial<ProviderScore> = {}): ProviderScore {
  return {
    provider_key: 'x',
    provider_name: 'X',
    media_type: 'movie',
    score: 0,
    ewma_hit: 0,
    ewma_latency_ms: 0,
    attempts: 0,
    successes: 0,
    empties: 0,
    timeouts: 0,
    failures: 0,
    status: 'active',
    last_attempt_at: null,
    ...overrides,
  }
}

/** The rows of the rendered list, in display order. */
function scoreRows() {
  const section = screen.getByRole('region', { name: 'Sağlayıcı skorları' })
  return within(section).getAllByRole('listitem')
}

describe('ProviderScores', () => {
  beforeEach(() => {
    resetApiMock()
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('TestProviderScoresRanksByScoreAndRendersTheNumbersAndBadges', async () => {
    const { container } = render(
      <ProviderScores
        scores={[
          score({ provider_key: 'c', provider_name: 'AnimeKanıtı', media_type: 'anime', score: 9, ewma_hit: 0.25, ewma_latency_ms: 300, status: 'dead' }),
          score({ provider_key: 'a', provider_name: 'FilmKanıtı', media_type: 'movie', score: 92.5, ewma_hit: 0.83, ewma_latency_ms: 850, status: 'active' }),
          score({ provider_key: 'b', provider_name: 'DiziKanıtı', media_type: 'series', score: 50, ewma_hit: 0.5, ewma_latency_ms: 1234, status: 'explore' }),
        ]}
      />,
    )

    // Passed in worst-first: the order on screen is the score's, not the caller's.
    const rows = scoreRows()
    expect(rows).toHaveLength(3)
    expect(rows[0]).toHaveTextContent('FilmKanıtı')
    expect(rows[1]).toHaveTextContent('DiziKanıtı')
    expect(rows[2]).toHaveTextContent('AnimeKanıtı')

    // Score, isabet and gecikme as the Turkish formatters render them.
    expect(rows[0]).toHaveTextContent('92,50')
    expect(rows[0]).toHaveTextContent('İsabet %83 · Gecikme 850 ms')
    expect(rows[1]).toHaveTextContent('50,00')
    expect(rows[1]).toHaveTextContent('İsabet %50 · Gecikme 1,2 sn')
    expect(rows[2]).toHaveTextContent('9,00')
    expect(rows[2]).toHaveTextContent('İsabet %25 · Gecikme 300 ms')

    // The three status badges, and the media type badge the "all" view adds.
    expect(rows[0]).toHaveTextContent('Aktif')
    expect(rows[0]).toHaveTextContent('Film')
    expect(rows[1]).toHaveTextContent('Keşif')
    expect(rows[1]).toHaveTextContent('Dizi')
    expect(rows[2]).toHaveTextContent('Pasif/Ölü')
    expect(rows[2]).toHaveTextContent('Anime')

    expect(await axe(container)).toHaveNoViolations()
  })

  it('TestProviderScoresFiltersOnMediaTypeAndTreatsSerieAsSeries', async () => {
    const user = userEvent.setup()
    render(
      <ProviderScores
        scores={[
          score({ provider_key: 'm', provider_name: 'FilmSatırı', media_type: 'movie' }),
          score({ provider_key: 's', provider_name: 'DiziSatırı', media_type: 'series' }),
          score({ provider_key: 'legacy', provider_name: 'SerieTakmaAdı', media_type: 'serie' }),
          score({ provider_key: 'a', provider_name: 'AnimeSatırı', media_type: 'anime' }),
        ]}
      />,
    )

    // All four rows start score-equal, so the initial order is the display
    // name tiebreak and nothing about the fixture's input order.
    const KNOWN = ['FilmSatırı', 'DiziSatırı', 'SerieTakmaAdı', 'AnimeSatırı']
    const names = () =>
      scoreRows()
        .map((row) => KNOWN.filter((name) => row.textContent?.includes(name)))
        .flat()
    expect(names()).toEqual(['AnimeSatırı', 'DiziSatırı', 'FilmSatırı', 'SerieTakmaAdı'])

    // Every filter chip is on the screen, in the contract's four spellings.
    for (const label of ['Tümü', 'Film', 'Dizi', 'Anime']) {
      expect(screen.getByRole('button', { name: label })).toBeInTheDocument()
    }

    await user.click(screen.getByRole('button', { name: 'Film' }))
    expect(names()).toEqual(['FilmSatırı'])

    // "serie" is the older wire spelling of "series", so it follows Dizi.
    await user.click(screen.getByRole('button', { name: 'Dizi' }))
    expect(names()).toEqual(['DiziSatırı', 'SerieTakmaAdı'])

    await user.click(screen.getByRole('button', { name: 'Anime' }))
    expect(names()).toEqual(['AnimeSatırı'])

    await user.click(screen.getByRole('button', { name: 'Tümü' }))
    expect(scoreRows()).toHaveLength(4)
  })

  it('TestProviderScoresSaysSoWhenTheFilterMatchesNothing', async () => {
    const user = userEvent.setup()
    render(<ProviderScores scores={[score({ provider_key: 'm', provider_name: 'FilmSatırı' })]} />)

    await user.click(screen.getByRole('button', { name: 'Anime' }))
    expect(screen.getByText('Bu medya türü için skor kaydı yok.')).toBeInTheDocument()
    expect(screen.queryByRole('listitem')).not.toBeInTheDocument()
  })

  it('TestProviderScoresCapsTheListAtTenBehindTheToggle', async () => {
    const user = userEvent.setup()
    render(
      <ProviderScores
        scores={Array.from({ length: 12 }, (_, i) =>
          score({ provider_key: `p${i}`, provider_name: `Sağlayıcı ${i}`, score: 12 - i }),
        )}
      />,
    )

    // Ten of twelve rows, with the long tail behind one collapsed toggle.
    expect(scoreRows()).toHaveLength(10)
    const toggle = screen.getByRole('button', { name: '12 skorun tümünü göster' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')

    await user.click(toggle)
    expect(scoreRows()).toHaveLength(12)
    const collapse = screen.getByRole('button', { name: 'İlk 10 skoru göster' })
    expect(collapse).toHaveAttribute('aria-expanded', 'true')

    await user.click(collapse)
    expect(scoreRows()).toHaveLength(10)
    expect(screen.getByRole('button', { name: '12 skorun tümünü göster' })).toHaveAttribute('aria-expanded', 'false')
  })

  it('TestProviderScoresHidesTheToggleWhenEverythingFits', () => {
    render(
      <ProviderScores
        scores={[score({ provider_key: 'm', provider_name: 'FilmSatırı' }), score({ provider_key: 's', provider_name: 'DiziSatırı', media_type: 'series' })]}
      />,
    )

    expect(scoreRows()).toHaveLength(2)
    expect(screen.queryByRole('button', { name: /skorun tümünü göster/ })).not.toBeInTheDocument()
  })
})

// The page, not the component: the overview answer's provider_scores is
// optional, and the page must treat absent and empty the same way — no scores
// section at all — rather than render a heading over nothing or crash on the
// missing field.
describe('AdminOverviewPage provider_scores', () => {
  beforeEach(() => {
    resetApiMock()
    vi.spyOn(console, 'error').mockImplementation(() => undefined)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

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

  it('TestAdminOverviewPageOmitsTheScoresSectionWhenProviderScoresIsAbsent', async () => {
    replyWith('get', '/admin/overview', overview())
    render(<AdminOverviewPage />)

    expect(await screen.findByText('41')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Sağlayıcı skorları' })).not.toBeInTheDocument()
  })

  it('TestAdminOverviewPageOmitsTheScoresSectionWhenProviderScoresIsEmpty', async () => {
    replyWith('get', '/admin/overview', overview({ provider_scores: [] }))
    render(<AdminOverviewPage />)

    expect(await screen.findByText('41')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Sağlayıcı skorları' })).not.toBeInTheDocument()
  })

  it('TestAdminOverviewPageRendersTheScoresSectionWhenProviderScoresHasRows', async () => {
    onRoute('get', '/admin/overview', () => ({
      data: overview({ provider_scores: [score({ provider_key: 'm', provider_name: 'FilmKanıtı', score: 92.5, ewma_hit: 0.83, ewma_latency_ms: 850 })] }),
    }))
    render(<AdminOverviewPage />)

    const section = await screen.findByRole('region', { name: 'Sağlayıcı skorları' })
    expect(within(section).getAllByRole('listitem')).toHaveLength(1)
    expect(within(section).getByText('FilmKanıtı')).toBeInTheDocument()
  })
})
