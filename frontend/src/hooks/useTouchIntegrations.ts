import { useEffect, useRef } from 'react'
import { touchIntegrations } from '../api/tracking'

/**
 * Tells the server the viewer is on the site, which lets it start a due sync.
 * Fires once per `key` (null = not yet, e.g. signed out). The ref outlives the
 * simulated remount of StrictMode effects, so a dev double-run sends one call.
 * The server applies the rate limit.
 */
export function useTouchIntegrations(key: string | null): void {
  const lastKey = useRef<string | null>(null)
  useEffect(() => {
    if (key === null) {
      // Signed out: the next sign-in in this tab counts as a new visit.
      lastKey.current = null
      return
    }
    if (lastKey.current === key) return
    lastKey.current = key
    touchIntegrations()
  }, [key])
}
