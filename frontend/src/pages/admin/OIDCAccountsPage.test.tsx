import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import OIDCAccountsPage from './OIDCAccountsPage'
import { callsTo, onRoute, replyWith, replyWithError, resetApiMock } from '../../test/apiMock'
import { renderRoute } from '../../test/render'
import type { User } from '../../api/auth'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const CURRENT_ADMIN: User = {
  id: 1,
  username: 'admin-user',
  display_name: 'admin@example.com',
  is_admin: true,
  telegram_chat_id: null,
  created_at: '2026-01-01 00:00:00',
}

vi.mock('../../auth/AuthContext', () => ({
  useAuth: () => ({ user: CURRENT_ADMIN, loading: false, bootstrapError: null, retryBootstrap: vi.fn(), logout: vi.fn() }),
}))

beforeEach(resetApiMock)

describe('OIDCAccountsPage', () => {
  it('disables self-revocation and allows approving other accounts', async () => {
    replyWith('get', '/admin/accounts', [
      { id: 1, username: 'admin-user', email: 'admin@example.com', approved: true, is_admin: true },
      { id: 2, username: 'casdoor-abc', email: 'viewer@example.com', approved: false, is_admin: false },
    ])
    replyWith('put', '/admin/accounts/2/approval', undefined)

    renderRoute(<OIDCAccountsPage />, '/admin/users')

    const items = await screen.findAllByRole('listitem')
    expect(items).toHaveLength(2)

    // Current admin's own row shows badges and has its revoke button disabled.
    expect(within(items[0]).getByText('admin@example.com')).toBeInTheDocument()
    expect(within(items[0]).getByText('Yönetici')).toBeInTheDocument()
    expect(within(items[0]).getByText('Sen')).toBeInTheDocument()
    expect(within(items[0]).getByRole('button', { name: 'Erişimi kaldır' })).toBeDisabled()

    // Another pending account can be approved.
    const approveBtn = within(items[1]).getByRole('button', { name: 'Onayla' })
    expect(approveBtn).toBeEnabled()
    await userEvent.click(approveBtn)

    expect(callsTo('/admin/accounts/2/approval')[0].body).toEqual({ approved: true })
    expect(await within(items[1]).findByRole('button', { name: 'Erişimi kaldır' })).toBeInTheDocument()
  })

  it('revokes an approved account and renders legacy non-OIDC accounts without a toggle', async () => {
    replyWith('get', '/admin/accounts', [
      { id: 2, username: 'casdoor-abc', email: 'viewer@example.com', approved: true, is_admin: false },
      { id: 3, username: 'legacy-user', email: null, approved: null, is_admin: false },
    ])
    replyWith('put', '/admin/accounts/2/approval', undefined)

    renderRoute(<OIDCAccountsPage />, '/admin/users')
    const items = await screen.findAllByRole('listitem')

    // Legacy account shows label and has no approval toggle.
    expect(within(items[1]).getByText('legacy-user')).toBeInTheDocument()
    expect(within(items[1]).getByText('Casdoor bağlantısı yok')).toBeInTheDocument()
    expect(within(items[1]).queryByRole('button')).toBeNull()

    // Approved viewer can be revoked back to pending.
    await userEvent.click(within(items[0]).getByRole('button', { name: 'Erişimi kaldır' }))
    expect(callsTo('/admin/accounts/2/approval')[0].body).toEqual({ approved: false })
    expect(await within(items[0]).findByText('Onay bekliyor')).toBeInTheDocument()
    expect(within(items[0]).getByRole('button', { name: 'Onayla' })).toBeEnabled()
  })

  it('surfaces backend mutation errors without flipping approval state, and reports initial load failures', async () => {
    replyWith('get', '/admin/accounts', [
      { id: 2, username: 'casdoor-abc', email: 'viewer@example.com', approved: true, is_admin: false },
    ])
    onRoute('put', '/admin/accounts/2/approval', () => {
      throw Object.assign(new Error('403'), {
        isAxiosError: true,
        response: { status: 403, data: { detail: 'Geçersiz istek kaynağı' } },
      })
    })

    renderRoute(<OIDCAccountsPage />, '/admin/users')
    const revokeBtn = await screen.findByRole('button', { name: 'Erişimi kaldır' })
    await userEvent.click(revokeBtn)

    expect(await screen.findByRole('alert')).toHaveTextContent('Geçersiz istek kaynağı')
    expect(screen.getByText('Onaylı')).toBeInTheDocument()
    expect(revokeBtn).toBeEnabled()

    // Initial load failure shows error alert.
    resetApiMock()
    replyWithError('get', '/admin/accounts', 'boom')
    renderRoute(<OIDCAccountsPage />, '/admin/users')
    expect(await screen.findByText('Hesaplar yüklenemedi.')).toBeInTheDocument()
  })
})
