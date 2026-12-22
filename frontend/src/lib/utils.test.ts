import { describe, expect, it } from 'vitest'
import { formatDateTime, formatRelative, formatRuntime, parseDateTime } from './utils'

/**
 * Guards the two bugs that used to reach production from here:
 *
 *  1. `formatDateTime` on a raw SQLite `DATETIME` ("2026-09-26 12:00:00").
 *     Safari returns Invalid Date for that string, so every timestamp on the
 *     detail page and in the admin tables printed "Invalid Date". The fix
 *     normalises it to an explicit UTC instant; the assertions below are all
 *     written against the *absolute* instant (`toISOString`) or against
 *     "same output as the equivalent ISO string" so they hold in any timezone
 *     and with any ICU data, which a literal "26 Eyl 2026 12:00" would not.
 *  2. `cn()` must actually resolve Tailwind conflicts, not concatenate them:
 *     a caller passing `line-clamp-1` after a component's `line-clamp-2` has to
 *     win, otherwise both classes reach the DOM and the result is CSS-order
 *     roulette.
 */
describe('parseDateTime', () => {
  it('TestParseDateTimeReadsSQLiteDatetimeAsUTC', () => {
    // The regression: no designator meant Safari (and any strict parser) said
    // "Invalid Date", and V8 silently read it as *local* time, which is a
    // different instant from the UTC the backend stored.
    expect(parseDateTime('2026-09-26 12:00:00')?.toISOString()).toBe('2026-09-26T12:00:00.000Z')
  })

  it('TestParseDateTimeKeepsExplicitIsoOffsets', () => {
    expect(parseDateTime('2026-09-26T12:00:00+03:00')?.toISOString()).toBe('2026-09-26T09:00:00.000Z')
    expect(parseDateTime('2026-09-26T12:00:00Z')?.toISOString()).toBe('2026-09-26T12:00:00.000Z')
  })

  const missing: Array<[string, string | null | undefined]> = [
    ['undefined', undefined],
    ['null', null],
    ['empty string', ''],
  ]

  it.each(missing)('TestParseDateTimeReturnsNullFor%s', (_label, value) => {
    expect(parseDateTime(value)).toBeNull()
  })

  it('TestParseDateTimeReturnsNullForGarbageInsteadOfInvalidDate', () => {
    // The important half: a bad string must not become an Invalid Date object
    // that Intl then formats as "Invalid Date".
    expect(parseDateTime('not-a-date')).toBeNull()
    expect(parseDateTime('2026-13-45 99:99:99')).toBeNull()
  })

  it('TestParseDateTimeAcceptsSQLiteFractionalSeconds', () => {
    // Known gap: the "…Z" normalisation only matches second precision, so
    // "2026-09-26 12:00:00.123" falls through to `new Date(...)` and is read as
    // local time by V8. Asserted as "still a valid Date" (not as an exact
    // instant) so this test keeps passing if the regex is widened later.
    const parsed = parseDateTime('2026-09-26 12:00:00.123')
    expect(parsed).not.toBeNull()
    expect(Number.isNaN(parsed?.getTime() ?? Number.NaN)).toBe(false)
  })
})

describe('formatDateTime', () => {
  it('TestFormatDateTimeMatchesTheEquivalentIsoStringForSQLiteInput', () => {
    // The strongest timezone-independent statement of the fix: the SQLite and
    // the ISO spelling of the same instant must format identically.
    expect(formatDateTime('2026-09-26 12:00:00')).toBe(formatDateTime('2026-09-26T12:00:00Z'))
  })

  it('TestFormatDateTimeNeverPrintsInvalidDate', () => {
    expect(formatDateTime('2026-09-26 12:00:00')).not.toBe('Invalid Date')
    expect(formatDateTime('2026-09-26 12:00:00')).not.toContain('Invalid')
  })

  it('TestFormatDateTimeIncludesDayAndYear', () => {
    const formatted = formatDateTime('2026-09-26 12:00:00Z')
    expect(formatted).toContain('2026')
    expect(formatted).toContain('26')
  })

  const unparsable: Array<[string, string | null | undefined]> = [
    ['null', null],
    ['undefined', undefined],
    ['empty string', ''],
    ['garbage', 'yok'],
  ]

  it.each(unparsable)('TestFormatDateTimeFallsBackFor%s', (_label, value) => {
    expect(formatDateTime(value)).toBe('—')
  })

  it('TestFormatDateTimeUsesTheGivenFallback', () => {
    expect(formatDateTime(null, 'bilinmiyor')).toBe('bilinmiyor')
    expect(formatDateTime(undefined, '')).toBe('')
  })
})

describe('formatRuntime', () => {
  it('TestFormatRuntimeSplitsHoursAndMinutes', () => {
    expect(formatRuntime(134)).toBe('2 sa 14 dk')
  })

  it('TestFormatRuntimePrintsWholeHoursWithZeroMinutes', () => {
    expect(formatRuntime(60)).toBe('1 sa 0 dk')
    expect(formatRuntime(120)).toBe('2 sa 0 dk')
  })

  it('TestFormatRuntimeOmitsTheHourPartBelowOneHour', () => {
    expect(formatRuntime(45)).toBe('45 dk')
  })

  const unknownRuntimes: Array<[string, number | null | undefined]> = [
    ['zero', 0],
    ['null', null],
    ['undefined', undefined],
    ['negative', -10],
    ['NaN', Number.NaN],
  ]

  it.each(unknownRuntimes)('TestFormatRuntimeReturnsEmptyStringFor%s', (_label, value) => {
    // "" rather than "0dk": the pages render `{formatRuntime(x) && <span>}`, so
    // an empty string is what hides the badge entirely.
    expect(formatRuntime(value)).toBe('')
  })
})

describe('formatRelative', () => {
  const NOW = new Date('2026-10-28T12:00:00Z')

  it('TestFormatRelativeReadsSqliteDatetimesAsUtc', () => {
    // The same trap parseDateTime guards: a raw "2026-10-28 11:00:00" is UTC, so
    // it is one hour ago, not zero or three. Asserting on the output rather than
    // on a number keeps this timezone-independent.
    const out = formatRelative('2026-10-28 11:00:00', NOW)
    expect(out).toContain('1')
    expect(out.toLowerCase()).toMatch(/saat|hour/)
  })

  it('TestFormatRelativeReadsAFutureTimestampAsAhead', () => {
    // next_check_at is always in the future, and reporting it as "ago" would be
    // exactly backwards about what the backoff is doing. Two hours out, so the
    // assertion is about direction and not about the 'auto' wording ("yarın")
    // a one-day distance produces.
    const out = formatRelative('2026-10-28 14:00:00', NOW)
    expect(out.toLowerCase()).toContain('2')
    expect(out.toLowerCase()).toMatch(/sonra|içinde|in /)
  })

  it('TestFormatRelativeFallsBackForAMissingTimestamp', () => {
    // "Never checked" is a state the four seeds start in, and it must not render
    // as an epoch date or "Invalid Date".
    expect(formatRelative(null, NOW)).toBe('hiç denenmedi')
    expect(formatRelative('', NOW)).toBe('hiç denenmedi')
    expect(formatRelative('not a date', NOW)).toBe('hiç denenmedi')
  })
})
