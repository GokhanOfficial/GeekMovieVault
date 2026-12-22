import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router-dom'
import { AuthProvider, useAuth } from './AuthContext'
import AuthOutageNotice from './AuthOutageNotice'
import { callsTo, deferredResponse, onRoute, replyWith, replyWithError, resetApiMock } from '../test/apiMock'
import { kratosCalls, mockKratos } from '../test/kratosMock'
import { renderWithRouter } from '../test/render'
import { resetAuthConfig } from '../api/kratos'
import { getSessionNotice, setSessionNotice } from './sessionNotice'
import type { User } from '../api/auth'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const SESSION_URL = '/auth/session'
const ME_URL = '/auth/me'

const USER: User = {
  id: 1,
  username: 'demo-user',
  display_name: 'Demo User',
  is_admin: false,
  telegram_chat_id: null,
  created_at: '2026-01-01 00:00:00',
}

function httpError(status: number | null): Error {
  return Object.assign(new Error(status === null ? 'network down' : `status ${status}`), {
    isAxiosError: true,
    response: status === null ? undefined : { status, data: {} },
  })
}

/** Renders the context plus a probe for the parts a page depends on. */
function Harness() {
  const { user, loading, bootstrapError, retryBootstrap } = useAuth()
  return (
    <>
      <p data-testid="state">
        {loading ? 'yukleniyor' : user ? `user:${user.username}` : 'anonim'}
      </p>
      <p data-testid="outage">{bootstrapError ? bootstrapError.title : 'yok'}</p>
      <button type="button" onClick={retryBootstrap}>
        yeniden dene
      </button>
      <AuthOutageNotice />
    </>
  )
}

function renderAuth(initialPath = '/home') {
  return renderWithRouter(
    <AuthProvider>
      <Routes>
        <Route
          path="*"
          element={
            <>
              <Harness />
              <Location />
            </>
          }
        />
      </Routes>
    </AuthProvider>,
    initialPath,
  )
}

function Location() {
  const location = useLocation()
  return <p data-testid="path">{location.pathname}</p>
}

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  // Any hard navigation would throw in jsdom; that is exactly the assertion
  // the "no window.location.replace" tests rely on.
  delete (window as { location?: unknown }).location
  Object.defineProperty(window, 'location', {
    configurable: true,
    value: { pathname: '/home', replace: vi.fn(), assign: vi.fn(), href: 'http://localhost/home' },
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('AuthProvider bootstrap', () => {
  it('TestAuthProviderSignsTheUserInAndPassesTheSignal', async () => {
    replyWith('get', SESSION_URL, { user: USER })
    renderAuth()

    expect(await screen.findByText('user:demo-user')).toBeInTheDocument()
    const call = callsTo(SESSION_URL)[0]
    expect(call?.signal).not.toBeNull()
    expect(call?.signal?.aborted).toBe(false)
  })

  it('TestAuthProviderRoutesToTheLoginPageWithoutAHardReloadOnA401', async () => {
    // `window.location.replace('/login')` threw away the whole SPA, which is
    // the one thing client.ts's interceptor explicitly promises not to do.
    onRoute('get', SESSION_URL, () => {
      throw httpError(401)
    })
    renderAuth()

    expect(await screen.findByText('anonim')).toBeInTheDocument()
    // The router commits the new location in its own render, one tick after
    // `setUser(null)`, so the path is asserted by waiting rather than by
    // reading it in the same microtask.
    await waitFor(() => {
      expect(screen.getByTestId('path')).toHaveTextContent('/login')
    })
    expect(window.location.replace).not.toHaveBeenCalled()
  })

  it('TestAuthProviderReadsANullUserAsSignedOutWithoutAFailedRequest', async () => {
    // The QA finding: the first load of the login page logged a red 401. An
    // expired cookie reaches the page the same way, as a null user.
    replyWith('get', SESSION_URL, { user: null })
    renderAuth()

    expect(await screen.findByText('anonim')).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.getByTestId('path')).toHaveTextContent('/login')
    })
    expect(screen.getByTestId('outage')).toHaveTextContent('yok')
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(callsTo(ME_URL)).toHaveLength(0)
  })

  it('TestAuthProviderFallsBackToMeOnAServerWithoutTheSessionRoute', async () => {
    // A rolling deploy can put this frontend in front of the previous server.
    onRoute('get', SESSION_URL, () => {
      throw httpError(404)
    })
    replyWith('get', ME_URL, USER)
    renderAuth()

    expect(await screen.findByText('user:demo-user')).toBeInTheDocument()
    expect(callsTo(ME_URL)).toHaveLength(1)
    expect(callsTo(ME_URL)[0]?.signal).toBe(callsTo(SESSION_URL)[0]?.signal)
  })

  it('TestAuthProviderFallbackStillReadsA401AsSignedOut', async () => {
    onRoute('get', SESSION_URL, () => {
      throw httpError(404)
    })
    onRoute('get', ME_URL, () => {
      throw httpError(401)
    })
    renderAuth()

    await waitFor(() => {
      expect(screen.getByTestId('path')).toHaveTextContent('/login')
    })
    expect(screen.getByTestId('outage')).toHaveTextContent('yok')
  })

  it('TestAuthProviderFallbackStillReadsA5xxAsAnOutage', async () => {
    onRoute('get', SESSION_URL, () => {
      throw httpError(404)
    })
    onRoute('get', ME_URL, () => {
      throw httpError(502)
    })
    renderAuth()

    // findByTestId öğeyi ilk render'da (içerik 'yok') bulur; metin oturum isteği
    // düştükten sonra değişir. Yavaş makinede yarış olmasın diye metni bekle.
    await waitFor(() => {
      expect(screen.getByTestId('outage')).toHaveTextContent('Sunucuya ulaşılamıyor')
    })
    expect(screen.getByTestId('path')).toHaveTextContent('/home')
  })

  it('TestAuthProviderFallsBackOnlyOnA404', async () => {
    // An outage answered by a second request would double the load on a server
    // that is already failing.
    onRoute('get', SESSION_URL, () => {
      throw httpError(503)
    })
    renderAuth()

    expect(await screen.findByText('Sunucuya ulaşılamıyor', { selector: 'p' })).toBeInTheDocument()
    expect(callsTo(ME_URL)).toHaveLength(0)
  })

  it('TestAuthProviderTreatsARateLimitAsTemporaryNotAsSignedOut', async () => {
    // The session route is rate limited, unlike /auth/me. Sending a signed-in
    // viewer to the login form over a 429 would be a logout they did not ask for.
    onRoute('get', SESSION_URL, () => {
      throw Object.assign(new Error('status 429'), {
        isAxiosError: true,
        response: { status: 429, data: { code: 'rate_limited' }, headers: { 'retry-after': '7' } },
      })
    })
    renderAuth()

    expect(await screen.findByText(/7 saniye sonra tekrar dene/)).toBeInTheDocument()
    expect(screen.getByTestId('outage')).toHaveTextContent('Çok fazla istek gönderildi')
    expect(screen.getByTestId('path')).toHaveTextContent('/home')
  })

  it('TestAuthProviderShowsTheServersRetryHint', async () => {
    onRoute('get', SESSION_URL, () => {
      throw Object.assign(new Error('status 503'), {
        isAxiosError: true,
        response: { status: 503, data: { retry_after: 30 } },
      })
    })
    renderAuth()

    expect(await screen.findByText(/30 saniye sonra tekrar dene/)).toBeInTheDocument()
  })

  it('TestAuthProviderStaysOnThePageWhenTheServerIsUnreachable', async () => {
    // 5xx is not a signed-out state: the session may well still be valid.
    onRoute('get', SESSION_URL, () => {
      throw httpError(503)
    })
    renderAuth()

    // findByTestId öğeyi ilk render'da (içerik 'yok') bulur; metin oturum isteği
    // düştükten sonra değişir. Yavaş makinede yarış olmasın diye metni bekle.
    await waitFor(() => {
      expect(screen.getByTestId('outage')).toHaveTextContent('Sunucuya ulaşılamıyor')
    })
    // Nothing navigated away: a 5xx is not a signed-out state.
    await waitFor(() => {
      expect(screen.getByTestId('path')).toHaveTextContent('/home')
    })
  })

  it('TestAuthProviderTreatsAMissingResponseAsAnOutage', async () => {
    onRoute('get', SESSION_URL, () => {
      throw httpError(null)
    })
    renderAuth()

    // findByTestId öğeyi ilk render'da (içerik 'yok') bulur; metin oturum isteği
    // düştükten sonra değişir. Yavaş makinede yarış olmasın diye metni bekle.
    await waitFor(() => {
      expect(screen.getByTestId('outage')).toHaveTextContent('Sunucuya ulaşılamıyor')
    })
  })

  it('TestAuthProviderRetriesTheBootstrapAfterAnOutage', async () => {
    // The regression: getMe() ran once with no retry, so a two-second outage
    // while the app booted left the user on a page that could never recover on
    // its own — the only escape was a manual reload.
    let attempt = 0
    onRoute('get', SESSION_URL, () => {
      attempt += 1
      if (attempt === 1) throw httpError(502)
      return { data: { user: USER } }
    })
    renderAuth()

    // findByTestId öğeyi ilk render'da (içerik 'yok') bulur; metin oturum isteği
    // düştükten sonra değişir. Yavaş makinede yarış olmasın diye metni bekle.
    await waitFor(() => {
      expect(screen.getByTestId('outage')).toHaveTextContent('Sunucuya ulaşılamıyor')
    })

    await userEvent.click(screen.getByRole('button', { name: 'yeniden dene' }))

    expect(await screen.findByText('user:demo-user')).toBeInTheDocument()
    expect(screen.getByTestId('outage')).toHaveTextContent('yok')
    expect(callsTo(SESSION_URL)).toHaveLength(2)
  })

  it('TestAuthProviderOffersTheRetryThroughTheOutageNotice', async () => {
    let attempt = 0
    onRoute('get', SESSION_URL, () => {
      attempt += 1
      if (attempt === 1) throw httpError(500)
      return { data: { user: USER } }
    })
    renderAuth()

    // The visible affordance the user actually has, not the probe's button.
    const retry = await screen.findByRole('button', { name: 'Tekrar dene' })
    await userEvent.click(retry)

    await waitFor(() => {
      expect(screen.queryByTestId('outage')).toHaveTextContent('yok')
    })
  })

  it('TestAuthProviderIgnoresA4xxOtherThanUnauthorized', async () => {
    // A 403 from a proxy in front of the API says nothing about the session.
    onRoute('get', SESSION_URL, () => {
      throw httpError(403)
    })
    renderAuth()

    expect(await screen.findByText('anonim')).toBeInTheDocument()
    expect(screen.getByTestId('outage')).toHaveTextContent('yok')
  })

  it('TestAuthProviderCancelsTheBootstrapWhenItUnmounts', async () => {
    const pending = deferredResponse()
    onRoute('get', SESSION_URL, () => pending.promise)

    const { unmount } = renderAuth()
    const call = callsTo(SESSION_URL)[0]
    expect(call?.signal?.aborted).toBe(false)

    unmount()

    expect(call?.signal?.aborted).toBe(true)
    pending.resolve({ data: { user: USER } })
  })

  describe('logout', () => {
    const TOKEN = 'GET /_auth/self-service/logout/browser'
    const END = 'GET /_auth/self-service/logout'
    const issued = { status: 200, body: { logout_token: 'a+b' } }

    function LogoutButton() {
      const { logout } = useAuth()
      return (
        <button type="button" onClick={() => void logout()}>
          çıkış
        </button>
      )
    }

    async function signOut() {
      replyWith('get', '/auth/config', { kratos_public_url: '/_auth', portal_settings_url: null })
      replyWith('get', SESSION_URL, { user: USER })
      renderWithRouter(
        <AuthProvider>
          <Harness />
          <LogoutButton />
          <Location />
        </AuthProvider>,
        '/home',
      )
      expect(await screen.findByText('user:demo-user')).toBeInTheDocument()
      await userEvent.click(screen.getByRole('button', { name: 'çıkış' }))
    }

    beforeEach(() => {
      resetAuthConfig()
      setSessionNotice(null)
      replyWith('post', '/auth/logout', {})
    })
    afterEach(() => vi.unstubAllGlobals())

    it('ends the Kratos session and tells the server before the cookie is gone', async () => {
      const order: string[] = []
      mockKratos({ [TOKEN]: [issued], [END]: [{ status: 200 }] })
      onRoute('post', '/auth/logout', () => {
        order.push(...kratosCalls().map((call) => call.path), '/api/auth/logout')
        return { data: {} }
      })
      await signOut()

      expect(await screen.findByText('anonim')).toBeInTheDocument()
      await waitFor(() => expect(screen.getByTestId('path')).toHaveTextContent('/login'))
      expect(order).toEqual(['/_auth/self-service/logout/browser', '/api/auth/logout'])
      expect(kratosCalls().slice(-1)[0]?.path).toBe('/_auth/self-service/logout?token=a%2Bb')
      expect(window.location.replace).not.toHaveBeenCalled()
      // Navigating must not re-run the bootstrap: `useNavigate` returns a new
      // identity per location, and depending on it asked for the session again right
      // after signing out, which signed the user straight back in.
      expect(callsTo(SESSION_URL)).toHaveLength(1)
    })

    it('signs out although the server could not be told', async () => {
      mockKratos({ [TOKEN]: [issued], [END]: [{ status: 200 }] })
      replyWithError('post', '/auth/logout')
      await signOut()
      expect(await screen.findByText('anonim')).toBeInTheDocument()
    })

    it('treats a session that already ended as signed out', async () => {
      mockKratos({ [TOKEN]: [{ status: 401 }] })
      await signOut()
      expect(await screen.findByText('anonim')).toBeInTheDocument()
    })

    it.each([
      ['no token', { [TOKEN]: [{ status: 503 }] }],
      ['a refused token', { [TOKEN]: [issued], [END]: [{ status: 500 }] }],
      ['no connection', { [TOKEN]: [new TypeError('offline')] }],
    ])('does not claim a sign-out after %s', async (_name, script) => {
      mockKratos(script)
      await signOut()
      await waitFor(() => expect(getSessionNotice()).toBe('logoutFailed'))
      expect(screen.getByText('user:demo-user')).toBeInTheDocument()
      expect(screen.getByTestId('path')).toHaveTextContent('/home')
    })
  })
})
