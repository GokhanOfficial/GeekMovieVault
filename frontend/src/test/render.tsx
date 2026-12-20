import type { ReactNode } from 'react'
import { act, render, type RenderResult } from '@testing-library/react'
import { MemoryRouter, useNavigate, type NavigateFunction } from 'react-router-dom'

/**
 * Router harness for component tests.
 *
 * `render` from testing-library is not enough on its own: every page in this
 * app uses `Link`/`useNavigate`/`useParams`, so it needs a router, and the
 * detail page re-runs its load effect when the route changes — which is how the
 * "an error must not stick" regression is exercised. `navigate()` therefore
 * wraps the router's own navigate in `act`, so the resulting effect flushes
 * before the assertion runs.
 */
export function renderWithRouter(ui: ReactNode, initialPath = '/'): RenderResult {
  return render(<MemoryRouter initialEntries={[initialPath]}>{ui}</MemoryRouter>)
}

export interface RouteHarness extends RenderResult {
  /** Navigate inside the MemoryRouter, flushing effects. */
  navigate: (to: string) => void
}

export function renderRoute(ui: ReactNode, initialPath: string): RouteHarness {
  // Ref-style holder instead of a `let`: TypeScript would narrow a closure
  // variable to `null` after the assignment block.
  const nav: { current: NavigateFunction | null } = { current: null }

  function CaptureNavigate() {
    nav.current = useNavigate()
    return null
  }

  const result = render(
    <MemoryRouter initialEntries={[initialPath]}>
      <CaptureNavigate />
      {ui}
    </MemoryRouter>,
  )

  return {
    ...result,
    navigate(to: string) {
      const navigate = nav.current
      if (!navigate) throw new Error('navigate() was called before the router mounted')
      act(() => {
        navigate(to)
      })
    },
  }
}

export { act }
