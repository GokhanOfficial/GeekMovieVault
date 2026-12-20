/**
 * Controllable `IntersectionObserver`.
 *
 * jsdom has no IntersectionObserver at all, so `useIntersectionObserver`
 * (which is the whole point of the infinite-scroll sentinel) could only be
 * "tested" by asserting that a class was constructed. The stub below records
 * every construction and every `observe()` call, which makes the regression
 * that mattered actually assertable:
 *
 *   the old hook read `ref.current` inside a `useEffect`, so when the sentinel
 *   mounted *after* the first commit the effect had already run with `null` and
 *   `observe()` was never called — infinite scroll silently did nothing. A test
 *   that renders the sentinel conditionally and then asserts `observe()` ran is
 *   the guard for exactly that.
 *
 * Nothing fires on its own: a test decides when an element "enters" the
 * viewport via `fireIntersection(el, true)`.
 */
type ObserverRecord = {
  callback: IntersectionObserverCallback
  observed: Set<Element>
  options: IntersectionObserverInit | undefined
  instance?: IntersectionObserver
}

const observers = new Set<ObserverRecord>()

/** Observers that are currently watching `target` (usually zero or one). */
export function observersFor(target: Element): ObserverRecord[] {
  return [...observers].filter((observer) => observer.observed.has(target))
}

/**
 * Every element a live observer is watching. The infinite-scroll sentinel has
 * no accessible name and no test id, so a page test that wants to trip its
 * callback has to find it by the only thing that identifies it for certain:
 * something is observing it.
 */
export function observedTargets(): Element[] {
  const targets = new Set<Element>()
  for (const observer of observers) {
    for (const target of observer.observed) targets.add(target)
  }
  return [...targets]
}

/** How many observers exist — used to assert connect/disconnect behaviour. */
export function observerCount(): number {
  return observers.size
}

export function resetIntersectionObservers(): void {
  observers.clear()
}

function makeEntry(target: Element, isIntersecting: boolean): IntersectionObserverEntry {
  return {
    boundingClientRect: {} as DOMRectReadOnly,
    intersectionRatio: isIntersecting ? 1 : 0,
    intersectionRect: {} as DOMRectReadOnly,
    isIntersecting,
    rootBounds: null,
    target,
    time: 0,
  }
}

/**
 * Delivers a synthetic intersection to every observer watching `target`.
 * Wrapped in `act` by the caller (or not — the helper is act-free so a test
 * can batch several firings into one act).
 */
export function fireIntersection(target: Element, isIntersecting: boolean): void {
  const entry = makeEntry(target, isIntersecting)
  for (const observer of observersFor(target)) {
    observer.callback([entry], observer.instance as IntersectionObserver)
  }
}

export function installIntersectionObserverStub(): void {
  class IntersectionObserverStub implements IntersectionObserver {
    readonly root: Element | Document | null
    readonly rootMargin: string
    readonly thresholds: ReadonlyArray<number>
    private readonly record: ObserverRecord

    constructor(callback: IntersectionObserverCallback, options: IntersectionObserverInit = {}) {
      this.record = { callback, observed: new Set(), options, instance: this }
      this.root = (options.root as Element | null) ?? null
      this.rootMargin = options.rootMargin ?? '0%'
      this.thresholds = [options.threshold ?? 0].flat()
      observers.add(this.record)
    }

    observe(target: Element): void {
      this.record.observed.add(target)
    }

    unobserve(target: Element): void {
      this.record.observed.delete(target)
    }

    disconnect(): void {
      this.record.observed.clear()
      observers.delete(this.record)
    }

    takeRecords(): IntersectionObserverEntry[] {
      return []
    }
  }

  Object.defineProperty(globalThis, 'IntersectionObserver', {
    configurable: true,
    writable: true,
    value: IntersectionObserverStub,
  })
  Object.defineProperty(window, 'IntersectionObserver', {
    configurable: true,
    writable: true,
    value: IntersectionObserverStub,
  })
}
