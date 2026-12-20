import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router-dom'
import { AuthProvider, useAuth } from './AuthContext'
import AuthOutageNotice from './AuthOutageNotice'
import { callsTo, deferredResponse, onRoute, recordedCalls, replyWith, replyWithError, resetApiMock } from '../test/apiMock'
import { renderWithRouter } from '../test/render'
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

  it('TestAuthProviderLogsOutWithoutAHardReload', async () => {
    replyWith('get', SESSION_URL, { user: USER })
    replyWith('post', '/auth/logout', {})
    function LogoutButton() {
      const { logout } = useAuth()
      return (
        <button type="button" onClick={logout}>
          çıkış
        </button>
      )
    }
    renderWithRouter(
      <AuthProvider>
        <Routes>
          <Route
            path="*"
            element={
              <>
                <Harness />
                <LogoutButton />
                <Location />
              </>
            }
          />
        </Routes>
      </AuthProvider>,
      '/home',
    )

    expect(await screen.findByText('user:demo-user')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'çıkış' }))

    expect(await screen.findByText('anonim')).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.getByTestId('path')).toHaveTextContent('/login')
    })
    expect(window.location.replace).not.toHaveBeenCalled()
    expect(recordedCalls().some((call) => call.url === '/auth/logout')).toBe(true)
    // Navigating must not re-run the bootstrap: `useNavigate` returns a new
    // identity per location, and depending on it asked for the session again right
    // after signing out, which signed the user straight back in.
    expect(callsTo(SESSION_URL)).toHaveLength(1)
  })

  it('TestAuthProviderFollowsFederatedLogoutRedirectAndClearsSessionOnLogoutFailure', async () => {
    const assign = vi.fn()
    Object.defineProperty(window, 'location', {
      value: { ...window.location, assign, replace: vi.fn() },
      configurable: true,
    })

    function LogoutButton() {
      const { logout } = useAuth()
      return <button type="button" onClick={logout}>çıkış</button>
    }

    // 1. Federated logout redirect_to calls window.location.assign.
    replyWith('get', SESSION_URL, { user: USER })
    replyWith('post', '/auth/logout', { redirect_to: 'https://auth.example.com/logout' })
    const first = renderWithRouter(
      <AuthProvider>
        <Harness />
        <LogoutButton />
      </AuthProvider>,
      '/home',
    )
    expect(await screen.findByText('user:demo-user')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'çıkış' }))
    await waitFor(() => expect(assign).toHaveBeenCalledWith('https://auth.example.com/logout'))
    expect(screen.getByText('anonim')).toBeInTheDocument()
    first.unmount()

    // 2. Failed POST /auth/logout still clears local user and redirects to /login.
    resetApiMock()
    replyWith('get', SESSION_URL, { user: USER })
    replyWithError('post', '/auth/logout', 'network down')
    renderWithRouter(
      <AuthProvider>
        <Routes>
          <Route
            path="*"
            element={
              <>
                <Harness />
                <LogoutButton />
                <Location />
              </>
            }
          />
        </Routes>
      </AuthProvider>,
      '/home',
    )
    expect(await screen.findByText('user:demo-user')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'çıkış' }))
    expect(await screen.findByText('anonim')).toBeInTheDocument()
    await waitFor(() => expect(screen.getByTestId('path')).toHaveTextContent('/login'))
  })
})
