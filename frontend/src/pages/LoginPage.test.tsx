import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import LoginPage from './LoginPage'
import { axe } from '../test/axe'
import { renderRoute } from '../test/render'
import type { User } from '../api/auth'
import type { AuthBootstrapError } from '../auth/AuthContext'

const authState: { user: User | null; bootstrapError: AuthBootstrapError | null } = {
  user: null,
  bootstrapError: null,
}
const actions = { retryBootstrap: vi.fn(), logout: vi.fn() }

vi.mock('../auth/AuthContext', () => ({
  useAuth: () => ({ ...authState, ...actions, loading: false }),
}))

beforeEach(() => {
  vi.clearAllMocks()
  authState.user = null
  authState.bootstrapError = null
})

describe('Casdoor sign-in', () => {
  it('offers Casdoor and keeps the login screen accessible', async () => {
    const { container } = renderRoute(<LoginPage />, '/login')
    expect(screen.getByRole('link', { name: 'Casdoor ile giriş yap' })).toHaveAttribute(
      'href', '/api/auth/oidc/start?return_to=%2Fhome',
    )
    expect(screen.queryByLabelText('Şifre')).toBeNull()
    expect(await axe(container)).toHaveNoViolations()
  })

  it.each([
    ['cancelled', 'iptal edildi'],
    ['expired', 'süresi doldu'],
    ['failed', 'tamamlanamadı'],
    ['email', 'e-posta adresini doğrula'],
  ])('offers a retry after %s', (status, detail) => {
    renderRoute(<LoginPage />, '/login?oidc=' + status)
    expect(screen.getByRole('alert')).toHaveTextContent(detail)
    expect(screen.getByRole('link', { name: 'Casdoor ile giriş yap' })).toBeInTheDocument()
  })

  it('shows an approval notice and lets pending viewers sign out', async () => {
    authState.user = {
      id: 5, username: 'viewer', display_name: null, is_admin: false,
      telegram_chat_id: null, created_at: '', pending_approval: true,
    }
    renderRoute(<LoginPage />, '/login')
    expect(screen.getByRole('heading', { name: 'Onay bekleniyor' })).toBeInTheDocument()
    expect(screen.getByText(/bir yönetici tarafından onaylanması gerekiyor/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Onay durumunu kontrol et' })).toHaveAttribute('href', '/home')
    expect(screen.queryByRole('link', { name: 'Casdoor ile giriş yap' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Çıkış yap' }))
    expect(actions.logout).toHaveBeenCalledOnce()
  })

  it('lets visitors retry a session outage', async () => {
    authState.bootstrapError = { status: 503, title: 'Sunucuya ulaşılamıyor', detail: 'Lütfen tekrar dene.' }
    renderRoute(<LoginPage />, '/login')
    expect(screen.getByRole('alert')).toHaveTextContent('503')
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(actions.retryBootstrap).toHaveBeenCalledOnce()
  })
})
