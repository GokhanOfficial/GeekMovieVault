import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import type { User } from './api/auth'

const VIEWER_PAGES = ['SearchPage', 'BrowsePage', 'MediaDetailPage', 'LibraryPage', 'AddonPage', 'SettingsPage', 'LivePage']
const ADMIN_PAGES = ['admin/AdminLayout', 'admin/AdminOverviewPage', 'admin/AccountsPage', 'admin/ManifestsPage']

const USER: User = {
  id: 1,
  username: 'demo-user',
  display_name: 'Demo User',
  is_admin: false,
  telegram_chat_id: null,
  created_at: '2026-01-01 00:00:00',
}

/** Pages whose code has been asked for so far. */
let requested: string[]

beforeEach(() => {
  vi.resetModules()
  requested = []
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  vi.doMock('./api/client', async () => ({ default: (await import('./test/apiMock')).apiMockClient }))
  vi.doMock('./pages/HomePage', () => ({ default: () => <p>home page</p> }))
  vi.doMock('./pages/LoginPage', () => ({ default: () => <p>login page</p> }))
  for (const page of [...VIEWER_PAGES, ...ADMIN_PAGES]) {
    // Not `vi.mock`: its factory runs once per file, so later tests would count nothing.
    vi.doMock(`./pages/${page}`, () => {
      requested.push(page)
      return { default: () => <p>{page}</p> }
    })
  }
})

/** A fresh app, none of whose pages have been downloaded. */
async function openHome(session: object) {
  const [{ default: App }, { replyWith }, { renderRoute }] = await Promise.all([
    import('./App'),
    import('./test/apiMock'),
    import('./test/render'),
  ])
  replyWith('get', '/auth/session', session)
  return renderRoute(<App />, '/home')
}

describe('App page preloading', () => {
  it('TestAppFetchesTheViewerPagesBeforeAnyoneNavigates', async () => {
    const { navigate } = await openHome({ user: USER })
    await screen.findByText('home page')
    await waitFor(() => expect([...requested].sort()).toEqual([...VIEWER_PAGES].sort()))

    navigate('/discover')
    expect(screen.getByText('BrowsePage')).toBeInTheDocument()
  })

  it('TestAppFetchesTheAdminPagesOnlyForAnAdmin', async () => {
    await openHome({ user: { ...USER, is_admin: true } })
    await screen.findByText('home page')
    await waitFor(() => expect([...requested].sort()).toEqual([...VIEWER_PAGES, ...ADMIN_PAGES].sort()))
  })

  it.each([
    ['a signed-out visitor', { user: null }],
    ['an account waiting for approval', { user: { ...USER, is_admin: true }, pending_approval: true }],
  ])('TestAppFetchesNoPagesFor %s', async (_, session) => {
    await openHome(session)
    await screen.findByText('login page')
    expect(requested).toEqual([])
  })
})
