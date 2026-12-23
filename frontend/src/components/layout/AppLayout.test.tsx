import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router-dom'
import AppLayout from './AppLayout'
import { renderRoute } from '../../test/render'
import type { User } from '../../api/auth'
import { resetAuthConfig } from '../../api/kratos'
import { t } from '../../i18n'
import { callsTo, replyWith, resetApiMock } from '../../test/apiMock'

type AuthState = {
  user: User | null
  loading: boolean
  bootstrapError: { status: number | null; title: string; detail: string } | null
  retryBootstrap: () => void
  logout: () => void
}

const authState: { current: AuthState } = {
  current: { user: null, loading: false, bootstrapError: null, retryBootstrap: vi.fn(), logout: vi.fn() },
}

vi.mock('../../auth/AuthContext', () => ({ useAuth: () => authState.current }))
vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const USER: User = {
  id: 1,
  username: 'demo-user',
  display_name: 'Demo User',
  is_admin: false,
  telegram_chat_id: null,
  created_at: '2026-01-01 00:00:00',
}

const OUTAGE = {
  status: 503,
  title: 'Sunucuya ulaşılamıyor',
  detail: 'Şu anda sistemde geçici bir sorun var. Birkaç dakika sonra tekrar dene.',
}

function renderShell(initialPath = '/home') {
  return renderRoute(
    <Routes>
      <Route element={<AppLayout />}>
        <Route path="/home" element={<p>anasayfa içeriği</p>} />
        <Route path="/favorites" element={<p>favoriler içeriği</p>} />
        <Route path="/discover" element={<p>keşfet içeriği</p>} />
      </Route>
      <Route path="/login" element={<p>giriş sayfası</p>} />
    </Routes>,
    initialPath,
  )
}

beforeEach(() => {
  resetApiMock()
  authState.current = { user: null, loading: false, bootstrapError: null, retryBootstrap: vi.fn(), logout: vi.fn() }
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('AppLayout auth gate', () => {
  it('TestAppLayoutRendersTheShellForASignedInUser', async () => {
    authState.current = { ...authState.current, user: USER }
    renderShell()

    expect(await screen.findByText('anasayfa içeriği')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Movie Archive ana sayfa/ })).toBeInTheDocument()
  })

  it('TestAppLayoutTellsTheServerOnceWhenASignedInUserArrives', async () => {
    replyWith('post', '/user/integrations/touch', null)
    authState.current = { ...authState.current, user: USER }
    const { navigate } = renderShell()

    await screen.findByText('anasayfa içeriği')
    expect(callsTo('/user/integrations/touch')).toHaveLength(1)

    // Moving around the app is not a new visit; the layout stays mounted.
    navigate('/discover')
    await screen.findByText('keşfet içeriği')
    expect(callsTo('/user/integrations/touch')).toHaveLength(1)
  })

  it('TestAppLayoutDoesNotTouchForASignedOutUser', async () => {
    renderShell()
    await screen.findByText('giriş sayfası')
    expect(callsTo('/user/integrations/touch')).toHaveLength(0)
  })

  it('TestAppLayoutDoesNotTouchForAnAccountStillWaitingForApproval', async () => {
    authState.current = { ...authState.current, user: { ...USER, pending_approval: true } }
    renderShell()
    await screen.findByText('giriş sayfası')
    expect(callsTo('/user/integrations/touch')).toHaveLength(0)
  })

  it('TestAppLayoutRedirectsASignedOutUserToTheLoginPage', async () => {
    renderShell()

    expect(await screen.findByText('giriş sayfası')).toBeInTheDocument()
    expect(screen.queryByText('anasayfa içeriği')).toBeNull()
  })

  it('TestAppLayoutRemembersTheRequestedPageForAfterSignIn', async () => {
    function LoginProbe() {
      const { state } = useLocation()
      return <p>dönüş: {(state as { from?: string } | null)?.from}</p>
    }
    renderRoute(
      <Routes>
        <Route element={<AppLayout />}>
          <Route path="/media/:id" element={<p>detay</p>} />
        </Route>
        <Route path="/login" element={<LoginProbe />} />
      </Routes>,
      '/media/tmdb:movie:603?type=movie',
    )
    expect(await screen.findByText('dönüş: /media/tmdb:movie:603?type=movie')).toBeInTheDocument()
  })

  it('TestAppLayoutShowsTheOutageInsteadOfRedirectingToTheLoginForm', async () => {
    // A server that cannot answer /auth/me is not the same as a signed-out
    // user. Redirecting dropped the user on a form they cannot use, and the
    // alternative (rendering null) was a white page — both were the two ends of
    // the same bug, and neither recovered on its own.
    const retryBootstrap = vi.fn()
    authState.current = { ...authState.current, bootstrapError: OUTAGE, retryBootstrap }
    renderShell()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Sunucuya ulaşılamıyor')
    expect(screen.queryByText('giriş sayfası')).toBeNull()
    expect(screen.queryByText('anasayfa içeriği')).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(retryBootstrap).toHaveBeenCalledTimes(1)
  })

  it('TestAppLayoutShowsASpinnerWhileTheSessionLoads', () => {
    authState.current = { ...authState.current, loading: true }
    renderShell()

    expect(screen.getByRole('status', { name: 'Yükleniyor' })).toBeInTheDocument()
  })

  it('TestAppLayoutSignsTheUserOut', async () => {
    const logout = vi.fn()
    authState.current = { ...authState.current, user: USER, logout }
    renderShell()

    await userEvent.click(await screen.findByRole('button', { name: 'Hesap menüsü: Demo User' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Çıkış yap' }))

    await waitFor(() => {
      expect(logout).toHaveBeenCalledTimes(1)
    })
  })
})

describe('AppLayout navigation', () => {
  it.each(['https://auth.example.com/settings', null])('links to the account portal only when there is one (%s)', async (portal) => {
    resetAuthConfig()
    replyWith('get', '/auth/config', { kratos_public_url: '/_auth', portal_settings_url: portal })
    authState.current = { ...authState.current, user: USER }
    renderShell()
    await userEvent.click(screen.getByRole('button', { name: /Demo User/ }))
    const account = screen.getByRole('navigation', { name: 'Hesap' })
    if (portal) expect(await within(account).findByRole('link', { name: t('auth.security.open') })).toHaveAttribute('href', portal)
    else expect(within(account).queryByRole('link', { name: t('auth.security.open') })).toBeNull()
  })

  it('TestAppLayoutRendersTheDiscoverTabInTheHeader', async () => {
    authState.current = { ...authState.current, user: USER }
    renderShell()

    const header = await screen.findByRole('navigation', { name: 'Ana gezinme' })
    const tab = within(header).getByRole('link', { name: 'Keşfet' })
    expect(tab).toHaveAttribute('href', '/discover')
  })

  it('TestAppLayoutMarksTheDiscoverTabAsCurrentOnThatPage', async () => {
    // `isActivePath` is what lights the tab up. A prefix bug would light up two
    // items at once, and a `/` bug would light up nothing on /discover.
    authState.current = { ...authState.current, user: USER }
    renderShell('/discover')

    expect(await screen.findByText('keşfet içeriği')).toBeInTheDocument()
    const header = screen.getByRole('navigation', { name: 'Ana gezinme' })
    expect(within(header).getByRole('link', { name: 'Keşfet' })).toHaveAttribute('aria-current', 'page')
    expect(within(header).getByRole('link', { name: 'Ana sayfa' })).not.toHaveAttribute('aria-current')
  })

  it('TestAppLayoutListsTheAdminPanelOnlyForAdmins', async () => {
    authState.current = { ...authState.current, user: { ...USER, is_admin: true } }
    renderShell()

    await userEvent.click(await screen.findByRole('button', { name: /Hesap menüsü/ }))
    const menu = screen.getByRole('navigation', { name: 'Hesap' })
    expect(within(menu).getByRole('link', { name: 'Yönetim' })).toHaveAttribute('href', '/admin')
  })

  it('TestAppLayoutHidesTheAdminPanelFromNonAdmins', async () => {
    authState.current = { ...authState.current, user: { ...USER, is_admin: false } }
    renderShell()

    await userEvent.click(await screen.findByRole('button', { name: /Hesap menüsü/ }))
    const menu = screen.getByRole('navigation', { name: 'Hesap' })
    expect(within(menu).getByRole('link', { name: 'Ayarlar' })).toHaveAttribute('href', '/settings')
    expect(within(menu).queryByRole('link', { name: 'Yönetim' })).toBeNull()
  })

  it('TestAppLayoutOpensTheSearchPaletteWithASlash', async () => {
    authState.current = { ...authState.current, user: USER }
    renderShell()
    await screen.findByText('anasayfa içeriği')

    await userEvent.keyboard('/')
    expect(screen.getByRole('dialog', { name: 'Arşivde ara' })).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})

describe('AppLayout error boundary', () => {
  function Broken(): never {
    throw new Error('broken page')
  }

  it('TestAppLayoutKeepsTheHeaderWhenAPageThrowsAndRecoversOnNavigation', async () => {
    authState.current = { ...authState.current, user: USER }
    const { navigate } = renderRoute(
      <Routes>
        <Route element={<AppLayout />}>
          <Route path="/home" element={<Broken />} />
          <Route path="/discover" element={<p>keşfet içeriği</p>} />
        </Route>
      </Routes>,
      '/home',
    )

    expect(await screen.findByRole('alert')).toHaveTextContent(t('common.crash.title'))
    expect(screen.getByRole('link', { name: /Movie Archive ana sayfa/ })).toBeInTheDocument()

    navigate('/discover')

    expect(await screen.findByText('keşfet içeriği')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
  })
})
