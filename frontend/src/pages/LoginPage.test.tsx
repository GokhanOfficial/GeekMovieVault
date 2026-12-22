import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router-dom'
import { resetAuthConfig } from '../api/kratos'
import type { User } from '../api/auth'
import { AuthProvider } from '../auth/AuthContext'
import { setSessionNotice } from '../auth/sessionNotice'
import { t } from '../i18n'
import { axe } from '../test/axe'
import { callsTo, onRoute, replyWith, resetApiMock } from '../test/apiMock'
import { flow, kratosCalls, kratosError, mockAuthenticator, mockKratos, node, refused } from '../test/kratosMock'
import { renderRoute } from '../test/render'
import LoginPage from './LoginPage'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const OPEN = 'GET /_auth/self-service/login/browser'
const SUBMIT = 'POST /_auth/self-service/login'
const CHALLENGE = JSON.stringify({ publicKey: { challenge: 'AQI', rpId: 'localhost', userVerification: 'required' } })

const USER: User = {
  id: 5,
  username: 'viewer',
  display_name: null,
  is_admin: false,
  telegram_chat_id: null,
  created_at: '',
}

const login = flow([
  node('default', 'identifier', '', { type: 'text' }),
  node('password', 'password'),
  node('passkey', 'passkey_challenge', CHALLENGE),
])
const secondStep = flow([node('totp', 'totp_code'), node('lookup_secret', 'lookup_secret')], {
  id: 'flow-2',
  requested_aal: 'aal2',
})
const opened = { status: 200, body: login }
const signedIn = { status: 200, body: { session: {} } }

/** Answers /auth/session with each entry in turn, then with the last one. */
function sessions(...answers: unknown[]) {
  onRoute('get', '/auth/session', () => ({ data: answers.length > 1 ? answers.shift() : answers[0] }))
}

function Where() {
  const { pathname, search } = useLocation()
  return <p data-testid="where">{pathname + search}</p>
}

const show = (path = '/login') =>
  renderRoute(
    <AuthProvider>
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route path="*" element={<Where />} />
      </Routes>
    </AuthProvider>,
    path,
  )

const tab = (name: 'passkey' | 'password') => screen.findByRole('tab', { name: t(`auth.login.tabs.${name}`) })

// The password tab's panel carries the same name as its field.
const field = (key: 'auth.login.identifier' | 'auth.login.password' | 'auth.login.lookupLabel') =>
  screen.getByLabelText(t(key), { selector: 'input' })

async function submitPassword() {
  await userEvent.click(await tab('password'))
  await userEvent.type(field('auth.login.identifier'), ' viewer@example.com ')
  await userEvent.type(field('auth.login.password'), 'correct horse')
  await userEvent.click(screen.getByRole('button', { name: t('auth.login.submit') }))
}

beforeEach(() => {
  resetApiMock()
  resetAuthConfig()
  setSessionNotice(null)
  mockAuthenticator()
  replyWith('get', '/auth/config', { kratos_public_url: '/_auth', portal_settings_url: null })
  sessions({ user: null })
})
afterEach(() => vi.unstubAllGlobals())

describe('LoginPage', () => {
  it('opens on the passkey tab, stays accessible and never links elsewhere', async () => {
    mockKratos({ [OPEN]: [opened] })
    const { container } = show()

    expect(await tab('passkey')).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('button', { name: t('auth.login.withPasskey') })).toBeEnabled()
    expect(screen.queryByRole('link')).toBeNull()
    expect(await axe(container)).toHaveNoViolations()

    await userEvent.keyboard('{Tab}')
    ;(await tab('passkey')).focus()
    await userEvent.keyboard('{ArrowRight}')
    expect(await tab('password')).toHaveFocus()
    expect(field('auth.login.password')).toHaveAttribute('autocomplete', 'current-password')
    expect(await axe(container)).toHaveNoViolations()
    // Exactly one flow: a second one would replace the anti-CSRF cookie of the first.
    expect(kratosCalls()).toHaveLength(1)
  })

  it('signs in with a passkey and continues to the page that was asked for', async () => {
    const credentials = mockAuthenticator()
    mockKratos({ [OPEN]: [opened], [SUBMIT]: [signedIn] })
    sessions({ user: null }, { user: USER })
    show('/settings')
    // Signed out on /settings: the provider brought the visitor here.
    await userEvent.click(await screen.findByRole('button', { name: t('auth.login.withPasskey') }))

    expect(await screen.findByTestId('where')).toHaveTextContent('/settings')
    expect(credentials.get).toHaveBeenCalledOnce()
    const [submitted] = kratosCalls('/_auth/self-service/login?flow=flow-1')
    expect(submitted.body).toMatchObject({ method: 'passkey', csrf_token: 'csrf-1' })
    expect(JSON.parse(String(submitted.body?.passkey_login))).toMatchObject({ id: 'cred', response: { signature: '-_8' } })
  })

  it('signs in with a password', async () => {
    mockKratos({ [OPEN]: [opened], [SUBMIT]: [signedIn] })
    sessions({ user: null }, { user: USER })
    show()
    await submitPassword()

    expect(await screen.findByTestId('where')).toHaveTextContent('/home')
    expect(kratosCalls('/_auth/self-service/login?')[0].body).toEqual({
      csrf_token: 'csrf-1',
      method: 'password',
      identifier: 'viewer@example.com',
      password: 'correct horse',
    })
  })

  it.each([
    ['a wrong password', refused(4000006, login), 'auth.error.credentials'],
    ['a message nobody translated', refused(4999999, login), 'auth.error.generic'],
    ['a locked account', kratosError(401, ''), 'auth.error.locked'],
    ['too many attempts', { status: 429 }, 'auth.error.tooMany'],
    ['an outage', { status: 502 }, 'auth.error.unreachable'],
    ['no connection', new TypeError('Failed to fetch'), 'auth.error.unreachable'],
  ] as const)('explains %s inside the card', async (_name, answer, key) => {
    mockKratos({ [OPEN]: [opened], [SUBMIT]: [answer] })
    show()
    await submitPassword()

    expect(await screen.findByRole('alert')).toHaveTextContent(t(key))
    // The form is still there, with what was typed.
    expect(field('auth.login.identifier')).toHaveValue(' viewer@example.com ')
    expect(screen.getByRole('button', { name: t('auth.login.submit') })).toBeEnabled()
  })

  it.each([
    ['410', { status: 410, body: { error: { id: 'self_service_flow_expired' } } }],
    ['404', { status: 404 }],
    ['a rotated CSRF cookie', kratosError(403, 'security_csrf_violation')],
  ])('renews the form by itself after %s', async (_name, answer) => {
    mockKratos({ [OPEN]: [opened, { status: 200, body: { ...login, id: 'flow-new' } }], [SUBMIT]: [answer, signedIn] })
    sessions({ user: null }, { user: USER })
    show()
    await submitPassword()

    expect(await screen.findByRole('alert')).toHaveTextContent(t('auth.error.expired'))
    await userEvent.click(screen.getByRole('button', { name: t('auth.login.submit') }))
    expect(await screen.findByTestId('where')).toBeInTheDocument()
    expect(kratosCalls('/_auth/self-service/login?flow=flow-new')).toHaveLength(1)
  })

  it('says that the passkey prompt was closed', async () => {
    mockAuthenticator(new DOMException('closed', 'NotAllowedError'))
    mockKratos({ [OPEN]: [opened] })
    show()
    await userEvent.click(await screen.findByRole('button', { name: t('auth.login.withPasskey') }))
    expect(await screen.findByRole('alert')).toHaveTextContent(t('auth.error.passkeyCancelled'))
  })

  it('starts on the password tab in a browser without passkeys', async () => {
    vi.stubGlobal('PublicKeyCredential', undefined)
    mockKratos({ [OPEN]: [opened] })
    show()
    expect(await tab('password')).toHaveAttribute('aria-selected', 'true')
    await userEvent.click(await tab('passkey'))
    expect(screen.getByText(t('auth.login.passkeyUnavailable'))).toBeInTheDocument()
    expect(screen.getByRole('button', { name: t('auth.login.withPasskey') })).toBeDisabled()
  })

  it('asks for the second factor in the same card and accepts a recovery code', async () => {
    mockKratos({
      [OPEN]: [opened, { status: 200, body: secondStep }],
      [SUBMIT]: [signedIn, refused(4000008, secondStep), signedIn],
    })
    sessions({ user: null }, { user: null, second_factor_required: true }, { user: USER })
    show()
    await submitPassword()

    const code = await screen.findByLabelText(t('auth.login.totpLabel'))
    expect(code).toHaveFocus()
    await userEvent.type(code, '123 456')
    await userEvent.click(screen.getByRole('button', { name: t('auth.login.verify') }))
    expect(await screen.findByRole('alert')).toHaveTextContent(t('auth.error.totp'))
    expect(kratosCalls('/_auth/self-service/login?flow=flow-2')[0].body).toMatchObject({ method: 'totp', totp_code: '123456' })

    await userEvent.click(screen.getByRole('button', { name: t('auth.login.useLookup') }))
    await userEvent.type(field('auth.login.lookupLabel'), 'abcd1234')
    await userEvent.click(screen.getByRole('button', { name: t('auth.login.verify') }))

    expect(await screen.findByTestId('where')).toHaveTextContent('/home')
    expect(kratosCalls('/_auth/self-service/login?flow=flow-2')[1].body).toMatchObject({ method: 'lookup_secret', lookup_secret: 'abcd1234' })
    expect(kratosCalls('/_auth/self-service/login/browser')[1].path).toContain('aal=aal2')
  })

  it('uses a session Kratos already has instead of asking again', async () => {
    mockKratos({ [OPEN]: [kratosError(400, 'session_already_available')] })
    sessions({ user: null }, { user: USER })
    show()
    expect(await screen.findByTestId('where')).toHaveTextContent('/home')
  })

  it('reports a session cookie that does not reach this site', async () => {
    mockKratos({ [OPEN]: [opened], [SUBMIT]: [signedIn] })
    show()
    await submitPassword()
    expect(await screen.findByRole('alert')).toHaveTextContent(t('auth.error.cookie'))
  })

  it('offers a retry when the form cannot be opened', async () => {
    mockKratos({ [OPEN]: [{ status: 503 }, opened] })
    show()
    expect(await screen.findByRole('alert')).toHaveTextContent(t('auth.error.unreachable'))
    await userEvent.click(screen.getByRole('button', { name: t('common.retry') }))
    expect(await tab('passkey')).toBeInTheDocument()
  })

  it('swaps the form for the approval notice, whose sign-out ends the Kratos session', async () => {
    mockKratos({
      [OPEN]: [opened],
      [SUBMIT]: [signedIn],
      'GET /_auth/self-service/logout/browser': [{ status: 200, body: { logout_token: 'out' } }],
      'GET /_auth/self-service/logout': [{ status: 200 }],
    })
    replyWith('post', '/auth/logout', {})
    sessions({ user: null }, { user: USER, pending_approval: true })
    show()
    await submitPassword()

    expect(await screen.findByRole('heading', { name: t('auth.login.pendingTitle') })).toBeInTheDocument()
    expect(screen.queryByRole('tab')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: t('auth.logout') }))
    expect(await tab('passkey')).toBeInTheDocument()
    expect(callsTo('/auth/logout')).toHaveLength(1)
  })

  it('sends a signed-in viewer on, except to confirm who they are', async () => {
    mockKratos({ [OPEN]: [{ status: 200, body: flow([node('default', 'identifier', 'viewer@example.com', { type: 'hidden' }), node('password', 'password')]) }], [SUBMIT]: [signedIn] })
    sessions({ user: USER })
    const first = show()
    expect(await screen.findByTestId('where')).toHaveTextContent('/home')
    expect(kratosCalls()).toHaveLength(0)
    first.unmount()

    show('/login?refresh=1')
    expect(await screen.findByText(t('auth.login.confirmAccount', { account: 'viewer@example.com' }))).toBeInTheDocument()
    expect(kratosCalls()[0].path).toContain('refresh=true')
    await userEvent.type(field('auth.login.password'), 'correct horse')
    await userEvent.click(screen.getByRole('button', { name: t('auth.login.submit') }))
    expect(await screen.findByTestId('where')).toHaveTextContent('/home')
    expect(kratosCalls('/_auth/self-service/login?')[0].body).toMatchObject({ identifier: 'viewer@example.com' })
  })

  it('lets visitors retry a session outage', async () => {
    let down = true
    onRoute('get', '/auth/session', () => {
      if (down) throw Object.assign(new Error('down'), { isAxiosError: true, response: { status: 503, data: {} } })
      return { data: { user: null } }
    })
    mockKratos({ [OPEN]: [opened] })
    show()
    expect(await screen.findByRole('alert')).toHaveTextContent('503')
    expect(kratosCalls()).toHaveLength(0)
    down = false
    await userEvent.click(screen.getByRole('button', { name: t('common.retry') }))
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull())
    expect(await tab('passkey')).toBeInTheDocument()
  })
})
