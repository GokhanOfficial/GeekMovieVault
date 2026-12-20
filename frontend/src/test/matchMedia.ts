/**
 * Controllable `window.matchMedia`.
 *
 * jsdom's own implementation always reports `matches: false` and never fires
 * `change`, which would make `useBreakpoint` untestable: the hook would answer
 * "base" for a 1280px viewport and the test would pass for the wrong reason.
 * This stub stores one record per query string, so a test can move the
 * viewport with `setViewportWidth(1024)` and every subscriber of the matching
 * queries is notified.
 *
 * State is module-level on purpose: vitest gives each test *file* its own
 * module registry, so files cannot leak viewports into each other. Tests inside
 * one file should reset with `resetMatchMedia()` (afterEach) if they care.
 */
interface QueryRecord {
  matches: boolean
  listeners: Set<(event: MediaQueryListEvent) => void>
}

const records = new Map<string, QueryRecord>()

function evaluate(query: string, width: number): boolean {
  // The app only ever asks for `(min-width: Npx)` (see hooks/useBreakpoint.ts).
  // Anything else — a future `prefers-reduced-motion` check, say — is reported
  // as false rather than silently matching.
  const minWidth = /\(min-width:\s*(\d+)px\)/.exec(query)
  if (minWidth) return width >= Number(minWidth[1])
  return false
}

function record(query: string): QueryRecord {
  let existing = records.get(query)
  if (!existing) {
    existing = { matches: evaluate(query, currentWidth), listeners: new Set() }
    records.set(query, existing)
  }
  return existing
}

let currentWidth = 0

/** Width the stub pretends the viewport has. `0` = no breakpoint matched. */
export function setViewportWidth(width: number): void {
  currentWidth = width
  for (const [query, entry] of records) {
    const next = evaluate(query, width)
    if (next === entry.matches) continue
    entry.matches = next
    const event = { matches: next, media: query } as MediaQueryListEvent
    for (const listener of [...entry.listeners]) listener(event)
  }
}

export function getViewportWidth(): number {
  return currentWidth
}

/** Drops every listener and resets the pretend width. Call from afterEach. */
export function resetMatchMedia(): void {
  records.clear()
  currentWidth = 0
}

/** How many change listeners are currently attached to a query. */
export function matchMediaListenerCount(query: string): number {
  return records.get(query)?.listeners.size ?? 0
}

export function installMatchMediaStub(): void {
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    writable: true,
    value: (query: string): MediaQueryList => {
      const entry = record(query)
      const mql = {
        get matches() {
          return entry.matches
        },
        media: query,
        onchange: null,
        addEventListener: (type: string, listener: (event: MediaQueryListEvent) => void) => {
          if (type === 'change') entry.listeners.add(listener)
        },
        removeEventListener: (type: string, listener: (event: MediaQueryListEvent) => void) => {
          if (type === 'change') entry.listeners.delete(listener)
        },
        // Pre-2018 Safari API; the hook uses addEventListener, these only exist
        // so a dependency that reaches for them does not explode.
        addListener: (listener: (event: MediaQueryListEvent) => void) => entry.listeners.add(listener),
        removeListener: (listener: (event: MediaQueryListEvent) => void) => {
          entry.listeners.delete(listener)
        },
        dispatchEvent: () => true,
      }
      return mql as unknown as MediaQueryList
    },
  })
}
