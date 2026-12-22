import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import * as auth from '../api/auth'
import { registerLocale, resetI18n } from '../i18n'
import { AuthProvider, useAuth } from './AuthContext'

afterEach(() => {
  resetI18n()
  vi.restoreAllMocks()
})

function Probe() {
  const { user, loading } = useAuth()
  return <p>{loading ? 'loading' : `${user?.username} ${document.documentElement.lang}`}</p>
}

describe('account language', () => {
  it('is in place before the signed-in user is exposed', async () => {
    registerLocale('en', async () => ({ default: {} }))
    vi.spyOn(auth, 'getSession').mockResolvedValue({
      data: { user: { id: 1, username: 'ada', ui_language: 'en' } },
    } as never)
    render(
      <MemoryRouter>
        <AuthProvider>
          <Probe />
        </AuthProvider>
      </MemoryRouter>,
    )
    expect(await screen.findByText('ada en')).toBeInTheDocument()
  })
})
