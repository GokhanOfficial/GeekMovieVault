import { useEffect, useRef } from 'react'

const DEFAULT_MIN_INTERVAL_MS = 15_000

/**
 * Runs a quiet refresh when the viewer returns to a hidden tab, or refocuses
 * the window after `minIntervalMs` has elapsed since the last run.
 */
export function useRevalidateOnFocus(
  revalidate: () => void,
  { enabled = true, minIntervalMs = DEFAULT_MIN_INTERVAL_MS }: { enabled?: boolean; minIntervalMs?: number } = {},
) {
  const latest = useRef(revalidate)
  useEffect(() => {
    latest.current = revalidate
  })

  const lastRunRef = useRef(0)
  const wasHiddenRef = useRef(false)

  useEffect(() => {
    if (!enabled) return
    lastRunRef.current = Date.now()
    wasHiddenRef.current = document.visibilityState === 'hidden'

    const onVisibility = () => {
      if (document.visibilityState === 'hidden') {
        wasHiddenRef.current = true
        return
      }
      if (!wasHiddenRef.current) return
      wasHiddenRef.current = false
      const now = Date.now()
      if (now - lastRunRef.current < Math.min(1_000, minIntervalMs)) return
      lastRunRef.current = now
      latest.current()
    }

    const onFocus = () => {
      if (document.visibilityState === 'hidden') return
      const now = Date.now()
      if (now - lastRunRef.current < minIntervalMs) return
      lastRunRef.current = now
      latest.current()
    }

    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('focus', onFocus)
    return () => {
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('focus', onFocus)
    }
  }, [enabled, minIntervalMs])
}
