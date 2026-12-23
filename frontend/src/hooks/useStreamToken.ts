import { useCallback, useEffect, useRef, useState } from 'react'
import { getStreamToken, type ShareTarget } from '../api/auth'
import { useT } from '../i18n'

/**
 * Lazy stream token.
 *
 * A shareable player link is only useful with `?token=`: the session cookie
 * does not travel with a URL pasted into another browser, and the proxy
 * answers 401 without it. `shareableUrl` used to take the token as an argument
 * and quietly omitted it when the value was still the empty string it started
 * with, so a user who clicked before the mount-time request finished got a
 * broken link *and* a "copied" confirmation.
 *
 * The token is therefore fetched on the click, where the user gesture that
 * needs it is unambiguous, and a failure is reported instead of hidden.
 */
export interface StreamTokenController {
  /**
   * Resolves with a token for `target`, rejecting when the request failed.
   * Concurrent calls for one target share a request, so a double click cannot
   * mint two tokens or abandon the first response.
   */
  getToken: (target: ShareTarget) => Promise<string>
  /** True while a request started from a click is in flight. */
  pending: boolean
  /** Non-empty after a failed request; cleared by the next attempt. */
  error: string
}

/**
 * The token is fetched on the first click, not at mount, and then reused for
 * that film or episode for the rest of the page visit. It is never reused for
 * another one: the server refuses a token outside the title it was made for.
 */
export function useStreamToken(): StreamTokenController {
  const [pending, setPending] = useState(false)
  const [failed, setFailed] = useState(false)
  const t = useT()
  const controllerRef = useRef<AbortController | null>(null)
  const inFlightRef = useRef<{ key: string; request: Promise<string> } | null>(null)
  const tokensRef = useRef(new Map<string, string>())

  // Leaving the page cancels a token request that is still open.
  useEffect(() => () => controllerRef.current?.abort(), [])

  const getToken = useCallback((target: ShareTarget): Promise<string> => {
    const key = [target.mediaId, target.type, target.season, target.episode].join('|')
    const cached = tokensRef.current.get(key)
    if (cached) return Promise.resolve(cached)

    const running = inFlightRef.current
    if (running?.key === key) return running.request
    // Another episode was asked for meanwhile; the newest click wins.
    controllerRef.current?.abort()

    setFailed(false)
    setPending(true)
    const controller = new AbortController()
    controllerRef.current = controller

    const request = getStreamToken(target, controller.signal)
      .then((res) => {
        tokensRef.current.set(key, res.data.token)
        return res.data.token
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted) {
          console.error('Stream token alınamadı', err)
          setFailed(true)
        }
        throw err
      })
      .finally(() => {
        // Identity check: a second click may already have installed its own
        // controller, and that run owns the flags from here on.
        if (controllerRef.current === controller) {
          controllerRef.current = null
          inFlightRef.current = null
          setPending(false)
        }
      })

    inFlightRef.current = { key, request }
    // A cached rejection is always re-observed by a caller that awaited it, but
    // an unhandled one would still be reported if the component unmounted
    // between the click and the response.
    request.catch(() => undefined)
    return request
  }, [])

  return { getToken, pending, error: failed ? t('sources.tokenFailed') : '' }
}
