import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import { Route, Routes, useLocation } from 'react-router-dom'
import AdminLayout from './AdminLayout'
import { renderRoute } from '../../test/render'
import type { User } from '../../api/auth'
import type { AuthBootstrapError } from '../../auth/AuthContext'

type AuthState = {
  user: User | null
  loading: boolean
  bootstrapError: AuthBootstrapError | null
  retryBootstrap: () => void
  logout: () => void
}

const authState: { current: AuthState } = {
  current: { user: null, loading: false, bootstrapError: null, retryBootstrap: vi.fn(), logout: vi.fn() },
}

vi.mock('../../auth/AuthContext', () => ({ useAuth: () => authState.current }))

const ADMIN: User = {
  id: 1,
  username: 'admin-user',
  display_name: 'Yönetici',
  is_admin: true,
  telegram_chat_id: null,
  created_at: '2026-01-01 00:00:00',
}

const VIEWER: User = {
  ...ADMIN,
  id: 2,
  username: 'viewer',
  display_name: 'İzleyici',
  is_admin: false,
}

function LoginProbe() {
  const { state } = useLocation()
  return <p>giriş dönüş: {(state as { from?: string } | null)?.from ?? ''}</p>
}

function renderAdmin(initialPath = '/admin') {
  return renderRoute(
    <Routes>
      <Route path="/login" element={<LoginProbe />} />
      <Route path="/admin" element={<AdminLayout />}>
        <Route index element={<p>admin paneli içeriği</p>} />
        <Route path="users" element={<p>kullanıcılar içeriği</p>} />
      </Route>
    </Routes>,
    initialPath,
  )
}

beforeEach(() => {
  authState.current = { user: null, loading: false, bootstrapError: null, retryBootstrap: vi.fn(), logout: vi.fn() }
})

describe('OIDC admin layout', () => {
  it('redirects a signed-out visitor to /login preserving the requested admin route', async () => {
    renderAdmin('/admin/users')

    expect(await screen.findByText('giriş dönüş: /admin/users')).toBeInTheDocument()
    expect(screen.queryByText('admin paneli içeriği')).toBeNull()
    expect(screen.queryByLabelText(/token/i)).toBeNull()
  })

  it('redirects a pending-approval user to /login', async () => {
    authState.current = { ...authState.current, user: { ...ADMIN, pending_approval: true } }
    renderAdmin()

    expect(await screen.findByText('giriş dönüş: /admin')).toBeInTheDocument()
    expect(screen.queryByText('admin paneli içeriği')).toBeNull()
  })

  it('shows an unauthorized notice with a link home for non-admin users', async () => {
    authState.current = { ...authState.current, user: VIEWER }
    renderAdmin()

    expect(await screen.findByRole('heading', { name: 'Yönetici yetkisi gerekiyor' })).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('yetkili yöneticiler')
    expect(screen.getByRole('link', { name: 'Ana sayfaya dön' })).toHaveAttribute('href', '/home')
    expect(screen.queryByText('admin paneli içeriği')).toBeNull()
  })

  it('renders management tabs for an allowlisted admin', async () => {
    authState.current = { ...authState.current, user: ADMIN }
    renderAdmin()

    expect(await screen.findByText('admin paneli içeriği')).toBeInTheDocument()

    const nav = screen.getByRole('navigation', { name: 'Yönetim sekmeleri' })
    expect(within(nav).getByRole('link', { name: 'Manifestler' })).toHaveAttribute('href', '/admin/manifests')
    expect(within(nav).getByRole('link', { name: 'Kullanıcılar' })).toHaveAttribute('href', '/admin/users')
    expect(within(nav).getByRole('link', { name: 'Genel bakış' })).toHaveAttribute('href', '/admin')
  })
})
