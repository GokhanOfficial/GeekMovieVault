import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  addRecentSearch,
  clearRecentSearches,
  matchedOriginalTitle,
  readRecentSearches,
  removeRecentSearch,
} from './recentSearches'
import { resetI18n, setLanguage } from '../i18n/core'

beforeEach(() => localStorage.clear())
afterEach(() => {
  vi.restoreAllMocks()
  resetI18n()
})

describe('recentSearches', () => {
  it('TestRecentSearchesKeepsTheNewestFirstWithoutDuplicates', () => {
    addRecentSearch('Dune')
    addRecentSearch('Batman')
    expect(addRecentSearch('  dune ')).toEqual(['dune', 'Batman'])
  })

  it('treats a dotted capital I as the same letter in every language', async () => {
    await setLanguage('en')
    addRecentSearch('İstanbul')
    expect(addRecentSearch('istanbul')).toEqual(['istanbul'])
  })

  it('TestRecentSearchesIsBounded', () => {
    for (let i = 0; i < 20; i++) addRecentSearch(`arama ${i}`)
    expect(readRecentSearches()).toHaveLength(8)
    expect(readRecentSearches()[0]).toBe('arama 19')
  })

  it('TestRecentSearchesIgnoresASingleLetter', () => {
    expect(addRecentSearch('a')).toEqual([])
  })

  it('TestRecentSearchesRemovesOneAndAll', () => {
    addRecentSearch('Dune')
    addRecentSearch('Batman')
    expect(removeRecentSearch('Dune')).toEqual(['Batman'])
    expect(clearRecentSearches()).toEqual([])
    expect(readRecentSearches()).toEqual([])
  })

  it('TestRecentSearchesSurvivesForeignAndBrokenStorage', () => {
    localStorage.setItem('recent-searches', '{"a":1}')
    expect(readRecentSearches()).toEqual([])
    localStorage.setItem('recent-searches', 'not json')
    expect(readRecentSearches()).toEqual([])
    localStorage.setItem('recent-searches', '["Dune", 4, ""]')
    expect(readRecentSearches()).toEqual(['Dune'])
  })

  it('TestRecentSearchesNeverThrowsWhenStorageIsBlocked', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    expect(readRecentSearches()).toEqual([])
    expect(() => addRecentSearch('Dune')).not.toThrow()
  })
})

describe('matchedOriginalTitle', () => {
  it('TestMatchedOriginalTitleExplainsATranslatedResult', () => {
    expect(matchedOriginalTitle('inception', 'Başlangıç', 'Inception')).toBe('Inception')
  })

  it('TestMatchedOriginalTitleStaysQuietWhenTheShownTitleMatches', () => {
    expect(matchedOriginalTitle('batman', 'The Batman', 'Batman Begins')).toBe('')
    expect(matchedOriginalTitle('dune', 'Dune', 'Dune')).toBe('')
    expect(matchedOriginalTitle('', 'Başlangıç', 'Inception')).toBe('')
  })

  it('TestMatchedOriginalTitleIgnoresDiacriticsAndTheTurkishI', () => {
    expect(matchedOriginalTitle('baslangic', 'Başlangıç', 'Inception')).toBe('')
    expect(matchedOriginalTitle('amelie', 'Amelie’nin Öyküsü Değil', 'Amélie')).toBe('')
    expect(matchedOriginalTitle('INCEPTION', 'Başlangıç', 'Inception')).toBe('Inception')
  })
})
