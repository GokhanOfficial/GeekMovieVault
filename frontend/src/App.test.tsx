import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import App from './App'
import { onRoute, replyWith, resetApiMock } from './test/apiMock'
import { renderRoute } from './test/render'
import type { User } from './api/auth'

vi.mock('./api/client', async () => {
  const { apiMockClient } = await import('./test/apiMock')
  return { default: apiMockClient }
})

const ADMIN: User = {
  id: 1,
  username: 'demo-user',
  display_name: 'Demo User',
  is_admin: true,
  telegram_chat_id: null,
  created_at: '2026-01-01 00:00:00',
}

const DETAIL_PATH = '/media/tmdb:movie:99999999'
const DETAIL_URL = '/media/media/tmdb:movie:99999999'

function failWith(url: string, status: number | null) {
  onRoute('get', url, () => {
    throw Object.assign(new Error('failed'), {
      isAxiosError: true,
      response: status === null ? undefined : { status, data: {} },
    })
  })
}

beforeEach(() => {
  resetApiMock()
  document.title = 'önceki sayfa'
  // Pages log their failed requests; most routes here are deliberately unmocked.
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  replyWith('get', '/auth/session', { user: ADMIN })
  replyWith('get', '/admin/accounts', [])
})

describe('App unknown address', () => {
  it.each(['/yok-boyle-sayfa', '/media', '/library/eski/adres'])(
    'TestAppShowsTheNotFoundPageInsideTheShellFor %s',
    async (path) => {
      renderRoute(<App />, path)

      const heading = await screen.findByRole('heading', { level: 1, name: 'Bu makara arşivde yok' })
      // Inside the shell: the header, and with it every way out, is still there.
      const main = screen.getByRole('main')
      expect(main).toContainElement(heading)
      expect(screen.getByRole('navigation', { name: 'Ana gezinme' })).toBeInTheDocument()
      expect(within(main).getByRole('link', { name: 'Ana sayfaya dön' })).toHaveAttribute('href', '/home')
      await waitFor(() => expect(document.title).toBe('Sayfa bulunamadı | Movie Archive'))
    },
  )

  it('TestAppSendsASignedOutVisitorToTheLoginPage', async () => {
    replyWith('get', '/auth/session', { user: null })
    renderRoute(<App />, '/yok-boyle-sayfa')

    expect(await screen.findByRole('link', { name: 'Casdoor ile giriş yap' })).toBeInTheDocument()
    await waitFor(() => expect(document.title).toBe('Giriş | Movie Archive'))
    expect(screen.queryByText('Bu makara arşivde yok')).toBeNull()
  })
})

describe('App sign-in', () => {
  it('sends the originally requested route to OIDC', async () => {
    replyWith('get', '/auth/session', { user: null })
    renderRoute(<App />, '/settings')

    expect(await screen.findByRole('link', { name: 'Casdoor ile giriş yap' })).toHaveAttribute(
      'href', '/api/auth/oidc/start?return_to=%2Fsettings',
    )
  })

  it('keeps content and navigation hidden while approval is pending', async () => {
    replyWith('get', '/auth/session', { user: ADMIN, pending_approval: true })
    renderRoute(<App />, '/home')

    expect(await screen.findByRole('heading', { name: 'Onay bekleniyor' })).toBeInTheDocument()
    expect(screen.queryByRole('navigation', { name: 'Ana gezinme' })).toBeNull()
  })

  it('redirects a signed-out visitor on /admin to Casdoor OIDC login', async () => {
    replyWith('get', '/auth/session', { user: null })
    renderRoute(<App />, '/admin')

    expect(await screen.findByRole('link', { name: 'Casdoor ile giriş yap' })).toHaveAttribute(
      'href', '/api/auth/oidc/start?return_to=%2Fadmin',
    )
    expect(screen.queryByLabelText(/token/i)).toBeNull()
  })

  it('blocks a signed-in non-admin from /admin with a link back home inside the shared shell', async () => {
    replyWith('get', '/auth/session', { user: { ...ADMIN, is_admin: false } })
    renderRoute(<App />, '/admin')

    expect(await screen.findByRole('heading', { name: 'Yönetici yetkisi gerekiyor' })).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Ana gezinme' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Ana sayfaya dön' })).toHaveAttribute('href', '/home')
  })

  it('renders /admin inside the shared AppLayout shell with the top navigation bar', async () => {
    renderRoute(<App />, '/admin/users')

    expect(await screen.findByRole('navigation', { name: 'Yönetim sekmeleri' })).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Ana gezinme' })).toBeInTheDocument()
    expect(screen.getAllByRole('main')).toHaveLength(1)
  })
})

describe('App detail page failures', () => {
  it('TestAppSaysA404TitleIsMissingAndOffersAWayBack', async () => {
    failWith(DETAIL_URL, 404)
    renderRoute(<App />, DETAIL_PATH)

    // The first detail test loads the lazy page, which takes longer on a busy machine.
    const alert = await screen.findByRole('alert', {}, { timeout: 4000 })
    expect(alert).toHaveTextContent('İçerik bulunamadı')
    expect(alert).not.toHaveTextContent('Bağlantı')
    expect(within(alert).getByRole('button', { name: 'Geri dön' })).toBeInTheDocument()
    expect(within(alert).getByRole('link', { name: 'Keşfet’e git' })).toHaveAttribute('href', '/discover')
    expect(within(alert).queryByRole('button', { name: 'Tekrar dene' })).toBeNull()
  })

  it.each([500, 503, null])('TestAppOffersARetryWhenTheDetailFailsWith %s', async (status) => {
    failWith(DETAIL_URL, status)
    renderRoute(<App />, DETAIL_PATH)

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('İçerik yüklenemedi')
    expect(within(alert).getByRole('button', { name: 'Geri dön' })).toBeInTheDocument()

    // The retry is a real request, so a title that turns out to be missing says so.
    failWith(DETAIL_URL, 404)
    await userEvent.click(within(alert).getByRole('button', { name: 'Tekrar dene' }))
    expect(await screen.findByText('İçerik bulunamadı')).toBeInTheDocument()
  })
})

describe('App tab titles', () => {
  it.each([
    ['/home', 'Movie Archive'],
    ['/search', 'Ara | Movie Archive'],
    ['/search?q=batman', 'batman araması | Movie Archive'],
    ['/discover', 'Keşfet | Movie Archive'],
    ['/library', 'Kütüphane | Movie Archive'],
    ['/settings', 'Ayarlar | Movie Archive'],
    ['/admin', 'Yönetim | Movie Archive'],
    ['/admin/users', 'Kullanıcılar | Movie Archive'],
    ['/admin/manifests', 'Manifestler | Movie Archive'],
    [DETAIL_PATH, 'İçerik bulunamadı | Movie Archive'],
    ['/admin/yok', 'Sayfa bulunamadı | Movie Archive'],
  ])('TestAppNamesTheTabFor %s', async (path, title) => {
    failWith(DETAIL_URL, 404)
    renderRoute(<App />, path)
    await waitFor(() => expect(document.title).toBe(title), { timeout: 5000 })
  })

  it('TestAppNamesTheTabAfterTheNextPageWhenNavigating', async () => {
    const { navigate } = renderRoute(<App />, '/discover')
    await waitFor(() => expect(document.title).toBe('Keşfet | Movie Archive'))
    navigate('/library')
    await waitFor(() => expect(document.title).toBe('Kütüphane | Movie Archive'))
    navigate('/yok')
    await waitFor(() => expect(document.title).toBe('Sayfa bulunamadı | Movie Archive'))
  })
})
