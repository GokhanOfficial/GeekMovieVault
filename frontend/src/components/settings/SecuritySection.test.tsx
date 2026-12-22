import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useLocation } from 'react-router-dom'
import { resetAuthConfig } from '../../api/kratos'
import { t } from '../../i18n'
import { replyWith, resetApiMock } from '../../test/apiMock'
import { axe } from '../../test/axe'
import { flow, kratosCalls, kratosError, mockAuthenticator, mockKratos, node, refused } from '../../test/kratosMock'
import { renderWithRouter } from '../../test/render'
import { SecuritySection } from './SecuritySection'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const OPEN = 'GET /_auth/self-service/settings/browser'
const SAVE = 'POST /_auth/self-service/settings'
const CREATE = JSON.stringify({
  publicKey: { challenge: 'AQI', user: { id: 'AQ', name: 'viewer', displayName: 'viewer' }, rp: { name: 'x' }, pubKeyCredParams: [] },
})

const settings = flow([
  node('password', 'password'),
  node('passkey', 'passkey_create_data', CREATE),
  {
    ...node('passkey', 'passkey_remove', 'key-1'),
    meta: { label: { id: 1, type: 'info', text: '', context: { display_name: 'Phone' } } },
  },
  { ...node('totp', '', '', { id: 'totp_qr', src: 'data:image/png;base64,AA==' }) },
  { ...node('totp', '', '', { id: 'totp_secret_key', text: { id: 1, type: 'info', text: 'SECRETKEY' } }) },
  node('totp', 'totp_code'),
  node('lookup_secret', 'lookup_secret_regenerate'),
])
const saved = { status: 200, body: { ...settings, state: 'success' } }

function Where() {
  const { pathname, search, state } = useLocation()
  return <p data-testid="where">{pathname + search + JSON.stringify(state)}</p>
}

const show = (portal: string | null = null) => {
  replyWith('get', '/auth/config', { kratos_public_url: '/_auth', portal_settings_url: portal })
  return renderWithRouter(
    <>
      <SecuritySection />
      <Where />
    </>,
    '/settings',
  )
}

const openForms = async () => userEvent.click(await screen.findByRole('button', { name: t('auth.security.open') }))
const press = (key: 'passkeyAdd' | 'passwordChange' | 'totpEnable' | 'codesNew') =>
  userEvent.click(screen.getByRole('button', { name: t(`auth.security.${key}`) }))
const sent = () => kratosCalls('/_auth/self-service/settings?').map((call) => call.body)

beforeEach(() => {
  resetApiMock()
  resetAuthConfig()
  mockAuthenticator()
})
afterEach(() => vi.unstubAllGlobals())

describe('SecuritySection', () => {
  it('links to the account portal when the server has one', async () => {
    mockKratos({})
    show('https://auth.example.com/settings')
    expect(await screen.findByRole('link', { name: t('auth.security.open') })).toHaveAttribute('href', 'https://auth.example.com/settings')
    expect(kratosCalls()).toHaveLength(0)
  })

  it('changes passkeys, password, authenticator app and recovery codes in place', async () => {
    mockKratos({ [OPEN]: [{ status: 200, body: settings }], [SAVE]: [saved] })
    const { container } = show()
    await openForms()
    expect(await screen.findByText('Phone')).toBeInTheDocument()
    expect(screen.getByText('SECRETKEY')).toBeInTheDocument()
    expect(await axe(container)).toHaveNoViolations()

    await press('passkeyAdd')
    expect(await screen.findByRole('status')).toHaveTextContent(t('auth.security.saved'))
    await userEvent.click(screen.getByRole('button', { name: t('auth.security.passkeyRemove', { name: 'Phone' }) }))
    await userEvent.type(screen.getByLabelText(t('auth.security.passwordNew')), 'a much longer one')
    await press('passwordChange')
    expect(screen.getByLabelText(t('auth.security.passwordNew'))).toHaveValue('')
    await userEvent.type(screen.getByLabelText(t('auth.login.totpLabel')), '123 456')
    await press('totpEnable')
    await press('codesNew')

    expect(sent()).toMatchObject([
      { method: 'passkey', csrf_token: 'csrf-1' },
      { method: 'passkey', passkey_remove: 'key-1' },
      { method: 'password', password: 'a much longer one' },
      { method: 'totp', totp_code: '123456' },
      { method: 'lookup_secret', lookup_secret_regenerate: true },
    ])
    expect(JSON.parse(String(sent()[0]?.passkey_settings_register))).toMatchObject({ id: 'cred', type: 'public-key' })
  })

  it('shows a refusal and keeps the form', async () => {
    mockKratos({ [OPEN]: [{ status: 200, body: settings }], [SAVE]: [refused(4000032, settings)] })
    show()
    await openForms()
    await userEvent.type(await screen.findByLabelText(t('auth.security.passwordNew')), 'short')
    await press('passwordChange')
    expect(within(await screen.findByRole('alert')).getByText(t('auth.error.passwordShort'))).toBeInTheDocument()
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('goes to the login page when Kratos wants a fresh sign-in first', async () => {
    mockKratos({ [OPEN]: [{ status: 200, body: settings }], [SAVE]: [kratosError(403, 'session_refresh_required')] })
    show()
    await openForms()
    await screen.findByText('Phone')
    await press('codesNew')
    expect(await screen.findByText('/login?refresh=1{"from":"/settings"}')).toBeInTheDocument()
  })

  it('offers to open the form again once it expired', async () => {
    mockKratos({ [OPEN]: [{ status: 200, body: settings }], [SAVE]: [{ status: 410 }] })
    show()
    await openForms()
    await screen.findByText('Phone')
    await press('codesNew')
    expect(await screen.findByRole('alert')).toHaveTextContent(t('auth.security.expired'))
    expect(screen.getByRole('button', { name: t('auth.security.open') })).toBeEnabled()
  })
})
