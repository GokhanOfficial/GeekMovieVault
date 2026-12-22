import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import axios, { type AxiosResponse } from 'axios'
import { applyPreferredLanguage, useT } from '../i18n'
import { getMe, getSession, type Session, type User } from '../api/auth'
import { logout as kratosLogout } from '../api/kratos'
import { setSessionNotice } from './sessionNotice'

export interface AuthBootstrapError {
  status: number | null
  title: string
  detail: string
  retryAfter?: number | null
  cloudflareError?: boolean
}

interface AuthContextType {
  user: User | null
  loading: boolean
  bootstrapError: AuthBootstrapError | null
  setUser: React.Dispatch<React.SetStateAction<User | null>>
  /** Re-runs the session bootstrap after a transient server failure. */
  retryBootstrap: () => void
  /** Asks again who is signed in, after a sign-in, and returns the answer. */
  refresh: () => Promise<Session>
  /** Leaves the user signed in, with a notice, when Kratos cannot end the session. */
  logout: () => Promise<void>
}

const AuthContext = createContext<AuthContextType>({
  user: null,
  loading: true,
  bootstrapError: null,
  setUser: () => {},
  retryBootstrap: () => {},
  refresh: () => Promise.reject(new Error('no AuthProvider')),
  logout: () => Promise.resolve(),
})

/**
 * The current session. A server from before /auth/session answers 404,
 * and during a rolling deploy this frontend can be in front of one.
 */
async function loadSession(signal?: AbortSignal): Promise<Session> {
  try {
    const { data } = await getSession(signal)
    const user = data?.user ?? null
    return { ...data, user: user && data.pending_approval ? { ...user, pending_approval: true } : user }
  } catch (err) {
    if (axios.isAxiosError(err) && err.response?.status === 404) return { user: (await getMe(signal)).data }
    throw err
  }
}

/** The server's wait hint in seconds: our JSON body, or the rate limiter's header. */
function retryAfterOf(response: AxiosResponse | undefined): number | null {
  const fromBody: unknown = response?.data?.retry_after
  if (typeof fromBody === 'number') return fromBody
  const seconds = Number(response?.headers?.['retry-after'])
  return Number.isFinite(seconds) && seconds > 0 ? seconds : null
}

export const AuthProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [user, setUser] = useState<User | null>(null)
  const [loading, setLoading] = useState(true)
  // Only the facts are kept; the wording is chosen at render so it follows the language.
  const [outage, setOutage] = useState<Omit<AuthBootstrapError, 'title' | 'detail'> | null>(null)
  const t = useT()
  const [attempt, setAttempt] = useState(0)
  const navigate = useNavigate()
  // `useNavigate` hands back a new function identity on every location change.
  // Depending on it re-ran the whole bootstrap on every navigation — a logout
  // bounced the user to /login and immediately asked who is signed in again, which
  // re-signed them in.
  const navigateRef = useRef(navigate)
  useEffect(() => {
    navigateRef.current = navigate
  }, [navigate])

  // Same reason: read where the visitor is without re-running the bootstrap.
  const location = useLocation()
  const pathRef = useRef('')
  pathRef.current = location.pathname === '/login' ? '' : location.pathname + location.search

  const retryBootstrap = useCallback(() => setAttempt((n) => n + 1), [])

  useEffect(() => {
    const controller = new AbortController()
    // Remembers the requested page; already on the form, there is nothing to do.
    const askToSignIn = () => {
      if (pathRef.current) navigateRef.current('/login', { replace: true, state: { from: pathRef.current } })
    }
    setLoading(true)
    setOutage(null)
    // Cancellable and re-runnable. The old effect ran once with no signal and
    // no retry: a two-second outage while the app booted left the user on a
    // page that would never recover on its own, and the only escape was a
    // manual reload.
    loadSession(controller.signal)
      .then(async ({ user: loaded }) => {
        if (controller.signal.aborted) return
        // Before anything signed-in is painted, so it does not flash in another language.
        const switching = applyPreferredLanguage(loaded?.ui_language)
        if (switching) await switching
        if (controller.signal.aborted) return
        setUser(loaded)
        setOutage(null)
        if (loaded === null || loaded.pending_approval) askToSignIn()
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        if (!axios.isAxiosError(err)) return
        const status = err.response?.status ?? null
        // 401 is /auth/me's way of saying nobody is signed in. Route through the
        // router instead of `window.location.replace`, which threw away the whole
        // SPA — the one thing client.ts's interceptor explicitly promises not to do.
        if (status === 401) {
          setUser(null)
          askToSignIn()
          return
        }
        // A 429 says nothing about the session either, so it must not end in a
        // redirect to the login form.
        const limited = status === 429
        if (status !== null && status < 500 && !limited) return
        setOutage({
          status,
          retryAfter: retryAfterOf(err.response),
          cloudflareError: err.response?.data?.cloudflare_error === true,
        })
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [attempt])

  const refresh = useCallback(async () => {
    const session = await loadSession()
    await applyPreferredLanguage(session.user?.ui_language)
    setUser(session.user)
    return session
  }, [])

  const logout = useCallback(async () => {
    try {
      await kratosLogout()
    } catch {
      // Saying "signed out" here would leave an open session on a shared computer.
      setSessionNotice('logoutFailed')
      return
    }
    setSessionNotice(null)
    setUser(null)
    navigateRef.current('/login', { replace: true })
  }, [])

  const bootstrapError: AuthBootstrapError | null = useMemo(() => {
    if (!outage) return null
    const limited = outage.status === 429
    return {
      ...outage,
      title: t(limited ? 'auth.outage.limitedTitle' : 'auth.outage.unreachableTitle'),
      detail: t(limited ? 'auth.outage.limitedDetail' : 'auth.outage.unreachableDetail'),
    }
  }, [outage, t])

  return (
    <AuthContext.Provider value={{ user, loading, bootstrapError, setUser, retryBootstrap, refresh, logout }}>
      {children}
    </AuthContext.Provider>
  )
}

export const useAuth = () => useContext(AuthContext)
