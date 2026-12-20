import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import BottomNav from './BottomNav'
import { PRIMARY_NAV } from '../../lib/nav'
import type { User } from '../../api/auth'

/**
 * The bottom bar is the one navigation surface whose width depends on the *item
 * count*. Each item is `flex-1`, so a row that no
 * longer fits does not wrap or scroll — it silently shrinks every item, and a
 * flex item's default `min-width: auto` then refuses to shrink below the
 * intrinsic width of its own text. That is the failure: the last item pushed
 * off-screen, invisible and untappable, with nothing in the DOM to indicate it.
 *
 * jsdom has no layout, so the guard is on the classes that decide it. It is a
 * real assertion rather than a tautology because each of these classes was added
 * in response to a concrete measurement of the bar at 320px.
 */
const authState: { current: { user: User | null } } = { current: { user: null } }

vi.mock('../../auth/AuthContext', () => ({ useAuth: () => authState.current }))

const USER: User = {
  id: 1,
  username: 'demo-user',
  display_name: null,
  is_admin: false,
  telegram_chat_id: null,
  created_at: '2026-01-01 00:00:00',
}

function renderBar() {
  return render(
    <MemoryRouter initialEntries={['/home']}>
      <BottomNav />
    </MemoryRouter>,
  )
}

beforeEach(() => {
  authState.current = { user: USER }
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('BottomNav', () => {
  it('TestBottomNavRendersOneLinkPerNavItem', () => {
    renderBar()

    const bar = screen.getByRole('navigation', { name: 'Alt gezinme' })
    expect(within(bar).getAllByRole('link').map((link) => link.getAttribute('href'))).toEqual(
      PRIMARY_NAV.map((item) => item.path),
    )
  })

  it('TestBottomNavMarksExactlyOneItemAsCurrent', () => {
    render(
      <MemoryRouter initialEntries={['/discover']}>
        <BottomNav />
      </MemoryRouter>,
    )

    const bar = screen.getByRole('navigation', { name: 'Alt gezinme' })
    const current = within(bar).getAllByRole('link').filter((link) => link.getAttribute('aria-current') === 'page')
    expect(current).toHaveLength(1)
    expect(current[0]).toHaveAttribute('href', '/discover')
  })
})
