import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import AccountsPage from './AccountsPage'
import { callsTo, deferredResponse, onRoute, replyWith, replyWithError, resetApiMock } from '../../test/apiMock'
import { t } from '../../i18n'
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

afterEach(() => {
  vi.restoreAllMocks()
})

describe('AccountsPage', () => {
  it('disables self-revocation and allows approving other accounts', async () => {
    replyWith('get', '/admin/accounts', [
      { id: 1, username: 'admin-user', email: 'admin@example.com', approved: true, is_admin: true },
      { id: 2, username: 'viewer-2', email: 'viewer@example.com', approved: false, is_admin: false },
    ])
    replyWith('put', '/admin/accounts/2/approval', undefined)

    renderRoute(<AccountsPage />, '/admin/users')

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

  it('revokes an approved account and renders accounts without an identity without a toggle', async () => {
    replyWith('get', '/admin/accounts', [
      { id: 2, username: 'viewer-2', email: 'viewer@example.com', approved: true, is_admin: false },
      { id: 3, username: 'legacy-user', email: null, approved: null, is_admin: false },
    ])
    replyWith('put', '/admin/accounts/2/approval', undefined)

    renderRoute(<AccountsPage />, '/admin/users')
    const items = await screen.findAllByRole('listitem')

    // Legacy account shows label and has no approval toggle.
    expect(within(items[1]).getByText('legacy-user')).toBeInTheDocument()
    expect(within(items[1]).getByText(t('admin.users.noLink'))).toBeInTheDocument()
    expect(within(items[1]).queryByRole('button')).toBeNull()

    // Approved viewer can be revoked back to pending.
    await userEvent.click(within(items[0]).getByRole('button', { name: 'Erişimi kaldır' }))
    expect(callsTo('/admin/accounts/2/approval')[0].body).toEqual({ approved: false })
    expect(await within(items[0]).findByText('Onay bekliyor')).toBeInTheDocument()
    expect(within(items[0]).getByRole('button', { name: 'Onayla' })).toBeEnabled()
  })

  it('surfaces backend mutation errors without flipping approval state, and reports initial load failures', async () => {
    replyWith('get', '/admin/accounts', [
      { id: 2, username: 'viewer-2', email: 'viewer@example.com', approved: true, is_admin: false },
    ])
    onRoute('put', '/admin/accounts/2/approval', () => {
      throw Object.assign(new Error('403'), {
        isAxiosError: true,
        response: { status: 403, data: { detail: 'Geçersiz istek kaynağı' } },
      })
    })

    renderRoute(<AccountsPage />, '/admin/users')
    const revokeBtn = await screen.findByRole('button', { name: 'Erişimi kaldır' })
    await userEvent.click(revokeBtn)

    expect(await screen.findByRole('alert')).toHaveTextContent('Geçersiz istek kaynağı')
    expect(screen.getByText('Onaylı')).toBeInTheDocument()
    expect(revokeBtn).toBeEnabled()

    // Initial load failure shows error alert.
    resetApiMock()
    replyWithError('get', '/admin/accounts', 'boom')
    renderRoute(<AccountsPage />, '/admin/users')
    expect(await screen.findByText('Hesaplar yüklenemedi.')).toBeInTheDocument()
  })

  it('does not stick in loading state when focus fires during initial load', async () => {
    const first = deferredResponse()
    const second = deferredResponse()
    let step = 0
    onRoute('get', '/admin/accounts', () => {
      step += 1
      return step === 1 ? first.promise : second.promise
    })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    renderRoute(<AccountsPage />, '/admin/users')
    expect(screen.getByRole('status')).toHaveTextContent(t('admin.users.loading'))

    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))

    const rows = [{ id: 2, username: 'viewer-2', email: 'viewer@example.com', approved: true, is_admin: false }]
    first.resolve({ data: rows })
    second.resolve({ data: rows })

    expect(await screen.findByText('viewer@example.com')).toBeInTheDocument()
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('does not let a delayed focus refresh revert an approval mutation', async () => {
    const staleRefresh = deferredResponse()
    let step = 0
    onRoute('get', '/admin/accounts', () => {
      step += 1
      if (step === 1) {
        return { data: [{ id: 2, username: 'viewer-2', email: 'viewer@example.com', approved: false, is_admin: false }] }
      }
      return staleRefresh.promise
    })
    replyWith('put', '/admin/accounts/2/approval', undefined)

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    renderRoute(<AccountsPage />, '/admin/users')
    const approveBtn = await screen.findByRole('button', { name: 'Onayla' })

    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => expect(callsTo('/admin/accounts')).toHaveLength(2))

    await userEvent.click(approveBtn)
    expect(await screen.findByRole('button', { name: 'Erişimi kaldır' })).toBeInTheDocument()

    await act(async () => {
      staleRefresh.resolve({
        data: [{ id: 2, username: 'viewer-2', email: 'viewer@example.com', approved: false, is_admin: false }],
      })
      await Promise.resolve()
    })

    expect(screen.getByRole('button', { name: 'Erişimi kaldır' })).toBeInTheDocument()
  })
})
