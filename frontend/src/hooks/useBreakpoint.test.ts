import { afterEach, expect, it } from 'vitest'
import { act, renderHook } from '@testing-library/react'
import { useBreakpoint } from './useBreakpoint'
import { matchMediaListenerCount, resetMatchMedia, setViewportWidth } from '../test/matchMedia'

/**
 * The homepage derives its carousel geometry (ITEMS_PER_VIEW) from this hook,
 * and a wrong answer means "6 cards fit" on a 375px phone. It used to register
 * one `resize` listener per row and to read `window.innerWidth`, which drifted
 * from the Tailwind breakpoints; it now reads matchMedia, so the thing worth
 * protecting is that the JS buckets and the CSS buckets agree.
 *
 * The hook is only testable because `src/test/matchMedia.ts` replaces jsdom's
 * always-false matchMedia with one a test can move — otherwise every assertion
 * here would pass for the wrong reason ("base" everywhere).
 */
afterEach(() => {
  resetMatchMedia()
})

const CASES: Array<[number, string]> = [
  [375, 'base'],
  [767, 'base'],
  [768, 'md'],
  [1023, 'md'],
  [1024, 'lg'],
  [1279, 'lg'],
  [1280, 'xl'],
  [1920, 'xl'],
]

for (const [width, expected] of CASES) {
  it(`TestUseBreakpointReports${expected}At${width}px`, () => {
    setViewportWidth(width)
    const { result } = renderHook(() => useBreakpoint())
    expect(result.current).toBe(expected)
  })
}

it('TestUseBreakpointFollowsTheViewportAcrossBoundaries', () => {
  setViewportWidth(375)
  const { result } = renderHook(() => useBreakpoint())
  expect(result.current).toBe('base')

  act(() => setViewportWidth(1024))
  expect(result.current).toBe('lg')

  act(() => setViewportWidth(375))
  expect(result.current).toBe('base')
})

it('TestUseBreakpointUsesOneListenerPerBreakpointAndRemovesThemOnUnmount', () => {
  // The old implementation attached a resize listener per carousel row; the
  // point of matchMedia is one cheap subscription per boundary, per consumer.
  const { unmount } = renderHook(() => useBreakpoint())
  const queries = ['(min-width: 768px)', '(min-width: 1024px)', '(min-width: 1280px)']
  for (const query of queries) {
    expect(matchMediaListenerCount(query)).toBe(1)
  }

  unmount()

  for (const query of queries) {
    expect(matchMediaListenerCount(query)).toBe(0)
  }
})
