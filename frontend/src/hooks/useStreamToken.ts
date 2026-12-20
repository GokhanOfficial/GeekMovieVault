import { useCallback, useEffect, useRef, useState } from 'react'
import { getStreamToken } from '../api/auth'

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
const TOKEN_ERROR = 'Oynatıcı bağlantısı oluşturulamadı: sunucudan yetkilendirme kodu alınamadı. Tekrar dene.'

export interface StreamTokenController {
  /**
   * Resolves with a usable token, rejecting when the request failed. Concurrent
   * calls share one request, so a double click cannot mint two tokens or
   * abandon the first response.
   */
  getToken: () => Promise<string>
  /** True while a request started from a click is in flight. */
  pending: boolean
  /** Non-empty after a failed request; cleared by the next attempt. */
  error: string
}

/**
 * The token is fetched on the first click, not at mount, and then reused for
 * the rest of the page visit: a season of twelve episodes is one request, not
 * twelve, and nothing is requested for a page that is only browsed.
 */
export function useStreamToken(): StreamTokenController {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const controllerRef = useRef<AbortController | null>(null)
  const inFlightRef = useRef<Promise<string> | null>(null)
  const tokenRef = useRef<string | null>(null)

  // Leaving the page cancels a token request that is still open.
  useEffect(() => () => controllerRef.current?.abort(), [])

  const getToken = useCallback((): Promise<string> => {
    const cached = tokenRef.current
    if (cached) return Promise.resolve(cached)

    const running = inFlightRef.current
    if (running) return running

    setError('')
    setPending(true)
    const controller = new AbortController()
    controllerRef.current = controller

    const request = getStreamToken(controller.signal)
      .then((res) => {
        tokenRef.current = res.data.token
        return res.data.token
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted) {
          console.error('Stream token alınamadı', err)
          setError(TOKEN_ERROR)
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

    inFlightRef.current = request
    // A cached rejection is always re-observed by a caller that awaited it, but
    // an unhandled one would still be reported if the component unmounted
    // between the click and the response.
    request.catch(() => undefined)
    return request
  }, [])

  return { getToken, pending, error }
}
