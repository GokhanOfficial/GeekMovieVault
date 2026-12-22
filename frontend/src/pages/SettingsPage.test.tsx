import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router-dom'
import SettingsPage, { oauthRedirect } from './SettingsPage'
import type { IntegrationStatus, IntegrationSyncState } from '../api/tracking'
import { callsTo, deferredResponse, onRoute, replyWith, resetApiMock } from '../test/apiMock'
import { makeIntegrationStatus as makeStatus, makeIntegrationSync as makeSync } from '../test/factories'
import { axe } from '../test/axe'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

/** A viewer who connected with an OAuth app of their own, before the server held one. */
function ownApp(provider: 'trakt' | 'simkl', overrides: Partial<IntegrationStatus> = {}): IntegrationStatus {
  return makeStatus(provider, {
    configured: true,
    api_key_masked: `${provider}****1234`,
    has_api_secret: true,
    ...overrides,
  })
}

function LocationProbe() {
  const location = useLocation()
  return <div data-testid="location-search">{location.search}</div>
}

function renderSettings(initialEntry = '/settings') {
  return render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <SettingsPage />
      <LocationProbe />
    </MemoryRouter>,
  )
}

/** Opens one service's guided setup; its fields are not on the page until then. */
async function openSetup(provider: IntegrationStatus['provider']) {
  const card = screen.getByTestId(`integration-card-${provider}`)
  await userEvent.click(
    within(card).getByRole('button', { name: /^(Bağla|Bağlantıyı tamamla|Bağlantı ayarları)$/ }),
  )
  return card
}

beforeEach(() => {
  resetApiMock()
  replyWith('get', '/user/preferences', {
    ui_language: null,
    remember_tracks: true,
    playback: { movie: { audio: ['', ''], subtitle: ['', ''] }, series: { audio: ['', ''], subtitle: ['', ''] } },
  })
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('SettingsPage', () => {
  it('toggles skip preferences, off by default, and persists them', async () => {
    localStorage.removeItem('gmv_skip_prefs')
    replyWith('get', '/user/integrations', {
      integrations: [makeStatus('trakt'), makeStatus('simkl'), makeStatus('mdblist')],
    })
    renderSettings()
    const intro = await screen.findByRole('switch', { name: 'İntroyu otomatik atla' })
    expect(intro).toHaveAttribute('aria-checked', 'false')
    await userEvent.click(intro)
    expect(intro).toHaveAttribute('aria-checked', 'true')
    expect(JSON.parse(localStorage.getItem('gmv_skip_prefs') ?? '{}')).toMatchObject({
      autoSkipIntro: true,
      autoSkipOutro: false,
    })
    localStorage.removeItem('gmv_skip_prefs')
  })

  it('renders Trakt, SIMKL, and MDBList cards with masked placeholders, Client Secret for both Trakt & SIMKL, and never shows raw keys', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        ownApp('trakt'),
        ownApp('simkl'),
        makeStatus('mdblist', {
          configured: true,
          connected: true,
          username: 'demo-user',
          api_key_masked: 'mdb_****9999',
          last_sync_at: '2026-11-25T10:00:00Z',
        }),
      ],
    })

    renderSettings()

    expect(await screen.findByText('Trakt')).toBeInTheDocument()
    expect(screen.getByText('SIMKL')).toBeInTheDocument()
    expect(screen.getByText('MDBList')).toBeInTheDocument()
    expect(screen.getByText('@demo-user')).toBeInTheDocument()

    await openSetup('mdblist')

    // Both Trakt and SIMKL expose Client ID & Client Secret inputs, open at once
    // because these viewers connected with an app of their own.
    expect(screen.getByLabelText('Trakt Client ID')).toHaveAttribute('type', 'password')
    expect(screen.getByLabelText('Trakt Client Secret')).toHaveAttribute('type', 'password')
    expect(screen.getByLabelText('SIMKL Client ID')).toHaveAttribute('type', 'password')
    expect(screen.getByLabelText('SIMKL Client Secret')).toHaveAttribute('type', 'password')
    expect(screen.getByLabelText('Trakt Client ID')).toHaveAttribute('placeholder', 'Kayıtlı: trakt****1234')

    const mdbInput = screen.getByLabelText('MDBList API anahtarı')
    expect(mdbInput).toHaveValue('')
    expect(mdbInput).toHaveAttribute('placeholder', 'Kayıtlı: mdb_****9999')
    expect(mdbInput).toHaveAttribute('type', 'password')
    expect(screen.getByText(/OAuth veya callback adresi gerekmez/)).toBeInTheDocument()
  })

  // Trakt and SIMKL are not covered here any more: for a viewer on the server's
  // credentials the enabled switch is unreachable before connecting (there is no
  // save step to carry it), so "unconfigured defaults to enabled" can only be
  // observed on MDBList. The legacy-key save path is the next test.
  it('defaults an unconfigured MDBList to enabled=true even if the backend returns enabled=false', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt', { configured: false, enabled: false, server_credentials: true }),
        makeStatus('simkl', { configured: false, enabled: false, server_credentials: true }),
        makeStatus('mdblist', { configured: false, enabled: false }),
      ],
    })
    replyWith('put', '/user/integrations/mdblist', {
      integration: makeStatus('mdblist', { configured: true, api_key_masked: 'mdb_****1' }),
    })

    renderSettings()
    await screen.findByText('MDBList')
    await openSetup('mdblist')

    expect(screen.getByRole('switch', { name: 'MDBList etkin' })).toBeChecked()
    await userEvent.type(screen.getByLabelText('MDBList API anahtarı'), 'mdb-key')
    await userEvent.click(
      within(screen.getByTestId('integration-card-mdblist')).getByRole('button', { name: 'Kaydet' }),
    )
    await waitFor(() => {
      const puts = callsTo('/user/integrations/mdblist').filter((c) => c.method === 'put')
      expect(puts).toHaveLength(1)
      expect(puts[0].body).toEqual({ api_key: 'mdb-key', enabled: true })
    })
  })

  it('saves a SIMKL app of the viewer’s own with ID and secret only, and shows the stored result', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt'),
        makeStatus('simkl', { server_credentials: true }),
        makeStatus('mdblist'),
      ],
    })
    replyWith('put', '/user/integrations/simkl', {
      integration: ownApp('simkl', {
        api_key_masked: 'simk****1234',
        has_api_secret: true,
        server_credentials: true,
      }),
    })

    renderSettings()
    await screen.findByText('SIMKL')
    const simkl = screen.getByTestId('integration-card-simkl')
    await userEvent.click(within(simkl).getByRole('button', { name: 'Kendi uygulamanı kullan' }))
    await userEvent.type(screen.getByLabelText('SIMKL Client ID'), 'simkl-client-1234')
    await userEvent.type(screen.getByLabelText('SIMKL Client Secret'), 'simkl-secret-5678')
    await userEvent.click(within(simkl).getByRole('button', { name: 'Kaydet' }))

    await waitFor(() => {
      const puts = callsTo('/user/integrations/simkl').filter((c) => c.method === 'put')
      expect(puts).toHaveLength(1)
      expect(puts[0].body).toEqual({ api_key: 'simkl-client-1234', api_secret: 'simkl-secret-5678' }) // ggignore: sahte test değeri
    })
    expect(await within(simkl).findByText('Uygulama bilgileri kaydedildi.')).toBeInTheDocument()
    expect(within(simkl).getByText('Kendi uygulaman')).toBeInTheDocument()
    expect(screen.getByLabelText('SIMKL Client ID')).toHaveValue('')
    expect(screen.getByLabelText('SIMKL Client ID')).toHaveAttribute('placeholder', 'Kayıtlı: simk****1234')
  })

  it('renders copyable Callback (Redirect) URI boxes for Trakt and SIMKL and copies to clipboard', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [ownApp('trakt'), ownApp('simkl'), makeStatus('mdblist')],
    })
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    renderSettings()
    await screen.findByText('SIMKL')

    await openSetup('trakt')
    await openSetup('simkl')

    const expectedTraktUri = `${window.location.origin}/api/auth/callback/trakt`
    const expectedSimklUri = `${window.location.origin}/api/auth/callback/simkl`

    expect(screen.getByTestId('trakt-callback-uri')).toHaveTextContent(expectedTraktUri)
    expect(screen.getByTestId('simkl-callback-uri')).toHaveTextContent(expectedSimklUri)

    await userEvent.click(screen.getByRole('button', { name: 'SIMKL Callback URI’sini kopyala' }))
    expect(writeText).toHaveBeenCalledWith(expectedSimklUri)
    expect(await screen.findByText('Kopyalandı')).toBeInTheDocument()
  })

  it('starts OAuth2 authorization for SIMKL and Trakt and redirects via oauthRedirect.assign', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        ownApp('trakt'),
        makeStatus('simkl', { server_credentials: true }),
        makeStatus('mdblist'),
      ],
    })
    replyWith('post', '/user/integrations/simkl/oauth/start', {
      provider: 'simkl',
      redirect_uri: `${window.location.origin}/api/auth/callback/simkl`,
      authorize_url: 'https://simkl.com/oauth2/authorize?response_type=code&client_id=simkl-id',
    })
    replyWith('post', '/user/integrations/trakt/oauth/start', {
      provider: 'trakt',
      redirect_uri: `${window.location.origin}/api/auth/callback/trakt`,
      authorize_url: 'https://trakt.tv/oauth/authorize?response_type=code&client_id=trakt-id',
    })

    const assignSpy = vi.spyOn(oauthRedirect, 'assign').mockImplementation(() => undefined)

    renderSettings()
    await screen.findByText('SIMKL')

    await openSetup('trakt')
    await openSetup('simkl')

    // The server picks the app, so no keys travel with the request.
    await userEvent.click(screen.getByRole('button', { name: 'SIMKL ile bağlan' }))

    await waitFor(() => {
      const posts = callsTo('/user/integrations/simkl/oauth/start')
      expect(posts).toHaveLength(1)
      expect(posts[0].body).toEqual({ redirect_uri: `${window.location.origin}/api/auth/callback/simkl` })
    })
    expect(assignSpy).toHaveBeenCalledWith(
      'https://simkl.com/oauth2/authorize?response_type=code&client_id=simkl-id',
    )

    await userEvent.click(screen.getByRole('button', { name: 'Trakt ile bağlan' }))

    await waitFor(() => {
      const posts = callsTo('/user/integrations/trakt/oauth/start')
      expect(posts).toHaveLength(1)
      expect(posts[0].body).toEqual({ redirect_uri: `${window.location.origin}/api/auth/callback/trakt` })
    })
    expect(assignSpy).toHaveBeenCalledWith(
      'https://trakt.tv/oauth/authorize?response_type=code&client_id=trakt-id',
    )
  })

  it('does not connect with the shared app behind the back of keys that were typed but not saved', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        ownApp('trakt', { server_credentials: true }),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    renderSettings()
    await screen.findByText('Trakt')
    await openSetup('trakt')
    await userEvent.type(screen.getByLabelText('Trakt Client ID'), 'half-done')
    await userEvent.click(screen.getByRole('button', { name: 'Trakt ile bağlan' }))

    expect(await screen.findByText('Önce kendi uygulama bilgilerini kaydet.')).toBeInTheDocument()
    expect(callsTo('/user/integrations/trakt/oauth/start')).toHaveLength(0)
  })

  it('handles OAuth2 callback success query params, refreshes integrations, and cleans URL', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt'),
        makeStatus('simkl', {
          configured: true,
          connected: true,
          username: 'simkl_oauth',
          has_access_token: true,
          has_refresh_token: true,
          token_expires_at: '2026-12-25T18:00:00Z',
        }),
        makeStatus('mdblist'),
      ],
    })

    renderSettings('/settings?integration=simkl&status=connected')

    const simklCard = await screen.findByTestId('integration-card-simkl')
    expect(
      within(simklCard).getByText('Bağlantı tamamlandı. Oturumun otomatik olarak yenilenecek.'),
    ).toBeInTheDocument()
    expect(within(simklCard).getByText(/Oturum otomatik yenileniyor, sonraki yenileme/)).toBeInTheDocument()
    expect(screen.getByTestId('location-search')).toHaveTextContent('')
  })

  it('handles OAuth2 callback error query params with reason and cleans URL', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [makeStatus('trakt'), makeStatus('simkl'), makeStatus('mdblist')],
    })

    renderSettings('/settings?integration=trakt&status=error&reason=access_denied')

    const traktCard = await screen.findByTestId('integration-card-trakt')
    expect(within(traktCard).getByRole('alert')).toHaveTextContent('Bağlantı kurulamadı: access_denied')
    // The way to retry is already open.
    expect(within(traktCard).getByRole('button', { name: 'Trakt ile bağlan' })).toBeInTheDocument()
    expect(screen.getByTestId('location-search')).toHaveTextContent('')
  })

  it('shows manual token renewal hint when connected without refresh token', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt', {
          configured: true,
          connected: true,
          has_access_token: true,
          has_refresh_token: false,
        }),
        makeStatus('simkl'),
        makeStatus('mdblist', {
          configured: true,
          connected: true,
          has_refresh_token: false,
        }),
      ],
    })

    renderSettings()
    const traktCard = await screen.findByTestId('integration-card-trakt')
    expect(
      within(traktCard).getByText(
        /Elle girilmiş bir token kullanılıyor\. Otomatik yenilenmesi için Trakt ile yeniden bağlan/,
      ),
    ).toBeInTheDocument()

    // MDBList should never show the OAuth renewal hint.
    const mdbCard = screen.getByTestId('integration-card-mdblist')
    expect(within(mdbCard).queryByText(/Elle girilmiş bir token/)).toBeNull()
  })

  it('saves MDBList API key, starts a background sync, and disconnects', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [makeStatus('trakt'), makeStatus('simkl'), makeStatus('mdblist')],
    })
    replyWith('put', '/user/integrations/mdblist', {
      integration: makeStatus('mdblist', {
        configured: true,
        connected: true,
        username: 'mdb_tester',
        api_key_masked: 'abcd****wxyz',
      }),
    })
    replyWith('post', '/user/integrations/mdblist/sync', { status: 'started' })
    replyWith('delete', '/user/integrations/mdblist', { ok: true })

    renderSettings()
    await screen.findByText('MDBList')

    await openSetup('mdblist')
    await userEvent.type(screen.getByLabelText('MDBList API anahtarı'), 'super-secret-mdb-key')
    const mdbCard = screen.getByTestId('integration-card-mdblist')
    await userEvent.click(within(mdbCard).getByRole('button', { name: 'Kaydet' }))

    await waitFor(() => {
      const puts = callsTo('/user/integrations/mdblist').filter((c) => c.method === 'put')
      expect(puts).toHaveLength(1)
      expect(puts[0].body).toEqual({ api_key: 'super-secret-mdb-key', enabled: true })
    })
    expect(await screen.findByText('@mdb_tester')).toBeInTheDocument()

    // Trigger MDBList sync: the server answers 202 at once, the page shows it running.
    await userEvent.click(within(mdbCard).getByRole('button', { name: 'Şimdi eşitle' }))
    expect(await within(mdbCard).findByText('Eşitleniyor…')).toBeInTheDocument()
    expect(callsTo('/user/integrations/mdblist/sync')).toHaveLength(1)

    // Disconnect MDBList.
    await userEvent.click(within(mdbCard).getByRole('button', { name: 'Bağlantıyı kaldır' }))
    const dialog = await screen.findByRole('dialog', { name: 'MDBList bağlantısı kaldırılsın mı?' })
    expect(callsTo('/user/integrations/mdblist').filter((c) => c.method === 'delete')).toHaveLength(0)
    await userEvent.click(within(dialog).getByRole('button', { name: 'Bağlantıyı kaldır' }))
    await waitFor(() => {
      expect(callsTo('/user/integrations/mdblist').filter((c) => c.method === 'delete')).toHaveLength(1)
    })
    expect(screen.queryByText('@mdb_tester')).toBeNull()
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('supports the Trakt and SIMKL device-code flows inside the collapsible advanced section', async () => {
    // After a successful poll the server reports the account as connected, which
    // the page re-reads; the list endpoint has to say the same.
    const done = { trakt: false, simkl: false }
    const traktConnected = ownApp('trakt', {
      connected: true,
      username: 'trakt_user',
      has_access_token: true,
    })
    const simklConnected = ownApp('simkl', {
      connected: true,
      username: 'simkl_user',
      has_access_token: true,
    })
    onRoute('get', '/user/integrations', () => ({
      data: {
        integrations: [
          done.trakt ? traktConnected : ownApp('trakt'),
          done.simkl ? simklConnected : ownApp('simkl'),
          makeStatus('mdblist'),
        ],
      },
    }))
    replyWith('post', '/user/integrations/trakt/device-code', {
      provider: 'trakt',
      device_code: 'dev-code-123',
      user_code: 'TRKT-8842',
      verification_url: 'https://trakt.tv/activate',
      expires_in: 600,
      interval: 5,
    })
    onRoute('post', '/user/integrations/trakt/device-poll', () => {
      done.trakt = true
      return {
        data: {
          status: 'connected',
          username: 'trakt_user',
          integration: makeStatus('trakt', {
            configured: true,
            connected: true,
            username: 'trakt_user',
            has_access_token: true,
          }),
        },
      }
    })
    replyWith('post', '/user/integrations/simkl/device-code', {
      provider: 'simkl',
      user_code: 'SMKL99',
      verification_url: 'https://simkl.com/pin',
      expires_in: 600,
      interval: 5,
    })
    onRoute('post', '/user/integrations/simkl/device-poll', () => {
      done.simkl = true
      return {
        data: {
          status: 'connected',
          username: 'simkl_user',
          integration: makeStatus('simkl', {
            configured: true,
            connected: true,
            username: 'simkl_user',
            has_access_token: true,
          }),
        },
      }
    })

    renderSettings()
    await screen.findByText('Trakt')

    // Trakt device auth flow inside collapsible <details>.
    const traktCard = await openSetup('trakt')
    await userEvent.click(within(traktCard).getByText('Başka bir yolla bağlan'))
    await userEvent.click(within(traktCard).getByRole('button', { name: 'Cihaz kodu ile bağlan' }))

    expect(await screen.findByText('TRKT-8842')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'https://trakt.tv/activate' })).toHaveAttribute(
      'href',
      'https://trakt.tv/activate',
    )

    await userEvent.click(within(traktCard).getByRole('button', { name: 'Bağlantıyı doğrula' }))
    expect(await screen.findByText('@trakt_user')).toBeInTheDocument()
    expect(callsTo('/user/integrations/trakt/device-poll')[0]?.body).toEqual({
      device_code: 'dev-code-123',
      user_code: 'TRKT-8842',
    })

    // SIMKL device-code flow inside collapsible <details>.
    const simklCard = await openSetup('simkl')
    await userEvent.click(within(simklCard).getByText('Başka bir yolla bağlan'))
    await userEvent.click(within(simklCard).getByRole('button', { name: 'Cihaz kodu ile bağlan' }))

    expect(await screen.findByText('SMKL99')).toBeInTheDocument()
    await userEvent.click(within(simklCard).getByRole('button', { name: 'Bağlantıyı doğrula' }))
    expect(await screen.findByText('@simkl_user')).toBeInTheDocument()
  })

  it('applies the switch of a stored service at once, without sending half-typed secrets', async () => {
    const stored = makeStatus('simkl', {
      configured: true,
      connected: true,
      has_refresh_token: true,
      username: 'demo-user',
    })
    replyWith('get', '/user/integrations', {
      integrations: [makeStatus('trakt'), stored, makeStatus('mdblist')],
    })
    replyWith('put', '/user/integrations/simkl', { integration: { ...stored, enabled: false } })

    renderSettings()
    await screen.findByText('@demo-user')
    await openSetup('simkl')
    await userEvent.type(screen.getByLabelText('SIMKL Client ID'), 'yarım')
    await userEvent.click(screen.getByRole('switch', { name: 'SIMKL etkin' }))

    await waitFor(() => {
      const puts = callsTo('/user/integrations/simkl').filter((c) => c.method === 'put')
      expect(puts).toHaveLength(1)
      expect(puts[0].body).toEqual({ enabled: false })
    })
    expect(screen.getByRole('switch', { name: 'SIMKL etkin' })).not.toBeChecked()
    expect(screen.getByText(/eşitleme duraklatıldı/)).toBeInTheDocument()
    expect(screen.getByLabelText('SIMKL Client ID')).toHaveValue('yarım')
  })

  it('puts the switch back and says why when the server refuses it', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt'),
        makeStatus('simkl', { configured: true, connected: true }),
        makeStatus('mdblist'),
      ],
    })
    onRoute('put', '/user/integrations/simkl', () => {
      throw new Error('boom')
    })

    renderSettings()
    await userEvent.click(await screen.findByRole('switch', { name: 'SIMKL etkin' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Ayar güncellenemedi.')
    expect(screen.getByRole('switch', { name: 'SIMKL etkin' })).toBeChecked()
  })

  it('offers only the actions a state can use', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt'),
        makeStatus('simkl', { configured: true }),
        makeStatus('mdblist', { configured: true, connected: true }),
      ],
    })

    renderSettings()
    // The own-app section has its own buttons; this is about the card's actions.
    const actions = (card: HTMLElement) =>
      within(card)
        .getAllByRole('button')
        .filter((b) => !b.closest('[data-testid$="-own-app"]'))
        .map((b) => b.textContent)
    const trakt = await screen.findByTestId('integration-card-trakt')
    expect(actions(trakt)).toEqual(['Bağla'])

    const simkl = screen.getByTestId('integration-card-simkl')
    expect(actions(simkl)).toEqual(['Bağlantıyı tamamla', 'Bağlantıyı kaldır'])

    const mdblist = screen.getByTestId('integration-card-mdblist')
    expect(within(mdblist).getByRole('button', { name: 'Şimdi eşitle' })).toBeInTheDocument()
  })

  it('keeps the rest of the page when the integrations cannot be loaded, and retries', async () => {
    let fail = true
    onRoute('get', '/user/integrations', () => {
      if (fail) throw new Error('boom')
      return { data: { integrations: [makeStatus('trakt')] } }
    })

    renderSettings()
    expect(await screen.findByRole('alert')).toHaveTextContent('Bağlantıların yüklenemedi')
    expect(screen.getByRole('heading', { level: 1, name: 'Ayarlar' })).toBeInTheDocument()

    fail = false
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(await screen.findByText('Trakt')).toBeInTheDocument()
  })

  it('has no axe violations with a setup open', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt', { server_credentials: true }),
        makeStatus('simkl', {
          configured: true,
          connected: true,
          server_credentials: true,
          api_key_masked: 'simk****1234',
          sync: {
            last_full_sync_at: '2026-12-19T10:00:00Z',
            last_checked_at: '2026-12-19T11:00:00Z',
            last_result: { pulled_episodes: 4, pushed: 1, warnings: ['kota düşük'] },
            last_error: null,
            running: false,
            pending_outbox: 2,
            dead_outbox: 1,
            unmatched_count: 3,
            quota: { limit: 10000, remaining: 9000, reset_at: '2026-12-20T05:00:00Z', tier: 'vip' },
            limits: { watchlist_used: 0, watchlist_max: null },
          },
        }),
        makeStatus('mdblist'),
      ],
    })

    const { container } = renderSettings()
    await screen.findByText('Trakt')
    await openSetup('trakt')
    await openSetup('mdblist')

    expect(await axe(container)).toHaveNoViolations()
  })
})

function connected(
  provider: IntegrationStatus['provider'],
  sync: IntegrationSyncState,
  overrides: Partial<IntegrationStatus> = {},
): IntegrationStatus {
  return makeStatus(provider, {
    configured: true,
    connected: true,
    username: 'demo-user',
    has_refresh_token: true,
    server_credentials: true,
    sync,
    ...overrides,
  })
}

function throttled(retryAfter: number) {
  return () => {
    throw Object.assign(new Error('429'), {
      response: {
        status: 429,
        data: { error: 'Yeniden eşitlemek için bekleyin', retry_after: retryAfter },
        headers: { 'retry-after': String(retryAfter) },
      },
    })
  }
}

describe('SettingsPage manual sync', () => {
  beforeEach(() => {
    // Only the clock is fake; waitFor and the mock client keep their real timers.
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'],
      shouldAdvanceTime: true,
    })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const user = () => userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
  const card = () => screen.getByTestId('integration-card-trakt')
  const syncButton = () => within(card()).getByRole('button', { name: 'Şimdi eşitle' })

  it('shares each poll when Trakt and SIMKL are already running on mount', async () => {
    let running = true
    onRoute('get', '/user/integrations', () => ({
      data: {
        integrations: [
          connected('trakt', makeSync({ running })),
          connected('simkl', makeSync({ running })),
          makeStatus('mdblist'),
        ],
      },
    }))
    renderSettings()
    expect(await screen.findAllByText('Eşitleniyor…')).toHaveLength(2)
    const initial = callsTo('/user/integrations').length
    await act(() => vi.advanceTimersByTimeAsync(3100))
    expect(callsTo('/user/integrations')).toHaveLength(initial + 1)
    running = false
    await act(() => vi.advanceTimersByTimeAsync(3100))
    expect(screen.getAllByText('Eşitleme tamamlandı.')).toHaveLength(2)
    await act(() => vi.advanceTimersByTimeAsync(30000))
    expect(callsTo('/user/integrations')).toHaveLength(initial + 2)
  })

  it('shows the running state after a 202, polls every 3 s and shows the result when it stops', async () => {
    let phase: 'idle' | 'running' | 'done' = 'idle'
    onRoute('get', '/user/integrations', () => ({
      data: {
        integrations: [
          connected(
            'trakt',
            phase === 'done'
              ? makeSync({
                  last_result: { pulled_episodes: 12, pushed: 1 },
                  last_full_sync_at: '2026-12-19T12:00:00Z',
                })
              : makeSync({ running: phase === 'running' }),
          ),
          makeStatus('simkl'),
          makeStatus('mdblist'),
        ],
      },
    }))
    onRoute('post', '/user/integrations/trakt/sync', () => {
      phase = 'running'
      return { data: { status: 'started' }, status: 202 }
    })

    renderSettings()
    const u = user()
    await screen.findByTestId('integration-card-trakt')
    expect(callsTo('/user/integrations')).toHaveLength(1)

    await u.click(syncButton())
    expect(await within(card()).findByText('Eşitleniyor…')).toBeInTheDocument()
    expect(callsTo('/user/integrations/trakt/sync')).toHaveLength(1)
    expect(syncButton()).toHaveAttribute('aria-disabled', 'true')
    expect(within(card()).getByRole('status')).toHaveAttribute('aria-live', 'polite')

    // Not yet: the first poll is 3 s after the 202.
    await act(() => vi.advanceTimersByTimeAsync(2500))
    expect(callsTo('/user/integrations')).toHaveLength(1)

    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(callsTo('/user/integrations')).toHaveLength(2)
    expect(within(card()).getByText('Eşitleniyor…')).toBeInTheDocument()

    phase = 'done'
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(callsTo('/user/integrations')).toHaveLength(3)
    expect(within(card()).queryByText('Eşitleniyor…')).toBeNull()
    expect(within(card()).getByText('Eşitleme tamamlandı.')).toBeInTheDocument()
    expect(within(card()).getByTestId('sync-result-trakt')).toHaveTextContent(
      '12 bölüm içe aktarıldı · 1 gönderildi',
    )
    expect(syncButton()).not.toHaveAttribute('aria-disabled')

    // Polling stopped.
    await act(() => vi.advanceTimersByTimeAsync(20_000))
    expect(callsTo('/user/integrations')).toHaveLength(3)
  })

  it('tells the viewer after about three minutes, then keeps watching slowly until the server stops it', async () => {
    let running = true
    onRoute('get', '/user/integrations', () => ({
      data: {
        integrations: [connected('trakt', makeSync({ running })), makeStatus('simkl'), makeStatus('mdblist')],
      },
    }))

    renderSettings()
    // The server already reports it running, so it is followed without a click.
    expect(
      await within(await screen.findByTestId('integration-card-trakt')).findByText('Eşitleniyor…'),
    ).toBeInTheDocument()

    await act(() => vi.advanceTimersByTimeAsync(3 * 60 * 1000 - 100))
    expect(within(card()).queryByText(/hâlâ sürüyor/)).toBeNull()
    await act(() => vi.advanceTimersByTimeAsync(6000))
    expect(within(card()).getByRole('alert')).toHaveTextContent('Eşitleme hâlâ sürüyor')
    // The server still says running: the indicator and the blocked button must not be stuck for good.
    expect(within(card()).getByText('Eşitleniyor…')).toBeInTheDocument()
    expect(syncButton()).toHaveAttribute('aria-disabled', 'true')

    // From here on every 30 s, not every 3 s.
    const fast = callsTo('/user/integrations').length
    expect(fast).toBeGreaterThanOrEqual(55)
    expect(fast).toBeLessThanOrEqual(62)
    await act(() => vi.advanceTimersByTimeAsync(20_000))
    expect(callsTo('/user/integrations')).toHaveLength(fast)
    await act(() => vi.advanceTimersByTimeAsync(12_000))
    expect(callsTo('/user/integrations')).toHaveLength(fast + 1)
    expect(within(card()).getByText('Eşitleniyor…')).toBeInTheDocument()

    running = false
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    expect(callsTo('/user/integrations')).toHaveLength(fast + 2)
    expect(within(card()).queryByText('Eşitleniyor…')).toBeNull()
    expect(within(card()).getByText('Eşitleme tamamlandı.')).toBeInTheDocument()
    expect(syncButton()).not.toHaveAttribute('aria-disabled')

    // Nothing left to poll.
    await act(() => vi.advanceTimersByTimeAsync(120_000))
    expect(callsTo('/user/integrations')).toHaveLength(fast + 2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('keeps focus on “Şimdi senkronize et” while the sync it started runs', async () => {
    onRoute('get', '/user/integrations', () => ({
      data: { integrations: [connected('trakt', makeSync()), makeStatus('simkl'), makeStatus('mdblist')] },
    }))
    onRoute('post', '/user/integrations/trakt/sync', () => ({ data: { status: 'started' }, status: 202 }))
    renderSettings()
    await screen.findByTestId('integration-card-trakt')

    const button = syncButton()
    await user().click(button)
    await within(card()).findByText('Eşitleniyor…')
    expect(syncButton()).toBe(button)
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveFocus()

    // A click while blocked starts nothing.
    await user().click(button)
    expect(callsTo('/user/integrations/trakt/sync')).toHaveLength(1)
  })

  it('stops polling when the page goes away', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        connected('trakt', makeSync({ running: true })),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    const { unmount } = renderSettings()
    await within(await screen.findByTestId('integration-card-trakt')).findByText('Eşitleniyor…')
    await act(() => vi.advanceTimersByTimeAsync(3100))
    const before = callsTo('/user/integrations').length
    expect(before).toBe(2)

    unmount()
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    expect(callsTo('/user/integrations')).toHaveLength(before)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('keeps polling through a failed poll', async () => {
    let fail = false
    let running = true
    onRoute('get', '/user/integrations', () => {
      if (fail) throw new Error('boom')
      return {
        data: {
          integrations: [
            connected('trakt', makeSync({ running })),
            makeStatus('simkl'),
            makeStatus('mdblist'),
          ],
        },
      }
    })
    renderSettings()
    await within(await screen.findByTestId('integration-card-trakt')).findByText('Eşitleniyor…')

    fail = true
    await act(() => vi.advanceTimersByTimeAsync(3100))
    expect(within(card()).getByText('Eşitleniyor…')).toBeInTheDocument()

    fail = false
    running = false
    await act(() => vi.advanceTimersByTimeAsync(3000))
    expect(within(card()).queryByText('Eşitleniyor…')).toBeNull()
    expect(within(card()).getByText('Eşitleme tamamlandı.')).toBeInTheDocument()
  })

  it('answers a 429 with a countdown and a disabled button, then allows another try', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [connected('trakt', makeSync()), makeStatus('simkl'), makeStatus('mdblist')],
    })
    onRoute('post', '/user/integrations/trakt/sync', throttled(3))

    renderSettings()
    const u = user()
    await screen.findByTestId('integration-card-trakt')
    await u.click(syncButton())

    expect(await within(card()).findByText('3 sn sonra tekrar deneyebilirsin')).toBeInTheDocument()
    expect(syncButton()).toHaveAttribute('aria-disabled', 'true')
    // Not an error banner: the countdown is the message.
    expect(within(card()).queryByRole('alert')).toBeNull()
    expect(within(card()).queryByText('Eşitleniyor…')).toBeNull()

    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(within(card()).getByText('2 sn sonra tekrar deneyebilirsin')).toBeInTheDocument()
    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(within(card()).getByText('1 sn sonra tekrar deneyebilirsin')).toBeInTheDocument()

    await act(() => vi.advanceTimersByTimeAsync(1000))
    expect(within(card()).queryByText(/sn sonra tekrar/)).toBeNull()
    expect(syncButton()).not.toHaveAttribute('aria-disabled')
    expect(vi.getTimerCount()).toBe(0)
  })

  it('shows the server’s own words when a sync cannot start', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [connected('trakt', makeSync()), makeStatus('simkl'), makeStatus('mdblist')],
    })
    onRoute('post', '/user/integrations/trakt/sync', () => {
      throw Object.assign(new Error('400'), {
        response: { status: 400, data: { detail: 'Integration not connected or disabled' } },
      })
    })
    renderSettings()
    await user().click(
      await within(await screen.findByTestId('integration-card-trakt')).findByRole('button', {
        name: 'Şimdi eşitle',
      }),
    )
    expect(await within(card()).findByRole('alert')).toHaveTextContent(
      'Integration not connected or disabled',
    )
    expect(syncButton()).not.toHaveAttribute('aria-disabled')
  })
})

describe('SettingsPage dead outbox', () => {
  it('retries the dead entries, then refreshes the status', async () => {
    let dead = 2
    onRoute('get', '/user/integrations', () => ({
      data: {
        integrations: [
          connected('trakt', makeSync({ pending_outbox: 1, dead_outbox: dead })),
          makeStatus('simkl'),
          makeStatus('mdblist'),
        ],
      },
    }))
    onRoute('post', '/user/integrations/trakt/outbox/retry', () => {
      dead = 0
      return { data: { retried: 2 } }
    })

    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    expect(trakt).toHaveTextContent('2 işlem gönderilemedi')

    await userEvent.click(within(trakt).getByRole('button', { name: 'Tekrar dene' }))

    await waitFor(() => expect(within(trakt).queryByRole('button', { name: 'Tekrar dene' })).toBeNull())
    expect(callsTo('/user/integrations/trakt/outbox/retry')).toHaveLength(1)
    expect(callsTo('/user/integrations')).toHaveLength(2)
    expect(trakt).not.toHaveTextContent('gönderilemedi')
    expect(within(trakt).getByText('2 işlem yeniden kuyruğa alındı.')).toBeInTheDocument()
  })

  it('keeps focus on “Yeniden dene” while the retry runs', async () => {
    const gate = deferredResponse()
    replyWith('get', '/user/integrations', {
      integrations: [
        connected('trakt', makeSync({ dead_outbox: 2 })),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    onRoute('post', '/user/integrations/trakt/outbox/retry', () => gate.promise)
    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    const button = within(trakt).getByRole('button', { name: 'Tekrar dene' })

    await userEvent.click(button)
    await waitFor(() => expect(button).toHaveAttribute('aria-disabled', 'true'))
    expect(button).toHaveFocus()
    await userEvent.click(button)
    expect(callsTo('/user/integrations/trakt/outbox/retry')).toHaveLength(1)

    gate.resolve({ data: { retried: 2 } })
    await waitFor(() =>
      expect(within(trakt).getByText('2 işlem yeniden kuyruğa alındı.')).toBeInTheDocument(),
    )
  })

  it('says so when the retry fails and leaves the button', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        connected('trakt', makeSync({ dead_outbox: 2 })),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    onRoute('post', '/user/integrations/trakt/outbox/retry', () => {
      throw new Error('boom')
    })
    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Tekrar dene' }))
    expect(await within(trakt).findByRole('alert')).toHaveTextContent('İşlemler tekrar denenemedi.')
    expect(within(trakt).getByRole('button', { name: 'Tekrar dene' })).not.toHaveAttribute('aria-disabled')
  })
})

describe('SettingsPage server credentials', () => {
  it('connects through the server’s app without sending any keys', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt', { server_credentials: true }),
        makeStatus('simkl', { server_credentials: true }),
        makeStatus('mdblist'),
      ],
    })
    replyWith('post', '/user/integrations/trakt/oauth/start', {
      provider: 'trakt',
      redirect_uri: `${window.location.origin}/api/auth/callback/trakt`,
      authorize_url: 'https://trakt.tv/oauth/authorize?client_id=server',
    })
    const assignSpy = vi.spyOn(oauthRedirect, 'assign').mockImplementation(() => undefined)

    renderSettings()
    await screen.findByText('Trakt')
    await openSetup('trakt')
    expect(screen.queryByLabelText('Trakt Client ID')).toBeNull()
    expect(screen.queryByLabelText('Trakt Client Secret')).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: 'Trakt ile bağlan' }))
    await waitFor(() => {
      expect(callsTo('/user/integrations/trakt/oauth/start')[0]?.body).toEqual({
        redirect_uri: `${window.location.origin}/api/auth/callback/trakt`,
      })
    })
    expect(assignSpy).toHaveBeenCalledWith('https://trakt.tv/oauth/authorize?client_id=server')
  })

  it('saves a Trakt app with the ID alone', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt', { server_credentials: true }),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    replyWith('put', '/user/integrations/trakt', {
      integration: makeStatus('trakt', {
        server_credentials: true,
        api_key_masked: 'trak****9',
        has_api_secret: false,
        configured: true,
      }),
    })
    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Kendi uygulamanı kullan' }))
    await userEvent.type(screen.getByLabelText('Trakt Client ID'), 'trakt-public-id')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Kaydet' }))

    await waitFor(() => {
      expect(callsTo('/user/integrations/trakt').filter((c) => c.method === 'put')[0]?.body).toEqual({
        api_key: 'trakt-public-id',
      })
    })
    expect(await within(trakt).findByText('Kendi uygulaman')).toBeInTheDocument()
    // No confirmation: nothing was connected.
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('confirms a switch of app while connected, then shows the connection as cut', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        connected('trakt', makeSync({ pending_outbox: 2 }), { credential_source: 'server' }),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    replyWith('put', '/user/integrations/trakt', {
      integration: makeStatus('trakt', {
        configured: true,
        connected: false,
        server_credentials: true,
        credential_source: 'user',
        api_key_masked: 'trak****9',
      }),
    })
    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Kendi uygulamanı kullan' }))
    await userEvent.type(screen.getByLabelText('Trakt Client ID'), 'my-own-id')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Kaydet' }))

    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent(
      'Uygulama bilgileri değişirse mevcut bağlantı kesilir ve yeniden giriş yapman gerekir.',
    )
    expect(callsTo('/user/integrations/trakt').filter((c) => c.method === 'put')).toHaveLength(0)

    await userEvent.click(within(dialog).getByRole('button', { name: 'Değiştir' }))
    await waitFor(() =>
      expect(callsTo('/user/integrations/trakt').filter((c) => c.method === 'put')[0]?.body).toEqual({
        api_key: 'my-own-id',
      }),
    )
    expect(
      await within(trakt).findByText(/Bağlantı kesildi; “Bağla” ile yeniden giriş yap\./),
    ).toBeInTheDocument()
    // No longer connected: the status card and the sync button are gone, Bağla is back.
    expect(within(trakt).queryByRole('region', { name: 'Eşitleme durumu' })).toBeNull()
    expect(within(trakt).queryByRole('button', { name: 'Şimdi eşitle' })).toBeNull()
    expect(within(trakt).getByRole('button', { name: 'Bağlantıyı tamamla' })).toBeEnabled()
  })

  it('shows the server’s 400 when the app is refused', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt'),
        makeStatus('simkl', { server_credentials: true }),
        makeStatus('mdblist'),
      ],
    })
    onRoute('put', '/user/integrations/simkl', () => {
      throw Object.assign(new Error('400'), {
        response: { status: 400, data: { detail: 'SIMKL Client ID biçimi geçersiz.' } },
      })
    })
    renderSettings()
    const simkl = await screen.findByTestId('integration-card-simkl')
    await userEvent.click(within(simkl).getByRole('button', { name: 'Kendi uygulamanı kullan' }))
    await userEvent.type(screen.getByLabelText('SIMKL Client ID'), 'bad id')
    await userEvent.type(screen.getByLabelText('SIMKL Client Secret'), 'secret')
    await userEvent.click(within(simkl).getByRole('button', { name: 'Kaydet' }))

    expect(await within(simkl).findByText('SIMKL Client ID biçimi geçersiz.')).toBeInTheDocument()
    // What was typed stays for another try.
    expect(screen.getByLabelText('SIMKL Client ID')).toHaveValue('bad id')
  })

  it('keeps Bağla and the masked key after disconnecting an own app', async () => {
    let disconnected = false
    const own = {
      credential_source: 'user' as const,
      api_key_masked: 'trak****1234',
      server_credentials: true,
    }
    onRoute('get', '/user/integrations', () => ({
      data: {
        integrations: [
          disconnected
            ? makeStatus('trakt', { ...own, configured: true, connected: false, has_api_secret: false })
            : connected('trakt', makeSync(), own),
          makeStatus('simkl'),
          makeStatus('mdblist'),
        ],
      },
    }))
    onRoute('delete', '/user/integrations/trakt', () => {
      disconnected = true
      return { data: { ok: true } }
    })
    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Bağlantıyı kaldır' }))
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Bağlantıyı kaldır' }))

    await waitFor(() =>
      expect(within(trakt).queryByRole('region', { name: 'Eşitleme durumu' })).toBeNull(),
    )
    expect(within(trakt).getByText('Bağlantı kaldırıldı.')).toBeInTheDocument()
    expect(callsTo('/user/integrations')).toHaveLength(2)
    expect(within(trakt).getByRole('button', { name: 'Bağlantıyı tamamla' })).toBeEnabled()
    expect(within(trakt).queryByText(/yöneticiden ortak uygulamayı/)).toBeNull()
    expect(within(trakt).getByText('Kendi uygulaman')).toBeInTheDocument()
    expect(within(trakt).getByLabelText('Trakt Client ID')).toHaveAttribute(
      'placeholder',
      'Kayıtlı: trak****1234',
    )
  })

  it('falls back to a blank row, keeping the server flag, when the status cannot be re-read', async () => {
    let failRead = false
    onRoute('get', '/user/integrations', () => {
      if (failRead) throw new Error('boom')
      return {
        data: {
          integrations: [
            connected('trakt', makeSync(), { credential_source: 'server' }),
            makeStatus('simkl'),
            makeStatus('mdblist'),
          ],
        },
      }
    })
    onRoute('delete', '/user/integrations/trakt', () => {
      failRead = true
      return { data: { ok: true } }
    })
    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Bağlantıyı kaldır' }))
    await userEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Bağlantıyı kaldır' }),
    )

    expect(await within(trakt).findByText('Bağlantı kaldırıldı.')).toBeInTheDocument()
    // Not "no app": the shared app is still there, so Bağla stays usable.
    expect(within(trakt).getByRole('button', { name: 'Bağla' })).toBeEnabled()
  })

  it('sends only the secret when a viewer with their own app changes just that', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        ownApp('trakt', { server_credentials: true }),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    replyWith('put', '/user/integrations/trakt', {
      integration: ownApp('trakt', { server_credentials: true, has_api_secret: true }),
    })
    renderSettings()
    const trakt = await screen.findByTestId('integration-card-trakt')
    await userEvent.type(screen.getByLabelText('Trakt Client Secret'), 'rotated')
    await userEvent.click(within(trakt).getByRole('button', { name: 'Kaydet' }))
    await waitFor(() =>
      expect(callsTo('/user/integrations/trakt').filter((c) => c.method === 'put')[0]?.body).toEqual({
        api_secret: 'rotated',
      }),
    )
  })

  it('goes back to the shared app, after a confirmation while connected', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        connected('simkl', makeSync(), {
          credential_source: 'user',
          api_key_masked: 'simk****1',
          server_credentials: true,
        }),
        makeStatus('trakt'),
        makeStatus('mdblist'),
      ],
    })
    // The answer is the full object, tokens cleared.
    replyWith('delete', '/user/integrations/simkl/credentials', {
      integration: makeStatus('simkl', { configured: true, connected: false, server_credentials: true }),
    })
    renderSettings()
    const simkl = await screen.findByTestId('integration-card-simkl')
    await userEvent.click(within(simkl).getByRole('button', { name: 'Ortak uygulamaya dön' }))
    const dialog = await screen.findByRole('dialog', { name: 'Ortak uygulamaya dönülsün mü?' })
    expect(callsTo('/user/integrations/simkl/credentials')).toHaveLength(0)

    await userEvent.click(within(dialog).getByRole('button', { name: 'Evet, dön' }))
    await waitFor(() => expect(callsTo('/user/integrations/simkl/credentials')).toHaveLength(1))
    expect(await within(simkl).findByText(/Ortak uygulamaya dönüldü\. Bağlantı kesildi/)).toBeInTheDocument()
    expect(within(simkl).queryByText('Kendi uygulaman')).toBeNull()
    expect(within(simkl).getByRole('button', { name: 'Kendi uygulamanı kullan' })).toHaveAttribute(
      'aria-expanded',
      'false',
    )
    expect(within(simkl).queryByRole('button', { name: 'Ortak uygulamaya dön' })).toBeNull()
  })

  it('keeps the server flag and sync state when a save answers with the plain status', async () => {
    const stored = connected('simkl', makeSync({ pending_outbox: 4 }), { credential_source: 'server' })
    replyWith('get', '/user/integrations', {
      integrations: [makeStatus('trakt'), stored, makeStatus('mdblist')],
    })
    // An older PUT answer lacks `server_credentials`, `credential_source` and `sync`.
    const plain: Partial<IntegrationStatus> = { ...stored }
    delete plain.server_credentials
    delete plain.credential_source
    delete plain.sync
    replyWith('put', '/user/integrations/simkl', { integration: { ...plain, enabled: false } })

    renderSettings()
    await screen.findByText('@demo-user')
    await userEvent.click(screen.getByRole('switch', { name: 'SIMKL etkin' }))

    await waitFor(() => expect(screen.getByRole('switch', { name: 'SIMKL etkin' })).not.toBeChecked())
    const simkl = screen.getByTestId('integration-card-simkl')
    expect(simkl).toHaveTextContent('Bekleyen 4 işlem')
    // Still the shared app: not "no app", and the section stays folded.
    expect(within(simkl).queryByText(/yöneticiden ortak uygulamayı/)).toBeNull()
    expect(within(simkl).getByRole('button', { name: 'Kendi uygulamanı kullan' })).toHaveAttribute(
      'aria-expanded',
      'false',
    )
  })

  it('shows the backend’s own text when connecting fails', async () => {
    replyWith('get', '/user/integrations', {
      integrations: [
        makeStatus('trakt', { server_credentials: true }),
        makeStatus('simkl'),
        makeStatus('mdblist'),
      ],
    })
    onRoute('post', '/user/integrations/trakt/oauth/start', () => {
      throw Object.assign(new Error('418'), {
        response: { status: 418, data: { error: 'Trakt bu uygulamayı yalnızca Üyeler için açık tutuyor.' } },
      })
    })
    renderSettings()
    await screen.findByText('Trakt')
    await openSetup('trakt')
    await userEvent.click(screen.getByRole('button', { name: 'Trakt ile bağlan' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Trakt bu uygulamayı yalnızca Üyeler için açık tutuyor.',
    )
  })
})
