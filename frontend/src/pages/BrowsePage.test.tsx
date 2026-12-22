import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import BrowsePage from './BrowsePage'
import { act, renderRoute } from '../test/render'
import {
  callsTo,
  deferredResponse,
  onRoute,
  replyWith,
  replyWithError,
  resetApiMock,
  type RecordedCall,
} from '../test/apiMock'
import { makeBrowseOut, makeGenre, makeGenresOut, makeMediaItem, resetFactoryIds } from '../test/factories'
import { fireIntersection, observedTargets, resetIntersectionObservers } from '../test/intersection'
import type { Genre } from '../api/media'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const BROWSE_URL = '/media/browse'
const GENRES_URL = '/media/genres'

/**
 * Enough of the real dictionary to exercise the picker: two groups with more
 * than one row (so the grouping is observable), one single-row group, and one
 * operator-disabled row.
 *
 * The `enabled: false` row is the defensive case. `GET /media/genres` already
 * filters those out server-side, so the fixture does not claim the endpoint
 * does; the picker must still refuse to offer one, because the two can disagree
 * and a chip that leads nowhere is worse than a missing category.
 */
const GENRES: Genre[] = [
  makeGenre({ key: 'action', movie_id: 28, tv_id: 10759, label_tr: 'Aksiyon', group: 'aksiyon', sort_order: 10 }),
  makeGenre({ key: 'adventure', movie_id: 12, tv_id: 10759, label_tr: 'Macera', group: 'aksiyon', sort_order: 110 }),
  makeGenre({ key: 'drama', movie_id: 18, tv_id: 18, label_tr: 'Drama', group: 'dram', sort_order: 30 }),
  makeGenre({
    key: 'western',
    movie_id: 37,
    tv_id: 37,
    label_tr: 'Batı',
    group: 'diger',
    sort_order: 190,
    enabled: false,
  }),
]

function stubGenres(genres: Genre[] = GENRES, source: 'database' | 'builtin' = 'database'): void {
  replyWith('get', GENRES_URL, makeGenresOut({ genres, count: genres.length, source }))
}

function renderBrowse(initialPath = '/discover') {
  return renderRoute(
    <Routes>
      <Route path="/discover" element={<BrowsePage />} />
      <Route path="/search" element={<p>arama sayfası</p>} />
    </Routes>,
    initialPath,
  )
}

/** Opens a filter's surface; on the test's phone-sized viewport that is a sheet. */
async function openFilter(name: RegExp): Promise<HTMLElement> {
  await userEvent.click(screen.getByRole('button', { name }))
  return screen.findByRole('dialog')
}

async function closeFilter(): Promise<void> {
  await userEvent.keyboard('{Escape}')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
}

const openGenres = () => openFilter(/^Tür(,|$)/)
const openScore = () => openFilter(/^Puan/)
const openYears = () => openFilter(/^Yıl/)

async function chooseSort(label: string): Promise<void> {
  await userEvent.click(screen.getByRole('button', { name: /^Sıralama/ }))
  await userEvent.click(await screen.findByRole('menuitemradio', { name: label }))
}

function browseCalls(): RecordedCall[] {
  return callsTo(BROWSE_URL)
}

function lastBrowseCall(): RecordedCall | undefined {
  const calls = browseCalls()
  return calls[calls.length - 1]
}

/** The one element the infinite-scroll observer is watching. */
function sentinel(): Element {
  const [target] = observedTargets()
  if (!target) throw new Error('no element is being observed; the sentinel is not mounted')
  return target
}

beforeEach(() => {
  resetApiMock()
  resetIntersectionObservers()
  resetFactoryIds()
  stubGenres()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('BrowsePage content types', () => {
  it('TestBrowsePageOffersThreeTypesAndDefaultsToMovies', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()

    expect(screen.getByRole('button', { name: 'Filmler' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'Diziler' })).toHaveAttribute('aria-pressed', 'false')
    expect(screen.getByRole('button', { name: 'Animeler' })).toHaveAttribute('aria-pressed', 'false')
    await waitFor(() => {
      expect(lastBrowseCall()?.params?.type).toBe('movie')
    })
  })

  it.each([
    ['Diziler', 'serie'],
    ['Animeler', 'anime'],
  ])('TestBrowsePageSendsTheTypeParameterForThe%sTab', async (label, expected) => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()

    await userEvent.click(screen.getByRole('button', { name: label }))

    await waitFor(() => {
      expect(lastBrowseCall()?.params?.type).toBe(expected)
    })
    expect(screen.getByRole('button', { name: label })).toHaveAttribute('aria-pressed', 'true')
  })

  it('TestBrowsePageIgnoresAnUnknownTypeInsteadOfForwardingIt', async () => {
    // `?type=Korean` used to reach the backend verbatim and come back as a 400
    // the page reported as a connection problem — a network diagnosis for a bad
    // URL the user never typed.
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?type=Korean')

    await waitFor(() => {
      expect(browseCalls()).toHaveLength(1)
    })
    expect(browseCalls()[0].params?.type).toBe('movie')
    expect(screen.getByRole('button', { name: 'Filmler' })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('BrowsePage genre picker', () => {
  it('TestBrowsePageGroupsTheGenresUnderTurkishHeadings', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openGenres()
    await screen.findByRole('button', { name: 'Aksiyon türünü aç/kapat' })

    const aksiyon = within(screen.getByRole('group', { name: 'Aksiyon ve macera' }))
    expect(aksiyon.getByRole('button', { name: 'Aksiyon türünü aç/kapat' })).toBeInTheDocument()
    expect(aksiyon.getByRole('button', { name: 'Macera türünü aç/kapat' })).toBeInTheDocument()
    expect(screen.getByRole('group', { name: 'Dram ve suç' })).toBeInTheDocument()
  })

  it('TestBrowsePageHidesADisabledGenreFromThePicker', async () => {
    // The picker must not offer a category the operator has turned off: a chip
    // that answers with nothing looks like a broken catalogue.
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openGenres()
    await screen.findByRole('button', { name: 'Aksiyon türünü aç/kapat' })

    expect(screen.queryByRole('button', { name: 'Batı türünü aç/kapat' })).toBeNull()
    expect(screen.queryByRole('group', { name: 'Diğer' })).toBeNull()
  })

  it('TestBrowsePageAddsASelectedGenreToTheRequest', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openGenres()
    await userEvent.click(await screen.findByRole('button', { name: 'Dram türünü aç/kapat' }))

    await waitFor(() => {
      expect(lastBrowseCall()?.params?.genre).toBe('drama')
    })
    expect(screen.getByRole('button', { name: 'Dram türünü aç/kapat' })).toHaveAttribute('aria-pressed', 'true')
    expect(await screen.findByText('1 tür seçili')).toBeInTheDocument()
  })

  it('TestBrowsePageJoinsSeveralGenresIntoOneAndFilteredValue', async () => {
    // The backend AND-filters a comma-separated list, so the value has to be
    // one parameter with the keys joined — two `genre` params would be read as
    // one by every server that takes the first.
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openGenres()
    await userEvent.click(await screen.findByRole('button', { name: 'Aksiyon türünü aç/kapat' }))
    await waitFor(() => {
      expect(lastBrowseCall()?.params?.genre).toBe('action')
    })
    await userEvent.click(screen.getByRole('button', { name: 'Dram türünü aç/kapat' }))

    await waitFor(() => {
      expect(lastBrowseCall()?.params?.genre).toBe('action,drama')
    })
    // One filter change, one extra request: the picker must not re-fetch per chip.
    expect(browseCalls()).toHaveLength(3)
    expect(await screen.findByText('2 tür seçili')).toBeInTheDocument()
  })

  it('TestBrowsePageDeselectsAGenreAndClearsThemAll', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?genre=action,drama')
    await openGenres()
    await screen.findByText('2 tür seçili')

    await userEvent.click(screen.getByRole('button', { name: 'Dram türünü aç/kapat' }))
    await waitFor(() => {
      expect(lastBrowseCall()?.params?.genre).toBe('action')
    })

    await userEvent.click(screen.getByRole('button', { name: 'Temizle' }))
    await waitFor(() => {
      // Omitted entirely rather than sent as an empty string: the backend would
      // answer the same, and the applied_filters echo stays honest about it.
      expect(lastBrowseCall()?.params?.genre).toBeUndefined()
    })
    expect(screen.queryByText(/tür seçili/)).toBeNull()
    expect(screen.queryByText('Tür seçilmedi')).toBeNull()
    // Nothing left to clear, so there is nothing to press (hidden by CSS too).
    expect(screen.getByRole('button', { name: 'Temizle' })).toBeDisabled()
  })

  it('TestBrowsePageRendersTheBuiltInSeedWhenTheDatabaseDictionaryIsEmpty', async () => {
    // The backend serves the seed rows when every category is disabled, flagged
    // by `source: 'builtin'`. The picker must not be blank in that case.
    resetApiMock()
    stubGenres(GENRES, 'builtin')
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openGenres()

    expect(await screen.findByRole('button', { name: 'Aksiyon türünü aç/kapat' })).toBeInTheDocument()
  })

  it('TestBrowsePageKeepsTheGridUsableWhenTheGenreDictionaryFails', async () => {
    // A failed dictionary must not take the page down with it: the other filters
    // still work, so the error is confined to the picker.
    replyWithError('get', GENRES_URL, 'boom')
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [makeMediaItem({ title: 'Film Var' })] }) }))
    renderBrowse()
    await openGenres()

    expect(await screen.findByText('Tür listesi yüklenemedi. Diğer filtreleri kullanabilirsin.')).toBeInTheDocument()
    expect(await screen.findByText('Film Var')).toBeInTheDocument()
  })
})

describe('BrowsePage filters', () => {
  it('TestBrowsePageSendsTheMinimumRatingAfterTheDebounce', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openScore()
    const slider = await screen.findByRole('slider', { name: 'Minimum puan' })

    // `fireEvent.change` rather than a click or an arrow key: jsdom implements
    // neither the thumb positioning of a pointer press nor the keyboard
    // stepping of a range input, so both would silently leave the value at 0
    // and the debounce would never be exercised. The value is driven directly
    // and what is asserted is the timing of the request, not the gesture.
    fireEvent.change(slider, { target: { value: '3.5' } })

    expect(slider).toHaveValue('3.5')
    expect(await screen.findByText('3.5 ve üzeri')).toBeInTheDocument()
    // The committed value is what filters, so a drag must not fire a request per
    // input event — the whole point of the 400ms debounce.
    expect(lastBrowseCall()?.params?.min_vote).toBeUndefined()
    expect(browseCalls()).toHaveLength(1)

    await waitFor(
      () => {
        expect(lastBrowseCall()?.params?.min_vote).toBe(3.5)
      },
      { timeout: 3000 },
    )
  })

  it('TestBrowsePageRestoresTheMinimumRatingFromTheUrl', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?min_vote=7.5')
    await openScore()

    expect(await screen.findByRole('slider', { name: 'Minimum puan' })).toHaveValue('7.5')
    await waitFor(() => {
      expect(lastBrowseCall()?.params?.min_vote).toBe(7.5)
    })
    expect(await screen.findByText('7.5 ve üzeri')).toBeInTheDocument()
  })

  it('TestBrowsePageSendsTheYearRange', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openYears()

    await userEvent.type(await screen.findByRole('textbox', { name: 'En eski yıl' }), '2000')
    await waitFor(() => {
      // The years are sent as the numbers the control holds, not as strings:
      // a test that asserted the wire format by casting the expectation instead
      // of reading the request would have accepted either.
      expect(lastBrowseCall()?.params?.year_min).toBe(2000)
    })
    expect(lastBrowseCall()?.params?.year_max).toBeUndefined()

    await userEvent.type(screen.getByRole('textbox', { name: 'En yeni yıl' }), '2010')
    await waitFor(() => {
      expect(lastBrowseCall()?.params).toMatchObject({ year_min: 2000, year_max: 2010 })
    })
  })

  it('TestBrowsePageDescribesAYearRangeWithoutInventingABoundItIsNotApplying', async () => {
    // An unset side of the range is genuinely unbounded. Printing the select's
    // first or last year there would state a filter that is not being sent.
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?year_min=2000')
    await openYears()

    const panel = within(screen.getByRole('dialog'))
    expect(await panel.findByText(/2000 ve sonrası/)).toBeInTheDocument()
    expect(panel.getByText(/günümüze kadar/)).toBeInTheDocument()
    const echo = panel.getByText(/2000 ve sonrası/)
    expect(echo).not.toHaveTextContent('1920')
  })

  it('TestBrowsePageShowsNoYearEchoWhenTheRangeIsUnset', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()
    await openYears()

    await screen.findByRole('textbox', { name: 'En eski yıl' })
    expect(screen.queryByText(/ve sonrası/)).toBeNull()
    expect(screen.queryByText(/ve öncesi/)).toBeNull()
  })

  it('TestBrowsePageIgnoresAnUnparseableRatingInsteadOfSendingIt', async () => {
    // `Number('abc')` is NaN, `NaN > 0` is false, and the filter would vanish
    // from the request while the slider still showed a value.
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?min_vote=abc&year_min=notayear')

    await waitFor(() => {
      expect(browseCalls()).toHaveLength(1)
    })
    expect(browseCalls()[0].params?.min_vote).toBeUndefined()
    expect(browseCalls()[0].params?.year_min).toBeUndefined()
    await openScore()
    expect(screen.getByRole('slider', { name: 'Minimum puan' })).toHaveValue('0')
  })

  it('TestBrowsePageFallsBackToTheDefaultOrderForAnUnknownSort', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?sort=vibes')

    await waitFor(() => {
      expect(browseCalls()).toHaveLength(1)
    })
    // `vibes` is dropped and the backend's own default is sent instead, so no
    // invalid value ever reaches the sort validator's 400.
    expect(browseCalls()[0].params?.sort).toBe('newest')
    expect(screen.getByRole('button', { name: 'Sıralama: En yeni' })).toBeInTheDocument()
  })

  it('TestBrowsePageSendsTheSortParameter', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()

    await chooseSort('En yüksek puan')
    await waitFor(() => {
      expect(lastBrowseCall()?.params?.sort).toBe('rating')
    })
  })

  it('TestBrowsePageTellsTheUserWhenTheServerClampedTheLimit', async () => {
    // `applied_filters` is the echo of what the server did, so comparing it with
    // the request is the only way to notice a silently clamped page size. TMDB
    // caps a discover page at 20, so this notice is a permanent fixture of a
    // 24-card grid rather than an error.
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [], applied_filters: { limit: 20 } }) }))
    renderBrowse()

    expect(await screen.findByText('Sunucu sayfa boyutunu 24 yerine 20 olarak uyguladı.')).toBeInTheDocument()
  })
})

describe('BrowsePage filter bar', () => {
  const ALL = '/discover?type=movie&genre=action,drama&min_vote=7.5&year_min=1990&year_max=2005'

  function stubEmpty(): void {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
  }

  it('TestBrowsePageShowsEveryActiveFilterAsARemovableChip', async () => {
    stubEmpty()
    renderBrowse(ALL)

    await userEvent.click(await screen.findByRole('button', { name: 'Dram filtresini kaldır' }))
    await waitFor(() => expect(lastBrowseCall()?.params?.genre).toBe('action'))

    await userEvent.click(screen.getByRole('button', { name: '7.5 ve üzeri puan filtresini kaldır' }))
    await waitFor(() => expect(lastBrowseCall()?.params?.min_vote).toBeUndefined())

    await userEvent.click(screen.getByRole('button', { name: '1990–2005 filtresini kaldır' }))
    await waitFor(() => expect(lastBrowseCall()?.params?.year_min).toBeUndefined())
    expect(lastBrowseCall()?.params?.year_max).toBeUndefined()
    expect(lastBrowseCall()?.params?.genre).toBe('action')
  })

  it('TestBrowsePageOffersNoResetWhenNothingIsFiltered', async () => {
    stubEmpty()
    renderBrowse()
    await screen.findByText('Bu filtrelere uyan içerik bulunamadı.')

    expect(screen.queryByRole('button', { name: 'Filtreleri sıfırla' })).toBeNull()
    expect(screen.queryByRole('button', { name: /filtresini kaldır/ })).toBeNull()
  })

  it('TestBrowsePageNamesAFilteredGenreBeforeTheDictionaryArrives', async () => {
    // The chip is on screen with the first paint; it must not read "crime".
    replyWithError('get', GENRES_URL, 'boom')
    stubEmpty()
    renderBrowse('/discover?genre=crime')

    expect(await screen.findByRole('button', { name: 'Suç filtresini kaldır' })).toBeInTheDocument()
  })

  it('TestBrowsePageClosesAFilterOnEscapeAndGivesFocusBack', async () => {
    stubEmpty()
    renderBrowse()
    const trigger = screen.getByRole('button', { name: 'Tür' })
    expect(trigger).toHaveAttribute('aria-expanded', 'false')

    const dialog = await openGenres()
    expect(dialog).toHaveAccessibleName('Türler')
    expect(trigger).toHaveAttribute('aria-expanded', 'true')

    await closeFilter()
    expect(trigger).toHaveFocus()
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
  })

  it('TestBrowsePageClosesAFilterOnAnOutsidePress', async () => {
    stubEmpty()
    renderBrowse()
    await openGenres()

    await userEvent.pointer({ keys: '[MouseLeft]', target: document.body })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('TestBrowsePageKeepsTheGenrePanelOpenWhileSeveralAreChosen', async () => {
    stubEmpty()
    renderBrowse()
    await openGenres()
    await userEvent.click(await screen.findByRole('button', { name: 'Aksiyon türünü aç/kapat' }))
    await userEvent.click(screen.getByRole('button', { name: 'Dram türünü aç/kapat' }))

    expect(screen.getByRole('dialog')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Tür, 2 seçili' })).toBeInTheDocument()
  })

  it('TestBrowsePageWalksTheSortMenuWithArrowKeys', async () => {
    stubEmpty()
    renderBrowse()
    await userEvent.click(screen.getByRole('button', { name: 'Sıralama: En yeni' }))

    const menu = await screen.findByRole('menu', { name: 'Sıralama' })
    const options = within(menu).getAllByRole('menuitemradio')
    expect(options.map((option) => option.getAttribute('aria-checked'))).toEqual(['true', 'false', 'false'])
    expect(options[0]).toHaveFocus()
    await userEvent.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{ArrowUp}')
    expect(options[2]).toHaveFocus()
    await userEvent.keyboard('{Enter}')

    await waitFor(() => expect(lastBrowseCall()?.params?.sort).toBe('title'))
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('TestBrowsePageStillHonoursASharedYearSort', async () => {
    // Not offered any more (the server orders it exactly like `newest`), but an
    // old link has to keep working.
    stubEmpty()
    renderBrowse('/discover?sort=year')

    await waitFor(() => expect(lastBrowseCall()?.params?.sort).toBe('year'))
    expect(screen.getByRole('button', { name: 'Sıralama: En yeni' })).toBeInTheDocument()
  })

  it('TestBrowsePageOffersNoFutureYear', async () => {
    stubEmpty()
    const thisYear = new Date().getFullYear()
    renderBrowse(`/discover?year_min=${thisYear + 1}`)
    await waitFor(() => expect(browseCalls()).toHaveLength(1))
    expect(browseCalls()[0].params?.year_min).toBeUndefined()

    await openYears()
    const field = screen.getByRole('textbox', { name: 'En yeni yıl' })
    await userEvent.type(field, String(thisYear + 1))
    expect(field).toHaveAttribute('aria-invalid', 'true')
    expect(lastBrowseCall()?.params?.year_max).toBeUndefined()
  })

  it('TestBrowsePageNeverSendsAnUnfinishedOrInvertedYear', async () => {
    stubEmpty()
    renderBrowse('/discover?year_min=2000')
    await openYears()
    const field = screen.getByRole('textbox', { name: 'En yeni yıl' })

    await userEvent.type(field, '199')
    expect(lastBrowseCall()?.params?.year_max).toBeUndefined()
    await userEvent.type(field, '0')
    expect(field).toHaveAccessibleDescription(/2000 ile \d{4} arasında/)
    expect(lastBrowseCall()?.params?.year_max).toBeUndefined()

    // Leaving the field puts the applied (unset) bound back.
    await userEvent.tab()
    expect(field).toHaveValue('')
  })

  it('TestBrowsePageClearsAYearWhenItsFieldIsEmptied', async () => {
    stubEmpty()
    renderBrowse('/discover?year_min=2000')
    await openYears()
    await userEvent.clear(screen.getByRole('textbox', { name: 'En eski yıl' }))
    await waitFor(() => expect(lastBrowseCall()?.params?.year_min).toBeUndefined())
  })

  it('TestBrowsePageSetsBothEndsOfADecadeAtOnce', async () => {
    stubEmpty()
    renderBrowse()
    await openYears()
    const decade = screen.getByRole('button', { name: '90’lar' })
    await userEvent.click(decade)

    await waitFor(() => expect(lastBrowseCall()?.params).toMatchObject({ year_min: 1990, year_max: 1999 }))
    expect(decade).toHaveAttribute('aria-pressed', 'true')

    await userEvent.click(decade)
    await waitFor(() => expect(lastBrowseCall()?.params?.year_min).toBeUndefined())
  })

  it('TestBrowsePageHasNoAxeViolationsInAnOpenFilter', async () => {
    const { axe } = await import('../test/axe')
    stubEmpty()
    renderBrowse(ALL)
    for (const open of [openGenres, openScore, openYears]) {
      expect(await axe(await open())).toHaveNoViolations()
      await closeFilter()
    }
    await userEvent.click(screen.getByRole('button', { name: /^Sıralama/ }))
    expect(await axe(await screen.findByRole('menu'))).toHaveNoViolations()
  })
})

describe('BrowsePage URL round trip', () => {
  it('TestBrowsePagePutsEveryFilterInTheUrl', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse()

    await userEvent.click(await screen.findByRole('button', { name: 'Animeler' }))
    await openGenres()
    await userEvent.click(await screen.findByRole('button', { name: 'Aksiyon türünü aç/kapat' }))
    await closeFilter()
    await chooseSort('En yüksek puan')
    await openYears()
    await userEvent.type(screen.getByRole('textbox', { name: 'En eski yıl' }), '2015')
    await userEvent.type(screen.getByRole('textbox', { name: 'En yeni yıl' }), '2025')

    await waitFor(() => {
      expect(lastBrowseCall()?.params).toMatchObject({
        type: 'anime',
        genre: 'action',
        sort: 'rating',
        year_min: 2015,
        year_max: 2025,
      })
    })
  })

  it('TestBrowsePageRebuildsTheFilterControlsFromTheUrl', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?type=anime&genre=action,drama&min_vote=7.5&year_min=1990&year_max=2005&sort=title')

    expect(await screen.findByRole('button', { name: 'Animeler' })).toHaveAttribute('aria-pressed', 'true')
    await openGenres()
    expect(await screen.findByRole('button', { name: 'Aksiyon türünü aç/kapat' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'Dram türünü aç/kapat' })).toHaveAttribute('aria-pressed', 'true')
    expect(await screen.findByText('2 tür seçili')).toBeInTheDocument()
    await closeFilter()
    await openScore()
    expect(screen.getByRole('slider', { name: 'Minimum puan' })).toHaveValue('7.5')
    await closeFilter()
    await openYears()
    expect(screen.getByRole('textbox', { name: 'En eski yıl' })).toHaveValue('1990')
    expect(screen.getByRole('textbox', { name: 'En yeni yıl' })).toHaveValue('2005')
    expect(screen.getByRole('button', { name: 'Sıralama: A’dan Z’ye' })).toBeInTheDocument()
  })

  it('TestBrowsePageRestoresThePreviousFilterSetOnBack', async () => {
    // The URL is the single source of truth, so a back navigation has to bring
    // the previous *filters* back — not just the previous rows.
    onRoute('get', BROWSE_URL, (call) => ({
      data: makeBrowseOut({
        items: [makeMediaItem({ title: call.params?.type === 'serie' ? 'Dizi Sonucu' : 'Film Sonucu' })],
      }),
    }))
    const { navigate } = renderBrowse()

    await screen.findByText('Film Sonucu')
    await userEvent.click(screen.getByRole('button', { name: 'Diziler' }))
    await screen.findByText('Dizi Sonucu')

    // Browser back: the router restores the previous URL, and the page must
    // follow it all the way back to the first filter set and its own results.
    navigate('/discover')

    expect(await screen.findByText('Film Sonucu')).toBeInTheDocument()
    expect(screen.queryByText('Dizi Sonucu')).toBeNull()
    expect(screen.getByRole('button', { name: 'Filmler' })).toHaveAttribute('aria-pressed', 'true')
    await waitFor(() => {
      expect(lastBrowseCall()?.params?.type).toBe('movie')
    })
  })

  it('TestBrowsePageResetsEveryFilterToTheCurrentType', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?type=anime&genre=action&sort=rating&year_min=2000&min_vote=6')

    await userEvent.click(await screen.findByRole('button', { name: 'Filtreleri sıfırla' }))

    await waitFor(() => {
      expect(lastBrowseCall()?.params).toMatchObject({ type: 'anime', sort: 'newest' })
    })
    // The default order is sent explicitly rather than omitted, so the request
    // says what it is asking for; the reset itself is proved by the filter
    // parameters being gone.
    expect(lastBrowseCall()?.params?.genre).toBeUndefined()
    expect(lastBrowseCall()?.params?.year_min).toBeUndefined()
    expect(lastBrowseCall()?.params?.min_vote).toBeUndefined()
    expect(screen.getByRole('button', { name: 'Animeler' })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('BrowsePage honest reporting', () => {
  /**
   * The three notices this page used to carry — a bounded sort window, its
   * truncation, and the Korean union's partial state — described defects of the
   * retired upstream. TMDB sorts server-side and pages for real, so there is no
   * window to describe; what survives is the count and the `applied_filters`
   * echo. These tests pin that the old wording is gone, because a notice left
   * behind reads as a live warning about a defect that no longer exists.
   */

  it('TestBrowsePageStatesAnExactTotalPlainly', async () => {
    onRoute('get', BROWSE_URL, () => ({
      data: makeBrowseOut({ items: [makeMediaItem({ title: 'Normal Film' })], total: 120, total_exact: true }),
    }))
    renderBrowse()

    expect(await screen.findByText('Normal Film')).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('120 sonuç')
  })

  it('TestBrowsePageQualifiesATotalThatIsNotACatalogueCount', async () => {
    onRoute('get', BROWSE_URL, () => ({
      data: makeBrowseOut({ items: [makeMediaItem({ title: 'Bir Film' })], total: 60, total_exact: false }),
    }))
    renderBrowse()

    const status = await screen.findByRole('status')
    expect(status).toHaveTextContent('yüklendi')
    // The unqualified number must never appear: "60 sonuç" is a claim about the
    // catalogue, and this response cannot make it.
    expect(status).not.toHaveTextContent('60 sonuç')
  })

  it('TestBrowsePageDistinguishesAFailedRequestFromAnEmptyCatalogue', async () => {
    // Clearing the list silently made a network failure look exactly like
    // "nothing matched your filters".
    replyWithError('get', BROWSE_URL, 'boom')
    renderBrowse('/discover?genre=action')

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Sonuçlar yüklenemedi')
    expect(screen.queryByText(/uyan içerik bulunamadı/)).toBeNull()
  })

  it('TestBrowsePageRetriesAFailedRequest', async () => {
    replyWithError('get', BROWSE_URL, 'boom')
    renderBrowse('/discover?genre=action')
    const retry = within(await screen.findByRole('alert')).getByRole('button', { name: 'Tekrar dene' })

    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [makeMediaItem({ title: 'Geri Geldi' })] }) }))
    await userEvent.click(retry)

    expect(await screen.findByText('Geri Geldi')).toBeInTheDocument()
    expect(lastBrowseCall()?.params?.genre).toBe('action')
  })

  it('TestBrowsePageSaysNothingWhenTheServerAppliedTheAskedType', async () => {
    // The check used to compare the echo with "all types", so every ordinary
    // answer was reported as a substitution.
    onRoute('get', BROWSE_URL, () => ({
      data: makeBrowseOut({ items: [makeMediaItem({ title: 'Bir Film' })], applied_filters: { type: 'movie', limit: 24 } }),
    }))
    renderBrowse('/discover?type=movie')

    await screen.findByText('Bir Film')
    expect(screen.queryByText(/türünü uyguladı/)).toBeNull()
  })

  it('TestBrowsePageReportsAnEmptyResultAsAnEmptyResultNotAnOutage', async () => {
    // A filter that matched nothing is the ordinary case and must stay
    // ordinary: the page reports what it knows without inventing a reason.
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [] }) }))
    renderBrowse('/discover?genre=action')

    expect(await screen.findByText('Seçtiğin filtrelere uyan içerik bulunamadı.')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByText(/geçici olarak listelenemiyor/)).toBeNull()
  })

  it('TestBrowsePageReportsATypeTheServerSubstituted', async () => {
    // The one diagnosis that survived: the rows are real, but they are not the
    // catalogue the active tab names, and the grid should say so rather than sit
    // silently under the wrong heading.
    onRoute('get', BROWSE_URL, () => ({
      data: makeBrowseOut({ items: [makeMediaItem({ title: 'Bir Film' })], applied_filters: { type: 'anime' } }),
    }))
    renderBrowse('/discover?type=movie')

    expect(await screen.findByText('Sunucu “Film” yerine “Anime” türünü uyguladı.')).toBeInTheDocument()
    // The rows stay: they are real, just not the ones the tab promised.
    expect(screen.getByText('Bir Film')).toBeInTheDocument()
  })
})

describe('BrowsePage paging', () => {
  /**
   * The header count has to be a count of the rows on screen.
   *
   * `loadMore` used to run `setReading(readBrowse(res.data))`, and `readBrowse`
   * sets `loaded: data.items.length` — the length of *that one response*. So
   * after paging from 24 to 36 rows the header said "12 sonuç yüklendi", i.e. it
   * went backwards and disagreed with the grid it sits above. The whole point of
   * the string is to describe what the user is looking at, so the test asserts
   * the two numbers against each other rather than the number alone: a fixed
   * implementation that hard-coded 24 would pass a weaker test and still lie.
   */
  it('TestBrowsePageCountsTheRowsItHasLoadedInsteadOfTheLastPagesLength', async () => {
    const firstPage = Array.from({ length: 24 }, (_, i) => makeMediaItem({ title: `Film ${i + 1}` }))
    const secondPage = Array.from({ length: 12 }, (_, i) => makeMediaItem({ title: `Devam ${i + 1}` }))
    onRoute('get', BROWSE_URL, (call) => ({
      data:
        call.params?.page === 1
          ? makeBrowseOut({ items: firstPage, has_next: true, total_exact: false })
          : makeBrowseOut({ items: secondPage, page: 2, has_next: false, total_exact: false }),
    }))
    renderBrowse()

    await screen.findByText('Film 1')
    const status = screen.getByRole('status')
    expect(status).toHaveTextContent('24 sonuç yüklendi')

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await screen.findByText('Devam 1')

    // 36 cards in the grid…
    expect(screen.getAllByRole('link').filter((link) => link.getAttribute('href')?.startsWith('/media/'))).toHaveLength(36)
    // …and the header has to agree with them. It used to read "12 sonuç yüklendi".
    expect(status).toHaveTextContent('36 sonuç yüklendi')
    expect(status).not.toHaveTextContent('12 sonuç yüklendi')
  })

  it('TestBrowsePageKeepsTheClampedFilterWarningAfterLoadingMore', async () => {
    // The page-1 effect cleared the notice on every filter change, and the
    // load-more path used to replace the whole reading — so a warning that the
    // server clamped a filter vanished the moment the user paged, which is
    // exactly when it still describes what is on screen.
    onRoute('get', BROWSE_URL, (call) => ({
      data: makeBrowseOut({
        items: [makeMediaItem({ title: call.params?.page === 1 ? 'Birinci Sayfa' : 'İkinci Sayfa' })],
        page: call.params?.page as number,
        has_next: call.params?.page === 1,
        applied_filters: { limit: 20, type: 'movie' },
      }),
    }))
    renderBrowse()

    const warning = 'Sunucu sayfa boyutunu 24 yerine 20 olarak uyguladı.'
    expect(await screen.findByText(warning)).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await screen.findByText('İkinci Sayfa')

    expect(screen.getByText(warning)).toBeInTheDocument()
  })

  it('TestBrowsePageKeepsTheTypeMismatchAfterLoadingMore', async () => {
    // Same rule for the mismatch notice: it describes what the user asked for.
    // A page 2 that happens to be served from the right catalogue does not mean
    // page 1 was, and clearing the notice would leave page 1's rows on screen
    // under a heading that now looks verified.
    onRoute('get', BROWSE_URL, (call) => ({
      data: makeBrowseOut({
        items: [makeMediaItem({ title: call.params?.page === 1 ? 'Birinci Sayfa' : 'İkinci Sayfa' })],
        page: call.params?.page as number,
        has_next: call.params?.page === 1,
        applied_filters: { type: call.params?.page === 1 ? 'anime' : 'movie' },
      }),
    }))
    renderBrowse('/discover?type=movie')

    expect(await screen.findByText(/Sunucu “Film” yerine “Anime” türünü uyguladı/)).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await screen.findByText('İkinci Sayfa')

    expect(screen.getByText(/Sunucu “Film” yerine “Anime” türünü uyguladı/)).toBeInTheDocument()
  })

  it('TestBrowsePageReportsAFailedLoadMoreAndKeepsTheRowsItAlreadyHad', async () => {
    // The failure used to be a `console.error` plus `setHasMore(false)`, which
    // looks to the user like the end of the catalogue: no message, the button
    // gone, and no way to tell a dead end from a broken page.
    onRoute('get', BROWSE_URL, (call) => {
      if (call.params?.page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Tek Sayfa' })], has_next: true }) }
      }
      throw new Error('boom')
    })
    renderBrowse()
    await screen.findByText('Tek Sayfa')

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Daha fazla sonuç yüklenemedi')
    // A paging failure must not take the results the user already had with it.
    expect(screen.getByText('Tek Sayfa')).toBeInTheDocument()
    expect(screen.getAllByRole('link').filter((link) => link.getAttribute('href')?.startsWith('/media/'))).toHaveLength(1)
    // And the count must not be re-derived from the response that never came.
    expect(screen.getByRole('status')).toHaveTextContent('1 sonuç')
  })

  it('TestBrowsePageRetriesAFailedPageInPlace', async () => {
    let failed = false
    onRoute('get', BROWSE_URL, (call) => {
      if (call.params?.page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Sayfa Bir' })], has_next: true }) }
      }
      if (!failed) {
        failed = true
        throw new Error('boom')
      }
      return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Sayfa İki' })], page: 2, has_next: false }) }
    })
    renderBrowse()
    await screen.findByText('Sayfa Bir')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Tekrar dene' }))

    expect(await screen.findByText('Sayfa İki')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(browseCalls().map((call) => call.params?.page)).toEqual([1, 2, 2])
  })

  it('TestBrowsePageDropsAPageFromTheFilterSetTheUserAlreadyLeft', async () => {
    // The regression: the load-more path had no AbortSignal, so nothing
    // cancelled it when a filter changed. The "filmler" page 2 landed in the
    // "diziler" grid and its `setPage(2)` meant "diziler" page 2 was never
    // requested at all.
    const moviePageTwo = deferredResponse()
    onRoute('get', BROWSE_URL, (call) => {
      const type = call.params?.type
      const page = call.params?.page
      if (type === 'movie' && page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Film Sayfa Bir' })], has_next: true }) }
      }
      if (type === 'movie' && page === 2) return moviePageTwo.promise
      if (type === 'serie' && page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Dizi Sayfa Bir' })], has_next: true }) }
      }
      return { data: makeBrowseOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderBrowse()
    await screen.findByText('Film Sayfa Bir')

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await waitFor(() => {
      expect(browseCalls().filter((call) => call.params?.page === 2)).toHaveLength(1)
    })

    navigate('/discover?type=serie')
    await screen.findByText('Dizi Sayfa Bir')

    // The old filter set's page 2 arrives *after* the new one's page 1.
    await act(async () => {
      moviePageTwo.resolve({
        data: makeBrowseOut({
          items: [makeMediaItem({ title: 'Film Sayfa Iki' })],
          page: 2,
          has_next: true,
        }),
      })
    })

    expect(screen.queryByText('Film Sayfa Iki')).toBeNull()
    expect(screen.queryByText('Film Sayfa Bir')).toBeNull()
    expect(screen.getByText('Dizi Sayfa Bir')).toBeInTheDocument()
  })

  it('TestBrowsePageAsksTheNewFilterSetForItsOwnSecondPage', async () => {
    // The permanent damage of the race above: `page` had been advanced by the
    // abandoned request, so the next "load more" jumped to page 3 and the new
    // filter set's own page 2 was skipped forever.
    const moviePageTwo = deferredResponse()
    onRoute('get', BROWSE_URL, (call) => {
      const type = call.params?.type
      const page = call.params?.page
      if (type === 'movie' && page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Film Sayfa Bir' })], has_next: true }) }
      }
      if (type === 'movie' && page === 2) return moviePageTwo.promise
      if (type === 'serie' && page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Dizi Sayfa Bir' })], has_next: true }) }
      }
      if (type === 'serie' && page === 2) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Dizi Sayfa Iki' })], page: 2, has_next: false }) }
      }
      return { data: makeBrowseOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderBrowse()
    await screen.findByText('Film Sayfa Bir')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))
    await waitFor(() => {
      expect(browseCalls().filter((call) => call.params?.page === 2)).toHaveLength(1)
    })

    navigate('/discover?type=serie')
    await screen.findByText('Dizi Sayfa Bir')
    await act(async () => {
      moviePageTwo.resolve({ data: makeBrowseOut({ items: [], page: 2, has_next: true }) })
    })

    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    expect(await screen.findByText('Dizi Sayfa Iki')).toBeInTheDocument()
    const serieCalls = browseCalls().filter((call) => call.params?.type === 'serie')
    expect(serieCalls.map((call) => call.params?.page)).toEqual([1, 2])
  })

  it('TestBrowsePageCancelsThePendingPageWhenTheFilterSetChanges', async () => {
    // The AbortController only helps if the signal actually reaches the request.
    const moviePageTwo = deferredResponse()
    onRoute('get', BROWSE_URL, (call) => {
      if (call.params?.type === 'movie' && call.params?.page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Film Sayfa Bir' })], has_next: true }) }
      }
      if (call.params?.page === 2) return moviePageTwo.promise
      return { data: makeBrowseOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderBrowse()
    await screen.findByText('Film Sayfa Bir')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    const pending = browseCalls().find((call) => call.params?.page === 2)
    expect(pending?.signal).not.toBeNull()
    expect(pending?.signal?.aborted).toBe(false)

    navigate('/discover?type=serie')

    expect(pending?.signal?.aborted).toBe(true)
  })

  it('TestBrowsePageLoadsTheNewFilterSetFromTheRemountedSentinel', async () => {
    // The "wasted intersection" defect. The sentinel is unmounted with the
    // skeleton and remounted with the new results, and a fresh
    // IntersectionObserver always reports its initial state — so the first
    // event of the new filter set arrived while the abandoned page-2 request
    // was still marked in flight. A handler that disarmed the gate *before*
    // calling loadMore() consumed that event on a no-op: the gate was closed and
    // nothing had loaded.
    const moviePageTwo = deferredResponse()
    onRoute('get', BROWSE_URL, (call) => {
      const type = call.params?.type
      const page = call.params?.page
      if (type === 'movie' && page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Film Sayfa Bir' })], has_next: true }) }
      }
      if (type === 'movie' && page === 2) return moviePageTwo.promise
      if (type === 'serie' && page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Dizi Sayfa Bir' })], has_next: true }) }
      }
      if (type === 'serie' && page === 2) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Dizi Sayfa Iki' })], page: 2, has_next: false }) }
      }
      return { data: makeBrowseOut({ items: [], has_next: false }) }
    })

    const { navigate } = renderBrowse()
    await screen.findByText('Film Sayfa Bir')

    act(() => fireIntersection(sentinel(), true))
    await waitFor(() => {
      expect(browseCalls().filter((call) => call.params?.page === 2)).toHaveLength(1)
    })

    navigate('/discover?type=serie')
    await screen.findByText('Dizi Sayfa Bir')

    // The remounted sentinel reports its initial intersection. Page 2 of the
    // *new* filter set must load from it.
    act(() => fireIntersection(sentinel(), true))

    expect(await screen.findByText('Dizi Sayfa Iki')).toBeInTheDocument()
    expect(screen.queryByText('Film Sayfa Bir')).toBeNull()
  })

  it('TestBrowsePageDoesNotPageWhileTheSentinelStaysInTheBand', async () => {
    // The sentinel sits inside a `rootMargin: 400px` band, so after a page is
    // appended it is *still* intersecting and `isIntersecting` never goes false.
    // Without the re-arm gate the loader fired again with no user scroll, and on
    // desktop that pulled the whole catalogue.
    onRoute('get', BROWSE_URL, (call) => {
      if (call.params?.page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Sayfa Bir' })], has_next: true }) }
      }
      return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Sayfa Iki' })], page: 2, has_next: true }) }
    })

    renderBrowse()
    await screen.findByText('Sayfa Bir')

    act(() => fireIntersection(sentinel(), true))
    await screen.findByText('Sayfa Iki')
    expect(browseCalls().filter((call) => call.params?.page === 2)).toHaveLength(1)

    // Still in the band: no re-arm, so no third page.
    act(() => fireIntersection(sentinel(), true))
    act(() => fireIntersection(sentinel(), true))
    expect(browseCalls().filter((call) => call.params?.page === 3)).toHaveLength(0)

    // Leaving the band re-arms it.
    act(() => fireIntersection(sentinel(), false))
    act(() => fireIntersection(sentinel(), true))
    await waitFor(() => {
      expect(browseCalls().filter((call) => call.params?.page === 3)).toHaveLength(1)
    })
  })

  it('TestBrowsePageStopsPagingWhenTheUpstreamRepeatsTheSameRows', async () => {
    onRoute('get', BROWSE_URL, (call) => ({
      data: makeBrowseOut({
        // The same catalogue id on both pages: the factory mints a fresh one per
        // call, and a duplicate needs the same id to be a duplicate.
        items: [makeMediaItem({ id: 'tmdb:movie:1', title: 'Tekrar Eden Film' })],
        page: call.params?.page as number,
        has_next: true,
      }),
    }))

    renderBrowse()
    await screen.findByText('Tekrar Eden Film')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Daha fazla göster' })).toBeNull()
    })
  })

  it('TestBrowsePageStopsPagingOnAnEmptyPage', async () => {
    onRoute('get', BROWSE_URL, (call) => {
      if (call.params?.page === 1) {
        return { data: makeBrowseOut({ items: [makeMediaItem({ title: 'Film' })], has_next: true }) }
      }
      return { data: makeBrowseOut({ items: [], has_next: true }) }
    })

    renderBrowse()
    await screen.findByText('Film')
    await userEvent.click(screen.getByRole('button', { name: 'Daha fazla göster' }))

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Daha fazla göster' })).toBeNull()
    })
  })
})

describe('BrowsePage cards', () => {
  /**
   * The grid used to carry a per-card overlay — a copy-player-link button and a
   * download button — that indexed into the detail payload's `videos[]`. That
   * array came from the retired panel and is gone with it: browse answers with
   * TMDB metadata only, and a playable source is resolved per title on the
   * detail page. So a card offers exactly one thing, navigation.
   */
  it('TestBrowsePageCardsLinkToTheDetailPage', async () => {
    onRoute('get', BROWSE_URL, () => ({
      data: makeBrowseOut({ items: [makeMediaItem({ id: 'tmdb:movie:42', title: 'Bir Film' })] }),
    }))
    renderBrowse()

    const link = await screen.findByRole('link', { name: /Bir Film/ })
    expect(link).toHaveAttribute('href', '/media/tmdb:movie:42?type=movie')
  })
})

describe('BrowsePage accessibility', () => {
  it('TestBrowsePageAnnouncesTheResultCountThroughALiveRegion', async () => {
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [], total: 42 }) }))
    renderBrowse()

    const status = await screen.findByRole('status')
    expect(status).toHaveAttribute('aria-live', 'polite')
    expect(status).toHaveTextContent('42 sonuç')
  })

  it('TestBrowsePageHasNoAxeViolations', async () => {
    const { axe } = await import('../test/axe')
    onRoute('get', BROWSE_URL, () => ({ data: makeBrowseOut({ items: [makeMediaItem({ title: 'Erişilebilir Film' })] }) }))
    const { container } = renderBrowse()
    await screen.findByText('Erişilebilir Film')

    expect(await axe(container)).toHaveNoViolations()
  })
})
