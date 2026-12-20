import { useEffect, useState } from 'react'

/**
 * Viewport buckets, aligned 1:1 with the Tailwind `sm/md/lg/xl` breakpoints.
 * Anything that needs "how many columns fit" reads it from here, so a Tailwind
 * breakpoint change can never silently desync from the JS branch.
 */
const QUERIES = {
  md: '(min-width: 768px)',
  lg: '(min-width: 1024px)',
  xl: '(min-width: 1280px)',
} as const

export type Breakpoint = 'base' | keyof typeof QUERIES

function current(): Breakpoint {
  if (typeof window === 'undefined') return 'base'
  if (window.matchMedia(QUERIES.xl).matches) return 'xl'
  if (window.matchMedia(QUERIES.lg).matches) return 'lg'
  if (window.matchMedia(QUERIES.md).matches) return 'md'
  return 'base'
}

/**
 * Single subscription per breakpoint instead of one `resize` listener per row:
 * matchMedia only fires when the viewport actually crosses a boundary, so a
 * page with nine carousels costs nine cheap listeners rather than nine
 * unthrottled resize handlers running on every scroll-driven layout pass.
 */
export function useBreakpoint(): Breakpoint {
  const [breakpoint, setBreakpoint] = useState<Breakpoint>(current)

  useEffect(() => {
    const lists = Object.values(QUERIES).map((query) => window.matchMedia(query))
    const update = () => setBreakpoint(current())
    lists.forEach((mql) => mql.addEventListener('change', update))
    // The viewport may have crossed a boundary between the first render and this
    // effect; re-read once so the first paint is never stale.
    update()
    return () => lists.forEach((mql) => mql.removeEventListener('change', update))
  }, [])

  return breakpoint
}
