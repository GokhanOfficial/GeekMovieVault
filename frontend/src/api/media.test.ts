import { describe, expect, it } from 'vitest'
import { BROWSE_SORTS, MEDIA_TYPES, toBrowseSort, toMediaType, toMediaTypeFilter } from './media'

/**
 * `toMediaTypeFilter` is what keeps `?type=Movie` from becoming a 400. The old
 * SearchPage cast the raw parameter (`searchParams.get('type') as MediaType |
 * ''`) and sent it verbatim, then reported the resulting 400 as "check your
 * connection" — a network diagnosis for a bad URL.
 */
describe('toMediaTypeFilter', () => {
  it('TestToMediaTypeFilterKeepsTheThreeTypesTheBackendAccepts', () => {
    for (const type of MEDIA_TYPES) {
      expect(toMediaTypeFilter(type)).toBe(type)
    }
  })

  it('TestToMediaTypeFilterIsCaseSensitive', () => {
    // Lower-casing the value would have been wrong too: `Movie` is not a
    // backend type, and guessing one is how a bad request hides behind a
    // working page.
    expect(toMediaTypeFilter('Movie')).toBe('')
    expect(toMediaTypeFilter('SERIE')).toBe('')
  })

  it('TestToMediaTypeFilterTreatsNothingAsNoFilter', () => {
    expect(toMediaTypeFilter(null)).toBe('')
    expect(toMediaTypeFilter(undefined)).toBe('')
    expect(toMediaTypeFilter('')).toBe('')
  })

  it('TestToMediaTypeFilterRejectsAnythingElse', () => {
    expect(toMediaTypeFilter('tv')).toBe('')
    expect(toMediaTypeFilter('movie ')).toBe('')
    expect(toMediaTypeFilter('toString')).toBe('')
    expect(toMediaTypeFilter('__proto__')).toBe('')
  })
})

describe('toMediaType', () => {
  it('TestToMediaTypeFallsBackToMovie', () => {
    // The detail page has no "no filter" state: every request needs a type.
    expect(toMediaType('serie')).toBe('serie')
    expect(toMediaType('Movie')).toBe('movie')
    expect(toMediaType(null)).toBe('movie')
    expect(toMediaType('')).toBe('movie')
  })
})

describe('toBrowseSort', () => {
  it('TestToBrowseSortKeepsTheFourAcceptedOrders', () => {
    for (const sort of BROWSE_SORTS) {
      expect(toBrowseSort(sort)).toBe(sort)
    }
  })

  it('TestToBrowseSortFallsBackToNewest', () => {
    // The backend answers 400 for an unknown order, and the discover page
    // reported that 400 as a connection problem — a network diagnosis for a
    // value the user never typed.
    expect(toBrowseSort('vibes')).toBe('newest')
    expect(toBrowseSort('RATING')).toBe('newest')
    expect(toBrowseSort(null)).toBe('newest')
    expect(toBrowseSort('')).toBe('newest')
  })
})
