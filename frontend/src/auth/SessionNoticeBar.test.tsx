import { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { act, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useLocation } from 'react-router-dom'
import api from '../api/client'
import { t } from '../i18n'
import { renderWithRouter } from '../test/render'
import SessionNoticeBar from './SessionNoticeBar'
import { getSessionNotice, setSessionNotice } from './sessionNotice'

const setUser = vi.fn()
vi.mock('./AuthContext', () => ({ useAuth: () => ({ setUser }) }))

function Where() {
  const { pathname, state } = useLocation()
  return <p data-testid="where">{pathname + JSON.stringify(state)}</p>
}

/** One request through the real client, answered as given. */
async function request(outcome: { status: number; data?: unknown } | 'offline' | 'cancelled') {
  await act(async () => {
    await api
      .get('/user/progress', {
        adapter: (config: InternalAxiosRequestConfig) => {
          if (outcome === 'offline') return Promise.reject(new AxiosError('Network Error', 'ERR_NETWORK', config))
          if (outcome === 'cancelled') return Promise.reject(new AxiosError('canceled', 'ERR_CANCELED', config))
          const response = { ...outcome, data: outcome.data ?? {}, statusText: '', headers: {}, config }
          return outcome.status < 400
            ? Promise.resolve(response)
            : Promise.reject(new AxiosError('failed', 'ERR_BAD_REQUEST', config, null, response))
        },
      })
      .catch(() => undefined)
  })
}

const signedOut = { status: 401, data: { code: 'authentication_required' } }

beforeEach(() => {
  setSessionNotice(null)
  setUser.mockClear()
  renderWithRouter(
    <>
      <SessionNoticeBar />
      <Where />
    </>,
    '/media/tmdb:movie:1?season=2',
  )
})

describe('SessionNoticeBar', () => {
  it('announces an ended session without leaving the page, and signs in only on request', async () => {
    await request(signedOut)
    expect(screen.getByRole('alert')).toHaveTextContent(t('auth.session.expired'))
    expect(screen.getByTestId('where')).toHaveTextContent('/media/tmdb:movie:1')
    expect(setUser).not.toHaveBeenCalled()

    await userEvent.click(screen.getByRole('button', { name: t('auth.session.signIn') }))
    expect(screen.getByTestId('where')).toHaveTextContent('/login{"from":"/media/tmdb:movie:1?season=2"}')
    expect(setUser).toHaveBeenCalledWith(null)
  })

  it.each(['offline', { status: 503, data: { code: 'session_check_failed' } }] as const)(
    'announces a lost server and clears itself when it answers again (%j)',
    async (outcome) => {
      await request(outcome)
      expect(screen.getByRole('alert')).toHaveTextContent(t('auth.session.unreachable'))
      expect(screen.queryByRole('button', { name: t('auth.session.signIn') })).toBeNull()
      await request({ status: 200 })
      expect(screen.queryByRole('alert')).toBeNull()
    },
  )

  it.each(['cancelled', { status: 401, data: { code: 'integration_unauthorized' } }, { status: 500 }, { status: 404 }] as const)(
    'stays silent about a failure that says nothing about the session (%j)',
    async (outcome) => {
      await request(outcome)
      expect(screen.queryByRole('alert')).toBeNull()
    },
  )

  it('keeps a failed sign-out visible until it is dismissed', async () => {
    act(() => setSessionNotice('logoutFailed'))
    await request({ status: 200 })
    expect(screen.getByRole('alert')).toHaveTextContent(t('auth.session.logoutFailed'))
    await userEvent.click(screen.getByRole('button', { name: t('auth.session.dismiss') }))
    expect(screen.queryByRole('alert')).toBeNull()
    expect(getSessionNotice()).toBeNull()
  })
})
