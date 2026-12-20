import { afterEach, expect, it, vi } from 'vitest'
import { useState } from 'react'
import { act, render, screen } from '@testing-library/react'
import { useIntersectionObserver } from './useIntersectionObserver'
import {
  fireIntersection,
  observerCount,
  observersFor,
  resetIntersectionObservers,
} from '../test/intersection'

/**
 * The regression this hook exists for: the previous version read `ref.current`
 * inside a `useEffect`, and the infinite-scroll sentinel in SearchPage is
 * rendered *conditionally* — it only exists once there are results. The effect
 * therefore ran while `ref.current` was still `null`, `observe()` was never
 * called, and infinite scroll silently did nothing. A callback ref re-runs on
 * every mount of the node, which is the lifecycle an observer actually needs.
 *
 * The first test below is the whole point of this file: it mounts the sentinel
 * *after* the first commit and asserts that `observe()` still happened.
 */
afterEach(() => {
  resetIntersectionObservers()
})

function Sentinel({ show, onIntersect }: { show: boolean; onIntersect?: () => void }) {
  const { ref, isIntersecting } = useIntersectionObserver<HTMLDivElement>({ onIntersect })
  return (
    <div>
      {show ? (
        <div ref={ref} data-testid="sentinel" data-intersecting={String(isIntersecting)} />
      ) : (
        <p>yok</p>
      )}
    </div>
  )
}

it('TestIntersectionObserverObservesASentinelThatMountsLate', () => {
  const onIntersect = vi.fn()
  const { rerender } = render(<Sentinel show={false} onIntersect={onIntersect} />)
  expect(screen.queryByTestId('sentinel')).toBeNull()

  rerender(<Sentinel show onIntersect={onIntersect} />)

  const sentinel = screen.getByTestId('sentinel')
  // Regression guard: with the old ref-in-effect version this was 0 and the
  // hook never observed anything at all.
  expect(observersFor(sentinel)).toHaveLength(1)
})

it('TestIntersectionObserverCallsOnIntersectWhenTheSentinelEntersTheViewport', () => {
  const onIntersect = vi.fn()
  render(<Sentinel show onIntersect={onIntersect} />)
  const sentinel = screen.getByTestId('sentinel')

  act(() => fireIntersection(sentinel, true))

  expect(onIntersect).toHaveBeenCalledTimes(1)
  expect(sentinel).toHaveAttribute('data-intersecting', 'true')
})

it('TestIntersectionObserverReportsLeavingTheViewport', () => {
  const onIntersect = vi.fn()
  render(<Sentinel show onIntersect={onIntersect} />)
  const sentinel = screen.getByTestId('sentinel')

  act(() => fireIntersection(sentinel, true))
  act(() => fireIntersection(sentinel, false))

  expect(sentinel).toHaveAttribute('data-intersecting', 'false')
  // Fired once per *entry*, not once per direction change.
  expect(onIntersect).toHaveBeenCalledTimes(1)
})

it('TestIntersectionObserverDisconnectsOnUnmount', () => {
  // A leaked observer keeps its target (and the whole component subtree) alive
  // for the session; the row pagination unmounts sentinels constantly.
  const { unmount } = render(<Sentinel show />)
  expect(observerCount()).toBe(1)

  unmount()

  expect(observerCount()).toBe(0)
})

it('TestIntersectionObserverReconnectsWhenTheSentinelIsRemounted', () => {
  // Rows unmount and remount as the user pages: a fresh node must be observed
  // again, otherwise the second page never loads.
  const { rerender } = render(<Sentinel show />)
  rerender(<Sentinel show={false} />)
  rerender(<Sentinel show />)

  expect(observersFor(screen.getByTestId('sentinel'))).toHaveLength(1)
})

it('TestIntersectionObserverReobservesWhenItsOptionsChange', () => {
  // The returned ref is a useCallback keyed on the options, so React re-runs it
  // (null → node) and the hook re-observes with the new configuration.
  function Configurable({ threshold }: { threshold: number }) {
    const { ref } = useIntersectionObserver<HTMLDivElement>({ threshold })
    return <div ref={ref} data-testid="sentinel" data-threshold={threshold} />
  }

  const { rerender } = render(<Configurable threshold={0} />)
  rerender(<Configurable threshold={0.5} />)

  const observers = observersFor(screen.getByTestId('sentinel'))
  expect(observers).toHaveLength(1)
  expect(observers[0].options?.threshold).toBe(0.5)
})

it('TestIntersectionObserverForgetsTheOldIntersectionWhenItRebuildsItsObserver', () => {
  // Rebuilding the observer disconnects the old one, so the `true` it reported
  // is history. SearchPage arms its "leave the band and come back" gate from
  // `isIntersecting === false` (`if (isIntersecting) return; armed = true`), so
  // a stale `true` here keeps that gate closed until the *new* observer says
  // something — and a configuration the node never intersects may never say
  // anything. Unreachable in SearchPage today (rootMargin is a constant), which
  // is exactly why it needed a test of its own to stay fixed.
  function Configurable({ threshold }: { threshold: number }) {
    const { ref, isIntersecting } = useIntersectionObserver<HTMLDivElement>({ threshold })
    return (
      <div>
        <p data-testid="state">{String(isIntersecting)}</p>
        <div ref={ref} data-testid="sentinel" />
      </div>
    )
  }

  const { rerender } = render(<Configurable threshold={0} />)
  act(() => fireIntersection(screen.getByTestId('sentinel'), true))
  expect(screen.getByTestId('state')).toHaveTextContent('true')

  rerender(<Configurable threshold={0.5} />)

  expect(screen.getByTestId('state')).toHaveTextContent('false')
  // One live observer, watching the same node: the reset must not disconnect
  // the replacement or leave the target unwatched.
  expect(observersFor(screen.getByTestId('sentinel'))).toHaveLength(1)
})

it('TestIntersectionObserverClearsTheIntersectionWhenTheNodeGoesAway', () => {
  // The node is unmounted and remounted on every page of the infinite scroll.
  // Its `true` outlives it, and a caller that only reads `isIntersecting` would
  // still believe the sentinel is on screen after the observer is gone.
  function Remountable({ show }: { show: boolean }) {
    const { ref, isIntersecting } = useIntersectionObserver<HTMLDivElement>()
    return (
      <div>
        <p data-testid="state">{String(isIntersecting)}</p>
        {show ? <div ref={ref} data-testid="sentinel" /> : <p data-testid="gone">yok</p>}
      </div>
    )
  }

  const { rerender } = render(<Remountable show />)
  act(() => fireIntersection(screen.getByTestId('sentinel'), true))
  expect(screen.getByTestId('state')).toHaveTextContent('true')

  rerender(<Remountable show={false} />)
  expect(screen.getByTestId('state')).toHaveTextContent('false')
  expect(observerCount()).toBe(0)

  rerender(<Remountable show />)
  expect(screen.getByTestId('state')).toHaveTextContent('false')
  expect(observersFor(screen.getByTestId('sentinel'))).toHaveLength(1)
})

it('TestIntersectionObserverUsesTheLatestOnIntersectCallback', () => {
  // onIntersect is read through a ref so a caller passing an inline arrow
  // function does not tear down and rebuild the observer on every render.
  function WithCallback({ onIntersect }: { onIntersect: () => void }) {
    const [tick, setTick] = useState(0)
    const { ref } = useIntersectionObserver<HTMLDivElement>({ onIntersect: () => onIntersect() })
    return (
      <div>
        <button type="button" onClick={() => setTick(tick + 1)}>
          rerender
        </button>
        <div ref={ref} data-testid="sentinel" data-tick={tick} />
      </div>
    )
  }

  const first = vi.fn()
  const second = vi.fn()
  const { rerender } = render(<WithCallback onIntersect={first} />)
  rerender(<WithCallback onIntersect={second} />)

  act(() => fireIntersection(screen.getByTestId('sentinel'), true))

  expect(first).not.toHaveBeenCalled()
  expect(second).toHaveBeenCalledTimes(1)
})
