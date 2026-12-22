import { describe, expect, it } from 'vitest'
import type { CrewMember } from '../../api/media'
import {
  accusative,
  creditLines,
  episodeTitle,
  formatAirDate,
  formatClock,
  isUpcoming,
  remainingLabel,
  statusLabel,
} from './detailCopy'

describe('detailCopy', () => {
  it('TestAccusativeFollowsTheSpokenNumber', () => {
    expect([1, 2, 3, 6, 9, 10, 20, 34, 40, 60, 100, 1000].map(accusative)).toEqual([
      "1'i",
      "2'yi",
      "3'ü",
      "6'yı",
      "9'u",
      "10'u",
      "20'yi",
      "34'ü",
      "40'ı",
      "60'ı",
      "100'ü",
      "1000'i",
    ])
  })

  it('TestFormatAirDateNamesTheCalendarDayInTurkish', () => {
    expect(formatAirDate('2009-03-08')).toBe('8 Mart 2009')
    expect(formatAirDate('')).toBe('')
  })

  it('TestIsUpcomingComparesCalendarDays', () => {
    const now = new Date('2026-11-25T12:00:00Z')
    expect(isUpcoming('2026-11-26', now)).toBe(true)
    expect(isUpcoming('2026-11-25', now)).toBe(false)
    expect(isUpcoming('', now)).toBe(false)
  })

  it('TestStatusLabelTranslatesAndPassesUnknownsThrough', () => {
    expect(statusLabel('Returning Series')).toBe('Devam ediyor')
    expect(statusLabel('Yepyeni')).toBe('Yepyeni')
  })

  it('TestClockAndRemaining', () => {
    expect(formatClock(1390)).toBe('23:10')
    expect(formatClock(3723)).toBe('1:02:03')
    expect(remainingLabel(0, 0)).toBe('')
    expect(remainingLabel(600, 4920)).toBe('1 sa 12 dk kaldı')
  })

  it('TestEpisodeTitleDropsTmdbsFillerName', () => {
    expect(episodeTitle(1, 12, '12. Bölüm')).toBe('1. sezon 12. bölüm')
    expect(episodeTitle(2, 5, 'Ayrılık')).toBe('2. sezon 5. bölüm: Ayrılık')
  })

  it('TestCreditLinesBillInOrderAndMergeRoles', () => {
    const person = (name: string, job: string): CrewMember => ({ id: 1, name, job, department: '', profile: '' })
    expect(
      creditLines([
        person('Kurgucu', 'Editor'),
        person('Yazar', 'Writer'),
        person('Yazar', 'Screenplay'),
        person('Dublör', 'Stunts'),
        person('Yön', 'Director'),
      ]),
    ).toEqual([
      { label: 'Yönetmen', names: ['Yön'] },
      { label: 'Senaryo', names: ['Yazar'] },
      { label: 'Kurgu', names: ['Kurgucu'] },
    ])
  })
})
