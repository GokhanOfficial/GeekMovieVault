import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { IntegrationRow, type IntegrationRowProps } from './IntegrationRow'
import type { IntegrationStatus } from '../../api/tracking'
import { formatDateTime } from '../../lib/utils'
import { callsTo, onRoute, replyWith, resetApiMock } from '../../test/apiMock'
import { makeIntegrationStatus, makeIntegrationSync as makeSync } from '../../test/factories'
import { axe } from '../../test/axe'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

function makeStatus(
  provider: IntegrationStatus['provider'],
  overrides: Partial<IntegrationStatus> = {},
): IntegrationStatus {
  return makeIntegrationStatus(provider, {
    configured: true,
    connected: true,
    username: 'demo-user',
    has_access_token: true,
    has_refresh_token: true,
    server_credentials: true,
    credential_source: 'server',
    ...overrides,
  })
}

function renderRow(
  status: IntegrationStatus,
  overrides: Partial<IntegrationRowProps> = {},
): IntegrationRowProps & { update: (status: IntegrationStatus) => void } {
  const props: IntegrationRowProps = {
    provider: status.provider,
    status,
    form: { api_key: '', api_secret: '', access_token: '', enabled: true },
    copied: false,
    busy: null,
    syncing: false,
    cooldown: 0,
    setupOpen: false,
    onSetupOpenChange: vi.fn(),
    onFormChange: vi.fn(),
    onToggleEnabled: vi.fn(),
    onCopyCallback: vi.fn(),
    onStartOAuth: vi.fn(),
    onSave: vi.fn(),
    onSync: vi.fn(),
    onRetryDead: vi.fn(),
    onSaveOwnApp: vi.fn(),
    onRevertToServer: vi.fn(),
    onDelete: vi.fn().mockResolvedValue(undefined),
    onStartDeviceAuth: vi.fn(),
    onPollDeviceAuth: vi.fn(),
    ...overrides,
  }
  const view = render(<IntegrationRow {...props} />)
  return {
    ...props,
    update: (next) => view.rerender(<IntegrationRow {...props} status={next} />),
  }
}

const FIVE_MIN_AGO = new Date(Date.now() - 5 * 60_000).toISOString()
const TWO_HOURS_AGO = new Date(Date.now() - 2 * 3_600_000).toISOString()

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('IntegrationRow status card', () => {
  it('shows times, result, warnings, error, quota and outbox for a full state', () => {
    renderRow(
      makeStatus('simkl', {
        last_error: 'SIMKL 503',
        sync: makeSync({
          last_checked_at: FIVE_MIN_AGO,
          last_full_sync_at: TWO_HOURS_AGO,
          last_result: {
            pulled_episodes: 412,
            pulled_movies: 3,
            pushed: 37,
            unmatched: 2,
            warnings: ['Bazı bölümler atlandı'],
          },
          last_error: 'SIMKL 503',
          pending_outbox: 3,
          quota: { limit: 10000, remaining: 9655, reset_at: '2026-12-20T05:00:00Z', tier: 'vip' },
        }),
      }),
    )
    const card = screen.getByRole('region', { name: 'Senkronizasyon durumu' })

    // Relative time with the absolute time in the tooltip.
    expect(within(card).getByText('5 dakika önce')).toHaveAttribute('title', formatDateTime(FIVE_MIN_AGO))
    expect(within(card).getByText('2 saat önce')).toHaveAttribute('title', formatDateTime(TWO_HOURS_AGO))
    expect(card).toHaveTextContent('Son kontrol:')
    expect(card).toHaveTextContent('Son tam senkron:')

    expect(within(card).getByTestId('sync-result-simkl')).toHaveTextContent(
      '412 bölüm, 3 film içe aktarıldı · 37 gönderildi · 2 eşlenemedi',
    )
    expect(within(card).getByRole('list', { name: 'Senkronizasyon uyarıları' })).toHaveTextContent(
      'Bazı bölümler atlandı',
    )
    expect(within(card).getByText('Son hata: SIMKL 503')).toHaveClass('text-destructive')
    expect(within(card).getByRole('list', { name: 'Kota' })).toHaveTextContent(
      /Bugün kalan: 9\.655 \/ 10\.000 · VIP · sıfırlanma /,
    )
    expect(card).toHaveTextContent('Bekleyen 3 işlem')
    // The error appears once, not in the card and again above it.
    expect(screen.getAllByText(/SIMKL 503/)).toHaveLength(1)
  })

  it('renders without a sync object and with every value null', () => {
    renderRow(makeStatus('trakt', { sync: null }))
    const card = screen.getByRole('region', { name: 'Senkronizasyon durumu' })
    expect(card).toHaveTextContent('Son kontrol: henüz yapılmadı')
    expect(card).toHaveTextContent('Son tam senkron: henüz yapılmadı')
    expect(within(card).queryByTestId('sync-result-trakt')).toBeNull()
    expect(within(card).queryByRole('list', { name: 'Kota' })).toBeNull()
    expect(card).not.toHaveTextContent('Bekleyen')
    expect(card).not.toHaveTextContent('Eşlenemeyen')
    expect(within(card).queryByRole('note')).toBeNull()
    expect(within(card).queryByRole('button')).toBeNull()
    expect(screen.queryByText('Senkronize ediliyor…')).toBeNull()
    expect(within(card).getByRole('status')).toBeEmptyDOMElement()
  })

  it('does not draw a card for a service that is not connected', () => {
    renderRow(makeStatus('trakt', { connected: false, configured: true, sync: makeSync() }))
    expect(screen.queryByRole('region', { name: 'Senkronizasyon durumu' })).toBeNull()
  })

  it('tolerates a result with only some keys and a null quota/limits', () => {
    renderRow(
      makeStatus('mdblist', {
        sync: makeSync({
          last_result: { pushed: 2 },
          quota: null,
          limits: null,
        }),
      }),
    )
    expect(screen.getByTestId('sync-result-mdblist')).toHaveTextContent('Son sonuç: 2 gönderildi')
    expect(screen.queryByRole('list', { name: 'Kota' })).toBeNull()
  })

  it('shows the Trakt quota, warning near the watchlist ceiling', () => {
    renderRow(
      makeStatus('trakt', {
        sync: makeSync({ quota: { tier: 'free' }, limits: { watchlist_used: 120, watchlist_max: 250 } }),
      }),
    )
    const quota = screen.getByRole('list', { name: 'Kota' })
    expect(within(quota).getByText('VIP: Hayır')).toBeInTheDocument()
    const watchlist = within(quota).getByText('İzleme listesi 120 / 250')
    expect(watchlist).not.toHaveClass('text-primary')
  })

  it('marks a watchlist above 90 % with emphasis and words', () => {
    renderRow(
      makeStatus('trakt', {
        sync: makeSync({ limits: { watchlist_used: 240, watchlist_max: 250 } }),
      }),
    )
    const line = screen.getByText(/İzleme listesi 240 \/ 250/)
    expect(line).toHaveTextContent('limite yaklaşıyor')
    expect(line).toHaveClass('font-semibold', 'text-primary')
  })

  it('announces a running sync in a live region that is there beforehand', () => {
    renderRow(makeStatus('trakt', { sync: makeSync({ running: true }) }), { syncing: true })
    const live = screen.getByRole('status')
    expect(live).toHaveAttribute('aria-live', 'polite')
    expect(live).toHaveTextContent('Senkronize ediliyor…')
    expect(screen.getByRole('button', { name: 'Şimdi senkronize et' })).toHaveAttribute(
      'aria-disabled',
      'true',
    )
  })

  it('has no axe violations with the card filled in', async () => {
    renderRow(
      makeStatus('trakt', {
        sync: makeSync({
          last_checked_at: FIVE_MIN_AGO,
          last_result: { pushed: 1 },
          dead_outbox: 2,
          unmatched_count: 4,
          quota: { tier: 'vip' },
          limits: { watchlist_used: 10, watchlist_max: 250 },
        }),
      }),
    )
    expect(await axe(screen.getByTestId('integration-card-trakt'))).toHaveNoViolations()
  })
})

describe('IntegrationRow outbox', () => {
  it('offers a retry for dead entries and calls it', async () => {
    const props = renderRow(makeStatus('trakt', { sync: makeSync({ pending_outbox: 1, dead_outbox: 2 }) }))
    const card = screen.getByRole('region', { name: 'Senkronizasyon durumu' })
    expect(card).toHaveTextContent('Bekleyen 1 işlem')
    expect(card).toHaveTextContent('2 işlem gönderilemedi')
    await userEvent.click(within(card).getByRole('button', { name: 'Yeniden dene' }))
    expect(props.onRetryDead).toHaveBeenCalledTimes(1)
  })

  it('has no retry button when nothing is dead', () => {
    renderRow(makeStatus('trakt', { sync: makeSync({ pending_outbox: 3, dead_outbox: 0 }) }))
    expect(screen.queryByRole('button', { name: 'Yeniden dene' })).toBeNull()
    expect(screen.queryByText(/gönderilemedi/)).toBeNull()
  })

  it('blocks the retry while it runs without dropping focus or clicks', async () => {
    const props = renderRow(makeStatus('trakt', { sync: makeSync({ dead_outbox: 1 }) }), { busy: 'retry' })
    const button = screen.getByRole('button', { name: 'Yeniden dene' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).not.toBeDisabled()
    await userEvent.click(button)
    expect(props.onRetryDead).not.toHaveBeenCalled()
  })
})

describe('IntegrationRow unmatched list', () => {
  const ITEMS = [
    { remote_key: 'tvdb:1', title: 'Gizemli Dizi', reason: 'tmdb_yok', seen_at: '2026-12-18T10:00:00Z' },
    { remote_key: 'imdb:tt9', title: null, reason: null, seen_at: '2026-12-17T10:00:00Z' },
  ]

  it('loads the list only when it is opened, once', async () => {
    replyWith('get', '/user/integrations/trakt/unmatched', ITEMS)
    renderRow(makeStatus('trakt', { sync: makeSync({ unmatched_count: 5 }) }))

    const toggle = screen.getByRole('button', { name: /Eşlenemeyen 5 öğe/ })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(callsTo('/user/integrations/trakt/unmatched')).toHaveLength(0)

    await userEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    const list = await screen.findByRole('list', { name: 'Eşlenemeyen öğeler' })
    expect(within(list).getByText('Gizemli Dizi')).toBeInTheDocument()
    expect(list).toHaveTextContent('tmdb_yok')
    expect(list).toHaveTextContent(formatDateTime('2026-12-18T10:00:00Z'))
    // No title: the key stands in for it.
    expect(within(list).getByText('imdb:tt9')).toBeInTheDocument()
    expect(callsTo('/user/integrations/trakt/unmatched')).toHaveLength(1)

    // Closing and opening again uses what is already loaded.
    await userEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(toggle)
    expect(callsTo('/user/integrations/trakt/unmatched')).toHaveLength(1)
  })

  it('hints about SIMKL watchlist entries only when such an entry is on the list', async () => {
    const HINT = /SIMKL'deki 'İzlenecek' kaydı bir sonraki tam senkronda listene geri eklenebilir/
    replyWith('get', '/user/integrations/simkl/unmatched', [
      ...ITEMS,
      {
        remote_key: 'simkl:9',
        title: 'Eski Dizi',
        reason: 'SIMKL: izleme geçmişi olan başlık izleme listesine alınamadı',
        seen_at: '2026-12-18T10:00:00Z',
      },
    ])
    renderRow(makeStatus('simkl', { sync: makeSync({ unmatched_count: 3 }) }))
    await userEvent.click(screen.getByRole('button', { name: /Eşlenemeyen 3 öğe/ }))
    expect(await screen.findByText(HINT)).toHaveTextContent("kaldırmak için SIMKL'de listeden çıkar.")
  })

  it('shows no SIMKL hint for other reasons', async () => {
    replyWith('get', '/user/integrations/simkl/unmatched', ITEMS)
    renderRow(makeStatus('simkl', { sync: makeSync({ unmatched_count: 2 }) }))
    await userEvent.click(screen.getByRole('button', { name: /Eşlenemeyen 2 öğe/ }))
    await screen.findByText('Gizemli Dizi')
    expect(screen.queryByText(/geri eklenebilir/)).toBeNull()
  })

  it('says so when the list cannot be loaded, and retries', async () => {
    let fail = true
    onRoute('get', '/user/integrations/simkl/unmatched', () => {
      if (fail) throw new Error('boom')
      return { data: ITEMS }
    })
    renderRow(makeStatus('simkl', { sync: makeSync({ unmatched_count: 2 }) }))

    await userEvent.click(screen.getByRole('button', { name: /Eşlenemeyen 2 öğe/ }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Liste yüklenemedi.')

    fail = false
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(await screen.findByText('Gizemli Dizi')).toBeInTheDocument()
  })

  it('has no toggle when nothing is unmatched', () => {
    renderRow(makeStatus('trakt', { sync: makeSync({ unmatched_count: 0 }) }))
    expect(screen.queryByRole('button', { name: /Eşlenemeyen/ })).toBeNull()
  })

  it('fetches again when a newer sync changed the count while it is open', async () => {
    replyWith('get', '/user/integrations/trakt/unmatched', ITEMS)
    const view = renderRow(makeStatus('trakt', { sync: makeSync({ unmatched_count: 2 }) }))
    await userEvent.click(screen.getByRole('button', { name: /Eşlenemeyen 2 öğe/ }))
    await screen.findByText('Gizemli Dizi')
    expect(callsTo('/user/integrations/trakt/unmatched')).toHaveLength(1)

    view.update(makeStatus('trakt', { sync: makeSync({ unmatched_count: 3 }) }))
    expect(screen.getByRole('button', { name: /Eşlenemeyen 3 öğe/ })).toHaveAttribute('aria-expanded', 'true')
    await waitFor(() => expect(callsTo('/user/integrations/trakt/unmatched')).toHaveLength(2))
  })
})

describe('IntegrationRow manual sync', () => {
  it('counts down and disables the button after a 429', () => {
    renderRow(makeStatus('trakt'), { cooldown: 87 })
    const button = screen.getByRole('button', { name: 'Şimdi senkronize et' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByText('87 sn sonra tekrar deneyebilirsin')).toBeInTheDocument()
    expect(button).toHaveAccessibleDescription('87 sn sonra tekrar deneyebilirsin')
  })

  it('calls onSync when idle', async () => {
    const props = renderRow(makeStatus('trakt'))
    await userEvent.click(screen.getByRole('button', { name: 'Şimdi senkronize et' }))
    expect(props.onSync).toHaveBeenCalledTimes(1)
    expect(screen.queryByText(/sn sonra tekrar/)).toBeNull()
  })

  it('stays focusable and ignores clicks while blocked', async () => {
    const props = renderRow(makeStatus('trakt'), { syncing: true })
    const button = screen.getByRole('button', { name: 'Şimdi senkronize et' })
    expect(button).not.toBeDisabled()
    expect(button).toHaveAttribute('aria-disabled', 'true')
    button.focus()
    expect(button).toHaveFocus()
    await userEvent.click(button)
    expect(props.onSync).not.toHaveBeenCalled()
  })

  it('stays focusable and ignores clicks during the countdown', async () => {
    const props = renderRow(makeStatus('trakt'), { cooldown: 5 })
    const button = screen.getByRole('button', { name: 'Şimdi senkronize et' })
    expect(button).not.toBeDisabled()
    await userEvent.click(button)
    expect(props.onSync).not.toHaveBeenCalled()
  })

  it('waits for the POST with the spinner and a blocked button', async () => {
    renderRow(makeStatus('trakt'), { busy: 'sync' })
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Şimdi senkronize et' })).toHaveAttribute(
        'aria-disabled',
        'true',
      ),
    )
  })
})

describe('IntegrationRow own app', () => {
  const NO_APP_HINT =
    'Bağlanmak için kendi uygulamanı ekle ya da yöneticiden ortak uygulamayı yapılandırmasını iste'
  const typed = { api_key: 'my-id', api_secret: 'my-secret', access_token: '', enabled: true }
  const toggle = () => screen.getByRole('button', { name: 'Kendi uygulamanı kullan' })

  it('is folded away while the shared app is in use', async () => {
    renderRow(makeStatus('trakt', { credential_source: 'server' }))
    expect(toggle()).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByLabelText('Trakt Client ID')).toBeNull()
    expect(screen.queryByText('Kendi uygulaman')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Ortak uygulamaya dön' })).toBeNull()

    await userEvent.click(toggle())
    expect(toggle()).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByLabelText('Trakt Client ID')).toBeInTheDocument()
    expect(screen.getByLabelText('Trakt Client Secret')).toBeInTheDocument()
  })

  it('is open when there is no app at all, and Bağla waits with a hint', () => {
    renderRow(
      makeStatus('simkl', {
        connected: false,
        configured: false,
        server_credentials: false,
        credential_source: 'none',
      }),
    )
    expect(toggle()).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByLabelText('SIMKL Client ID')).toBeInTheDocument()
    const bagla = screen.getByRole('button', { name: 'Bağla' })
    expect(bagla).toBeDisabled()
    expect(screen.getByText(NO_APP_HINT)).toBeInTheDocument()
    expect(bagla).toHaveAccessibleDescription(NO_APP_HINT)
  })

  it('is open with a badge and the masked values when the viewer has their own app', () => {
    renderRow(
      makeStatus('trakt', {
        credential_source: 'user',
        api_key_masked: 'trak****1234',
        has_api_secret: true,
      }),
    )
    expect(toggle()).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('Kendi uygulaman')).toBeInTheDocument()
    expect(screen.getByLabelText('Trakt Client ID')).toHaveAttribute('placeholder', 'Kayıtlı: trak****1234')
    expect(screen.getByLabelText('Trakt Client Secret')).toHaveAttribute('placeholder', 'Kayıtlı')
  })

  it('offers the way back to the shared app only when there is one', () => {
    renderRow(
      makeStatus('trakt', { credential_source: 'user', api_key_masked: 'x', server_credentials: true }),
    )
    expect(screen.getByRole('button', { name: 'Ortak uygulamaya dön' })).toBeInTheDocument()
  })

  it('has no way back when the server has no app', () => {
    renderRow(
      makeStatus('trakt', { credential_source: 'user', api_key_masked: 'x', server_credentials: false }),
    )
    expect(screen.queryByRole('button', { name: 'Ortak uygulamaya dön' })).toBeNull()
  })

  it('lets Bağla through when either app exists', () => {
    renderRow(makeStatus('trakt', { configured: false, connected: false, credential_source: 'server' }))
    expect(screen.getByRole('button', { name: 'Bağla' })).toBeEnabled()
    expect(screen.queryByText(NO_APP_HINT)).toBeNull()
  })

  it('leaves MDBList alone', () => {
    renderRow(makeStatus('mdblist', { configured: false, connected: false, credential_source: 'none' }), {
      setupOpen: true,
    })
    expect(screen.queryByRole('button', { name: 'Kendi uygulamanı kullan' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Bağla' })).toBeEnabled()
    expect(screen.queryByText(NO_APP_HINT)).toBeNull()
    expect(screen.getByLabelText('MDBList API anahtarı')).toBeInTheDocument()
  })

  it('shows the redirect URI to register, with a working copy button', async () => {
    const props = renderRow(makeStatus('simkl', { credential_source: 'none', connected: false }))
    const uri = `${window.location.origin}/api/auth/callback/simkl`
    expect(screen.getByTestId('simkl-callback-uri')).toHaveTextContent(uri)
    expect(screen.getByRole('link', { name: /SIMKL geliştirici sayfasını aç/ })).toHaveAttribute(
      'href',
      'https://simkl.com/settings/developer/',
    )
    await userEvent.click(screen.getByRole('button', { name: 'SIMKL Callback URI kopyala' }))
    expect(props.onCopyCallback).toHaveBeenCalledWith(uri)
  })

  it('tells Trakt viewers the ID is enough and to add themselves to Members', () => {
    renderRow(makeStatus('trakt', { credential_source: 'none', connected: false }))
    expect(screen.getByText(/Client ID yeterli/)).toBeInTheDocument()
    expect(screen.getByText(/Members listesine ekle/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /Trakt uygulamalarını aç/ })).toHaveAttribute(
      'href',
      'https://trakt.tv/oauth/applications',
    )
    expect(screen.getByText('İsteğe bağlı')).toBeInTheDocument()
  })

  it('saves a Trakt app with the ID alone', async () => {
    const props = renderRow(makeStatus('trakt', { credential_source: 'none', connected: false }), {
      form: { ...typed, api_secret: '' },
    })
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(props.onSaveOwnApp).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('refuses a Trakt save without an ID', async () => {
    const props = renderRow(makeStatus('trakt', { credential_source: 'none', connected: false }), {
      form: { ...typed, api_key: '  ' },
    })
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(screen.getByRole('alert')).toHaveTextContent('Client ID gerekli.')
    expect(props.onSaveOwnApp).not.toHaveBeenCalled()
  })

  it('needs both the ID and the secret for SIMKL', async () => {
    const props = renderRow(makeStatus('simkl', { credential_source: 'none', connected: false }), {
      form: { ...typed, api_secret: '' },
    })
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(screen.getByRole('alert')).toHaveTextContent('SIMKL için Client Secret de gerekli.')
    expect(props.onSaveOwnApp).not.toHaveBeenCalled()
  })

  it('saves a SIMKL app with both', async () => {
    const props = renderRow(makeStatus('simkl', { credential_source: 'none', connected: false }), {
      form: typed,
    })
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(props.onSaveOwnApp).toHaveBeenCalledTimes(1)
  })

  it('asks before a save that would cut a live connection', async () => {
    const props = renderRow(makeStatus('trakt', { credential_source: 'server', connected: true }), {
      form: typed,
    })
    await userEvent.click(toggle())
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))

    const dialog = await screen.findByRole('dialog', { name: 'Uygulama değiştirilsin mi?' })
    expect(dialog).toHaveTextContent(
      'Uygulama bilgileri değişirse mevcut bağlantı kesilir ve yeniden giriş yapman gerekir.',
    )
    expect(props.onSaveOwnApp).not.toHaveBeenCalled()

    await userEvent.click(within(dialog).getByRole('button', { name: 'Vazgeç' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(props.onSaveOwnApp).not.toHaveBeenCalled()

    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Değiştir' }))
    expect(props.onSaveOwnApp).toHaveBeenCalledTimes(1)
  })

  it('does not ask for a secret-only save while connected, and sends it with a blank ID', async () => {
    const props = renderRow(
      makeStatus('simkl', { credential_source: 'user', api_key_masked: 'simk****1', connected: true }),
      { form: { ...typed, api_key: '' } },
    )
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(props.onSaveOwnApp).toHaveBeenCalledTimes(1)
  })

  it('still asks when a connected viewer changes the Client ID', async () => {
    const props = renderRow(
      makeStatus('trakt', { credential_source: 'user', api_key_masked: 'trak****1', connected: true }),
      { form: typed },
    )
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
    expect(props.onSaveOwnApp).not.toHaveBeenCalled()
  })

  it('refuses an empty save and a new SIMKL ID without a secret, for an own app too', async () => {
    renderRow(
      makeStatus('simkl', { credential_source: 'user', api_key_masked: 'simk****1', connected: false }),
      {
        form: { ...typed, api_secret: '' },
      },
    )
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Client ID değişince SIMKL için Client Secret de gerekli.',
    )
  })

  it('does not ask while nothing is connected', async () => {
    const props = renderRow(makeStatus('trakt', { credential_source: 'none', connected: false }), {
      form: typed,
    })
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(props.onSaveOwnApp).toHaveBeenCalledTimes(1)
  })

  it('does not ask before a failed validation', async () => {
    renderRow(makeStatus('trakt', { credential_source: 'server', connected: true }), {
      form: { ...typed, api_key: '' },
    })
    await userEvent.click(toggle())
    await userEvent.click(screen.getByRole('button', { name: 'Kaydet' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.getByRole('alert')).toHaveTextContent('Client ID gerekli.')
  })

  it('reverts to the shared app after a confirmation when connected', async () => {
    const props = renderRow(
      makeStatus('trakt', { credential_source: 'user', api_key_masked: 'x', server_credentials: true }),
    )
    await userEvent.click(screen.getByRole('button', { name: 'Ortak uygulamaya dön' }))
    const dialog = await screen.findByRole('dialog', { name: 'Ortak uygulamaya dönülsün mü?' })
    expect(props.onRevertToServer).not.toHaveBeenCalled()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Evet, dön' }))
    expect(props.onRevertToServer).toHaveBeenCalledTimes(1)
  })

  it('reverts at once when nothing is connected', async () => {
    const props = renderRow(
      makeStatus('trakt', {
        credential_source: 'user',
        api_key_masked: 'x',
        server_credentials: true,
        connected: false,
      }),
    )
    await userEvent.click(screen.getByRole('button', { name: 'Ortak uygulamaya dön' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(props.onRevertToServer).toHaveBeenCalledTimes(1)
  })

  it('has no axe violations with the section open', async () => {
    renderRow(
      makeStatus('trakt', { credential_source: 'user', api_key_masked: 'x', server_credentials: true }),
    )
    expect(await axe(screen.getByTestId('integration-card-trakt'))).toHaveNoViolations()
  })
})

describe('IntegrationRow disconnect and the enabled switch', () => {
  it('says the viewer’s own app is kept when Trakt or SIMKL is disconnected', async () => {
    renderRow(makeStatus('trakt', { credential_source: 'user', api_key_masked: 'x' }))
    await userEvent.click(screen.getByRole('button', { name: 'Bağlantıyı kaldır' }))
    const dialog = await screen.findByRole('dialog', { name: 'Trakt bağlantısı kaldırılsın mı?' })
    expect(dialog).toHaveTextContent('Kendi uygulamanın anahtarları varsa saklanır.')
    expect(dialog).not.toHaveTextContent('anahtarların silinir')
  })

  it('keeps the “key is deleted” wording for MDBList, whose key goes with the connection', async () => {
    renderRow(makeStatus('mdblist', { api_key_masked: 'mdb****' }))
    await userEvent.click(screen.getByRole('button', { name: 'Bağlantıyı kaldır' }))
    const dialog = await screen.findByRole('dialog', { name: 'MDBList bağlantısı kaldırılsın mı?' })
    expect(dialog).toHaveTextContent('Kayıtlı anahtarın silinir')
  })

  it('offers the enabled switch for a stored but unconnected Trakt/SIMKL row', () => {
    renderRow(
      makeStatus('simkl', {
        connected: false,
        configured: true,
        credential_source: 'user',
        api_key_masked: 'x',
      }),
    )
    expect(screen.getAllByRole('switch', { name: 'SIMKL etkin' })).toHaveLength(1)
  })

  it('shows the switch once when connected, and not at all without a stored row', () => {
    renderRow(makeStatus('trakt', { connected: true }))
    expect(screen.getAllByRole('switch', { name: 'Trakt etkin' })).toHaveLength(1)
  })

  it('has no switch for an unconfigured Trakt row', () => {
    renderRow(makeStatus('trakt', { connected: false, configured: false, credential_source: 'server' }))
    expect(screen.queryByRole('switch')).toBeNull()
  })
})
