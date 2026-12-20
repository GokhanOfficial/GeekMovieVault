import { useEffect } from 'react'

const BASE = 'Movie Archive'

/** Names the tab after what is on screen, and restores the app name on leave. */
export function useDocumentTitle(title?: string | null, enabled = true) {
  useEffect(() => {
    if (!enabled) return
    document.title = title ? `${title} | ${BASE}` : BASE
    return () => {
      document.title = BASE
    }
  }, [title, enabled])
}
