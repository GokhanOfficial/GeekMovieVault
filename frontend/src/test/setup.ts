import { afterEach, vi } from 'vitest'
import { cleanup } from '@testing-library/react'
import '@testing-library/jest-dom/vitest'
import { installMatchMediaStub } from './matchMedia'
import { installIntersectionObserverStub } from './intersection'
// Registers `toHaveNoViolations` for every test file.
import './axe'

/**
 * Vitest setup, loaded through `test.setupFiles` in vite.config.ts.
 *
 * jsdom implements enough DOM to render React but not enough of the *platform*
 * that this app leans on: the two viewport/visibility observers, the clipboard
 * and the scroll APIs are all missing and would throw a bare
 * "Element.prototype.scrollIntoView is not a function" in the middle of a
 * component. Everything installed here is a no-op stub except matchMedia and
 * IntersectionObserver, which are *controllable* (see matchMedia.ts /
 * intersection.ts) because `useBreakpoint` and `useIntersectionObserver` can
 * only be tested if a test can move the viewport and trip a callback.
 */
installMatchMediaStub()
installIntersectionObserverStub()

// The suite asserts Turkish text, so its visitor reads Turkish; jsdom's own
// default is en-US, which would start every page in English.
Object.defineProperty(navigator, 'languages', { configurable: true, value: ['tr-TR'] })

// `globals: false` also means testing-library's automatic cleanup never
// registers itself, so the container of one test would leak into the next.
afterEach(cleanup)

// ResizeObserver: stubbed, not asserted on. Nothing in src/ subscribes to it
// today; a future component that does gets a working no-op instead of a crash.
class ResizeObserverStub implements ResizeObserver {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}
globalThis.ResizeObserver = ResizeObserverStub

// jsdom has no layout engine, so these are no-ops. Only the *existence* of the
// methods matters; a test that needs to assert on them overrides them.
Element.prototype.scrollIntoView ??= function scrollIntoView() {
  /* no layout in jsdom */
}
window.scrollTo ??= function scrollTo() {
  /* no layout in jsdom */
}

// MediaDetailPage/SearchPage copy links through navigator.clipboard. A vi.fn
// keeps `toHaveBeenCalledWith` available in the page tests.
if (!navigator.clipboard) {
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    writable: true,
    value: {
      writeText: vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined),
      readText: vi.fn<() => Promise<string>>().mockResolvedValue(''),
    },
  })
}
