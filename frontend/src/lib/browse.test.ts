import { describe, expect, it } from 'vitest'
import { appliedFilterNotice, mergePagedBrowse, readBrowse, resultCountLabel } from './browse'
import { makeBrowseOut, makeMediaItem } from '../test/factories'

/**
 * What this module is allowed to claim, and why the claims are this narrow.
 *
 * The previous version of this file carried three diagnoses — a bounded sort
 * window, its truncation, and the Korean union's partial/empty state — because
 * the retired upstream had no sort parameter and no Korean category, so the
 * server faked both and had to tell the page how badly. TMDB has `sort_by`, a
 * page number and `with_original_language`, so those diagnoses are gone rather
 * than kept as flags that can never be true: a always-false flag is a lie the
 * next reader builds on, and a test that pins one is the lie written down.
 *
 * Two questions survive, and both are about numbers a user can check:
 *
 *   - `total_exact` — is `total` a catalogue count, or just this page's size?
 *   - `applied_filters` — did the server actually query what the tab asked for?
 *
 * A client that renders an inexact total as an exact one promises a catalogue
 * count it does not have, and the response looks the same either way.
 */
describe('readBrowse', () => {
  it('TestReadBrowseKeepsAnExactTotal', () => {
    const reading = readBrowse(makeBrowseOut({ total: 120, total_exact: true }), undefined, '')

    expect(reading.total).toBe(120)
    expect(reading.totalExact).toBe(true)
  })

  it('TestReadBrowseDropsAnInexactTotalInsteadOfPassingItOn', () => {
    // `total` is the number a page would print as "X sonuç". Handing back a
    // non-exact one turns a page-local count into a claim about the catalogue,
    // so it is nulled here rather than flagged at the call site — one place to
    // get wrong instead of four.
    const reading = readBrowse(makeBrowseOut({ total: 60, total_exact: false }))

    expect(reading.totalExact).toBe(false)
    expect(reading.total).toBeNull()
    expect(reading.loaded).toBe(1)
  })

  it('TestReadBrowseTreatsAMissingTotalExactFlagAsInexact', () => {
    // A backend that stops sending `total_exact` must not be read as sending
    // `true`: the absent field is the unknown case, and the safe reading of an
    // unknown count is "this is what I have", not "this is everything".
    const data = makeBrowseOut()
    delete (data as { total_exact?: boolean }).total_exact

    expect(readBrowse(data).totalExact).toBe(false)
    expect(readBrowse(data).total).toBeNull()
  })

  it('TestReadBrowseCountsTheRowsWhenTheTotalIsUnknown', () => {
    const reading = readBrowse(
      makeBrowseOut({ items: [makeMediaItem(), makeMediaItem()], total: 0, total_exact: false }),
    )

    expect(reading.loaded).toBe(2)
    expect(reading.total).toBeNull()
  })

  it('TestReadBrowseIsSilentWhenTheServerAppliedTheRequestedType', () => {
    // `applied_filters.type` is echoed even for the empty string, so a plain
    // equality check is the whole rule; `''` vs `''` is agreement, not a
    // missing value.
    expect(readBrowse(makeBrowseOut({ applied_filters: { type: 'movie' } }), undefined, 'movie').typeMismatch).toBe('')
    expect(readBrowse(makeBrowseOut({ applied_filters: { type: '' } }), undefined, '').typeMismatch).toBe('')
  })

  it('TestReadBrowseNamesBothSidesOfASubstitutedType', () => {
    // The one diagnosis that still has a cause on the new backend: the server
    // echoing a different catalogue than the tab names means the rows on screen
    // are real but are not the ones the heading promised.
    const reading = readBrowse(makeBrowseOut({ applied_filters: { type: 'tv' } }), undefined, 'movie')

    expect(reading.typeMismatch).toBe('Sunucu "movie" yerine "tv" türünü uyguladı.')
  })

  it('TestReadBrowseReadsAnEmptyAppliedTypeAsAllTypes', () => {
    // "tüm türler" is what the empty string means, on both sides of the
    // comparison, so the notice must not print a pair of blank quotes.
    expect(readBrowse(makeBrowseOut({ applied_filters: { type: '' } }), undefined, 'movie').typeMismatch).toBe(
      'Sunucu "movie" yerine "tüm türler" türünü uyguladı.',
    )
    expect(readBrowse(makeBrowseOut({ applied_filters: { type: 'movie' } }), undefined, '').typeMismatch).toBe(
      'Sunucu "tüm türler" yerine "movie" türünü uyguladı.',
    )
  })

  it('TestReadBrowseIgnoresAnAppliedTypeItCannotCompare', () => {
    // `applied_filters` is `Record<string, unknown>`, so a number or an object
    // is representable. Comparing it with a string would always differ and
    // would put a permanent notice above a correct grid.
    expect(readBrowse(makeBrowseOut({ applied_filters: { type: 7 } }), undefined, 'movie').typeMismatch).toBe('')
    expect(readBrowse(makeBrowseOut({ applied_filters: {} }), undefined, 'movie').typeMismatch).toBe('')
  })

  it('TestReadBrowseSurvivesAMissingItemsArray', () => {
    // `items` is typed as a list but arrives over the wire; a null here must
    // read as zero rows rather than throwing before the grid renders.
    const data = makeBrowseOut()
    delete (data as { items?: unknown }).items

    expect(readBrowse(data).loaded).toBe(0)
  })
})

describe('readBrowse with a caller-supplied loaded count', () => {
  it('TestReadBrowsePrefersTheRowsTheCallerHasActuallyGot', () => {
    // `data.items` is one request's page. A caller that has already merged
    // earlier pages knows the real number, and reading the page length instead
    // is how a 36-row grid once announced "12 sonuç yüklendi".
    const page = makeBrowseOut({ items: [makeMediaItem(), makeMediaItem()] })

    expect(readBrowse(page, 36).loaded).toBe(36)
    // With no override the page length is still the right answer, which is what
    // every single-page caller relies on.
    expect(readBrowse(page).loaded).toBe(2)
  })

  it('TestReadBrowseDoesNotTreatAZeroOverrideAsAbsent', () => {
    // `0 ?? page.length` is 0 in JS, but a `||` would silently fall back to the
    // page length — and "we loaded nothing" is a real answer after a duplicate
    // page.
    expect(readBrowse(makeBrowseOut({ items: [makeMediaItem()] }), 0).loaded).toBe(0)
  })
})

describe('resultCountLabel', () => {
  it('TestResultCountLabelStatesAnExactTotalPlainly', () => {
    expect(resultCountLabel(readBrowse(makeBrowseOut({ total: 812, total_exact: true })))).toBe('812 sonuç')
  })

  it('TestResultCountLabelGroupsThousandsTheTurkishWay', () => {
    expect(resultCountLabel(readBrowse(makeBrowseOut({ total: 12_345, total_exact: true })))).toBe('12.345 sonuç')
  })

  it('TestResultCountLabelReadsTheServerCapAsAtLeast', () => {
    // 20001 is where the catalogue stops counting, not a number of titles.
    expect(resultCountLabel(readBrowse(makeBrowseOut({ total: 20_001, total_exact: true })))).toBe('20.000+ sonuç')
    expect(resultCountLabel(readBrowse(makeBrowseOut({ total: 20_000, total_exact: true })))).toBe('20.000 sonuç')
  })

  it('TestResultCountLabelCountsWhatWasLoadedWhenTheTotalIsUnknown', () => {
    const reading = readBrowse(makeBrowseOut({ items: [], total: 60, total_exact: false }))

    expect(resultCountLabel(reading)).toBe('0 sonuç yüklendi')
  })

  it('TestResultCountLabelNeverPrintsAnInexactTotal', () => {
    // The regression this guards: a bounded scan reporting `total: 20001` as
    // "20001 sonuç" over a grid holding one page. The qualifier is part of the
    // string so a caller that only wanted the number cannot drop it.
    const reading = readBrowse(makeBrowseOut({ total: 20001, total_exact: false }))

    expect(resultCountLabel(reading)).not.toContain('20001')
    expect(resultCountLabel(reading)).toContain('yüklendi')
  })
})

describe('mergePagedBrowse', () => {
  // The rule under test: a page-2 response is a continuation, not a second
  // reading. Progress fields describe the rows now on screen; warnings are
  // sticky, because a mismatch on page 1 is not undone by a clean page 2.

  it('TestMergedReadingTakesTheProgressFromTheNewPage', () => {
    const first = readBrowse(makeBrowseOut({ total: 812, total_exact: true }), 24)
    const next = readBrowse(makeBrowseOut({ items: [], total: 900, total_exact: true }), 0)

    const merged = mergePagedBrowse(first, next)

    expect(merged.total).toBe(900)
    expect(merged.loaded).toBe(0)
    expect(merged.totalExact).toBe(true)
  })

  it('TestMergedReadingKeepsTheGridInexactWhenEitherPageWas', () => {
    // A page-2 total is no more a catalogue count because page 1 had one, so
    // exactness is the conjunction. Taking the new page wholesale would let a
    // single exact page upgrade a count that was never exact.
    const inexact = readBrowse(makeBrowseOut({ total: 24, total_exact: false }))
    const exact = readBrowse(makeBrowseOut({ total: 812, total_exact: true }))

    expect(mergePagedBrowse(inexact, exact).totalExact).toBe(false)
    expect(mergePagedBrowse(exact, inexact).totalExact).toBe(false)
    expect(mergePagedBrowse(exact, exact).totalExact).toBe(true)
  })

  it('TestMergedReadingKeepsAPageOneTypeMismatch', () => {
    // The notice describes what the user asked for. A clean page 2 does not
    // mean page 1 was served from the right catalogue, and clearing the notice
    // would leave mismatched rows on screen under a heading that now looks fine.
    const mismatched = readBrowse(makeBrowseOut({ applied_filters: { type: 'tv' } }), undefined, 'movie')
    const clean = readBrowse(makeBrowseOut({ applied_filters: { type: 'movie' } }), undefined, 'movie')

    const merged = mergePagedBrowse(mismatched, clean)

    expect(merged.typeMismatch).toContain('"tv"')
  })

  it('TestMergedReadingReportsAMismatchIntroducedByTheNewPage', () => {
    // The other direction has to work too: a filter change mid-scroll that the
    // server honours differently is reported as soon as it happens.
    const clean = readBrowse(makeBrowseOut({ applied_filters: { type: 'movie' } }), undefined, 'movie')
    const mismatched = readBrowse(makeBrowseOut({ applied_filters: { type: 'tv' } }), undefined, 'movie')

    expect(mergePagedBrowse(clean, mismatched).typeMismatch).toContain('"tv"')
  })
})

describe('appliedFilterNotice', () => {
  it('TestAppliedFilterNoticeIsEmptyWhenTheServerAgrees', () => {
    const data = makeBrowseOut({ applied_filters: { type: 'movie', limit: 24 } })

    expect(appliedFilterNotice(data, { limit: 24, type: 'movie' })).toBe('')
  })

  it('TestAppliedFilterNoticeReportsAClampedLimit', () => {
    // The real clamp is the server's own maximum: `limit` is accepted up to 60
    // (handler/media.go maxLimit) and echoed clamped, so a page asking for 500
    // is told what it actually got. This is NOT TMDB's 20-row page — the server
    // echoes the requested limit unchanged in that case (verified against the
    // live stack: `?limit=24` answers `applied_filters.limit: 24, returned: 20`),
    // so a notice here would never fire for it.
    const data = makeBrowseOut({ applied_filters: { type: 'movie', limit: 60 } })

    expect(appliedFilterNotice(data, { limit: 500, type: 'movie' })).toBe(
      'Sunucu sayfa boyutunu 500 yerine 60 olarak uyguladı.',
    )
  })

  it('TestAppliedFilterNoticeStaysSilentWhenTmdbsPageIsSmallerThanRequested', () => {
    // The trap this pins: a 24-row page that receives 20 rows is the normal TMDB
    // answer, not a rejected filter, and the echo agrees with the request. A
    // notice here would sit permanently above every grid, which is how a real
    // warning stops being read.
    const data = makeBrowseOut({ applied_filters: { type: 'movie', limit: 24 }, returned: 20 })

    expect(appliedFilterNotice(data, { limit: 24, type: 'movie' })).toBe('')
  })

  it('TestAppliedFilterNoticeReportsASubstitutedType', () => {
    const data = makeBrowseOut({ applied_filters: { type: 'movie', limit: 24 } })

    expect(appliedFilterNotice(data, { limit: 24, type: 'serie' })).toContain('"serie" yerine "movie"')
  })

  it('TestAppliedFilterNoticePrefersTheLimitWhenBothDiffer', () => {
    // One notice at a time: the limit is the one the user can verify by
    // counting, and stacking two sentences above a grid reads as an error.
    const data = makeBrowseOut({ applied_filters: { type: 'tv', limit: 20 } })

    expect(appliedFilterNotice(data, { limit: 24, type: 'movie' })).toContain('sayfa boyutunu')
  })

  it('TestAppliedFilterNoticeIgnoresAnEchoItCannotCompare', () => {
    // A backend that stops echoing `limit` must not produce a permanent
    // complaint about a limit it never mentioned.
    expect(appliedFilterNotice(makeBrowseOut({ applied_filters: {} }), { limit: 24, type: 'movie' })).toBe('')
  })

  it('TestAppliedFilterNoticeIgnoresAMissingAppliedFiltersObject', () => {
    const data = makeBrowseOut()
    delete (data as { applied_filters?: unknown }).applied_filters

    expect(appliedFilterNotice(data, { limit: 24, type: 'movie' })).toBe('')
  })
})
