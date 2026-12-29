import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import ManifestsPage from './ManifestsPage'
import type { Manifest } from '../../api/admin'
import { axe } from '../../test/axe'
import { callsTo, deferredResponse, onRoute, replyWith, resetApiMock } from '../../test/apiMock'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const MANIFESTS_URL = '/admin/manifests'

function manifest(overrides: Partial<Manifest> = {}): Manifest {
  return {
    id: '1',
    url: 'https://addon.example/manifest.json',
    label: 'Addon One',
    enabled: true,
    auto_approve_hashes: false,
    sort_order: 10,
    has_catalogs: true,
    has_scrapers: false,
    has_http_streams: false,
    consecutive_failures: 0,
    last_checked_at: null,
    last_ok_at: null,
    next_check_at: null,
    last_error: '',
    providers: [],
    catalogs: [],
    ...overrides,
  }
}

function listAnswers(...pages: unknown[]) {
  let index = 0
  onRoute('get', MANIFESTS_URL, () => {
    const page = pages[Math.min(index, pages.length - 1)]
    index += 1
    return { data: page }
  })
}

/** Providers, catalogues and the manifest's own actions live behind its name. */
async function expand(name: string) {
  await userEvent.click(await screen.findByRole('button', { name, expanded: false }))
}

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('ManifestsPage rendering', () => {
  it('TestManifestsPageRendersRowsFromTheList', async () => {
    listAnswers([
      manifest({
        providers: [
          {
            id: 'provider-a',
            name: 'Provider A',
            filename: 'providers/provider-a.js',
            categories: ['movie'],
            formats: ['hls'],
            loaded: true,
            load_error: '',
            sha256: 'e9ab1234cdef5678901234567890abcdef0123456789abcdef0123456789abcd',
            size_bytes: 4096,
          },
          {
            id: 'provider-b',
            name: 'Provider B',
            filename: 'providers/provider-b.js',
            categories: ['series'],
            formats: [],
            loaded: false,
            load_error: '',
            sha256: '',
            size_bytes: 0,
          },
        ],
        catalogs: [{ id: 'top', type: 'movie', name: 'Top', via: 'http', enabled: true, owner: '' }],
      }),
      manifest({
        id: '3',
        url: 'https://addon-b.example/manifest.json',
        label: 'Addon Two',
        enabled: false,
        consecutive_failures: 2,
        last_error: 'manifests: fetch https://addon-b.example/manifest.json: HTTP 403',
        last_checked_at: '2026-10-27 10:00:00',
        next_check_at: '2026-10-28 10:00:00',
      }),
    ])

    render(<ManifestsPage />)

    // Only the host is on the row (a manifest URL can carry a whole config token);
    // the title carries the full address, and the open section prints it.
    const host = await screen.findByText('addon.example')
    expect(host).toHaveAttribute('title', 'https://addon.example/manifest.json')

    const row = host.closest('article')
    if (!row) throw new Error('the host is not inside a manifest section')
    expect(within(row).getByRole('heading', { name: 'Addon One' })).toBeInTheDocument()
    // Provider and catalog counts are read from the arrays the API returns.
    expect(within(row).getByText('2 sağlayıcı')).toBeInTheDocument()
    expect(within(row).getByText('1 katalog')).toBeInTheDocument()

    // The off manifest shows its failure count and its stored last_error.
    expect(screen.getByText('2 ardışık hata')).toBeInTheDocument()
    expect(screen.getByText(/HTTP 403/)).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Addon Two etkin' })).not.toBeChecked()
    expect(screen.getByRole('switch', { name: 'Addon One etkin' })).toBeChecked()
    await expand('Addon One')
    expect(screen.getByText('https://addon.example/manifest.json')).toBeInTheDocument()
    expect(screen.getByRole('switch', { name: 'Addon One otomatik güncelle' })).not.toBeChecked()
    expect(screen.queryByTestId('hash-mismatch-banner')).toBeNull()
  })

  it('TestManifestsPageShowsTheDigestTruncatedAndFlagsARefusedBundle', async () => {
    const digest = 'e9ab1234cdef5678901234567890abcdef0123456789abcdef0123456789abcd'
    listAnswers([
      manifest({
        providers: [
          {
            id: 'provider-a',
            name: 'Provider A',
            filename: 'providers/provider-a.js',
            categories: ['movie'],
            formats: ['hls'],
            loaded: true,
            load_error: '',
            sha256: digest,
            size_bytes: 4096,
          },
          {
            id: 'provider-b',
            name: 'Provider B',
            filename: 'providers/provider-b.js',
            categories: ['movie'],
            formats: [],
            loaded: false,
            load_error: 'sha256 değişti: beklenen 1111, gelen 2222',
            sha256: '',
            size_bytes: 0,
          },
        ],
      }),
    ])

    render(<ManifestsPage />)
    await expand('Addon One')

    const short = await screen.findByText('e9ab1234cdef')
    expect(short).toHaveAttribute('title', digest)
    expect(screen.queryByText(digest)).toBeNull()

    // A title is hover-only; the whole digest is one press away.
    await userEvent.click(screen.getByRole('button', { name: 'Provider A özetinin tamamını göster' }))
    expect(screen.getByText(digest)).toBeInTheDocument()

    const refusedRow = screen.getByText('Provider B').closest('li')
    if (!refusedRow) throw new Error('Provider B is not inside a provider row')
    // A refused bundle is exactly the row an operator has to read, so the reason is text.
    expect(within(refusedRow).getByText('sha256 değişti: beklenen 1111, gelen 2222')).toBeInTheDocument()

    const loadedRow = screen.getByText('Provider A').closest('li')
    if (!loadedRow) throw new Error('Provider A is not inside a provider row')
    expect(within(loadedRow).queryByText(/değişti/)).toBeNull()

    // A manifest with a refused bundle offers the one-click hash approval action in both banner and row.
    expect(screen.getByRole('button', { name: /Özetleri onayla ve yükle/ })).toBeInTheDocument()
    const banner = screen.getByTestId('hash-mismatch-banner')
    expect(banner).toHaveTextContent(
      /1 manifestte toplam 1 sağlayıcının paket özeti \(hash\) değiştiği için yüklenemedi/,
    )
    expect(within(banner).getByRole('button', { name: 'Addon One: 1 özeti onayla' })).toBeInTheDocument()
  })

  it('TestManifestsPageShowsSubtitlesBadgeAndApprovesHashesWithSuccessFeedback', async () => {
    listAnswers([
      manifest({
        id: '5',
        label: 'SubPool',
        has_catalogs: false,
        has_subtitles: true,
        providers: [
          {
            id: 'provider-a',
            name: 'Provider A',
            filename: 'providers/provider-a.js',
            categories: ['movie'],
            formats: ['hls'],
            loaded: false,
            load_error: 'bundle hash changed',
            sha256: '111122223333',
            size_bytes: 0,
          },
        ],
      }),
    ])
    replyWith(
      'post',
      `${MANIFESTS_URL}/5/approve-hashes`,
      manifest({
        id: '5',
        label: 'SubPool',
        has_catalogs: false,
        has_subtitles: true,
        providers: [
          {
            id: 'provider-a',
            name: 'Provider A',
            filename: 'providers/provider-a.js',
            categories: ['movie'],
            formats: ['hls'],
            loaded: true,
            load_error: '',
            sha256: '444455556666',
            size_bytes: 2048,
          },
        ],
      }),
    )

    render(<ManifestsPage />)
    expect(await screen.findByText('altyazı')).toBeInTheDocument()
    await expand('SubPool')

    await userEvent.click(screen.getByRole('button', { name: /Özetleri onayla ve yükle/ }))
    await waitFor(() => {
      expect(callsTo(`${MANIFESTS_URL}/5/approve-hashes`)).toHaveLength(1)
    })

    // Shows brief success summary and dismisses hash-mismatch warning banner.
    expect(await screen.findByText('SubPool: 1/1 sağlayıcı yüklendi.')).toBeInTheDocument()
    expect(screen.queryByTestId('hash-mismatch-banner')).toBeNull()
  })

  it('TestManifestsPageBannerQuickApproveAndAutoApproveToggle', async () => {
    listAnswers([
      manifest({
        id: '42',
        url: 'https://bundle.addon.example/main/manifest.json',
        label: 'Bundle Pack',
        auto_approve_hashes: false,
        providers: [
          {
            id: 'p1',
            name: 'P1',
            filename: 'providers/p1.js',
            categories: ['movie'],
            formats: ['hls'],
            loaded: false,
            load_error: 'bundle hash changed',
            sha256: 'aaa',
            size_bytes: 0,
          },
          {
            id: 'p2',
            name: 'P2',
            filename: 'providers/p2.js',
            categories: ['series'],
            formats: ['hls'],
            loaded: false,
            load_error: 'bundle hash changed',
            sha256: 'bbb',
            size_bytes: 0,
          },
        ],
      }),
    ])

    let resolveApprove: ((val: { data: Manifest }) => void) | null = null
    onRoute('post', `${MANIFESTS_URL}/42/approve-hashes`, () => {
      return new Promise((resolve) => {
        resolveApprove = resolve
      }) as unknown as { data: Manifest }
    })

    replyWith(
      'put',
      `${MANIFESTS_URL}/42`,
      manifest({
        id: '42',
        url: 'https://bundle.addon.example/main/manifest.json',
        label: 'Bundle Pack',
        auto_approve_hashes: true,
        providers: [
          {
            id: 'p1',
            name: 'P1',
            filename: 'providers/p1.js',
            categories: ['movie'],
            formats: ['hls'],
            loaded: true,
            load_error: '',
            sha256: 'ccc',
            size_bytes: 1024,
          },
          {
            id: 'p2',
            name: 'P2',
            filename: 'providers/p2.js',
            categories: ['series'],
            formats: ['hls'],
            loaded: true,
            load_error: '',
            sha256: 'ddd',
            size_bytes: 1024,
          },
        ],
      }),
    )

    render(<ManifestsPage />)

    const banner = await screen.findByTestId('hash-mismatch-banner')
    expect(banner).toHaveTextContent(
      /1 manifestte toplam 2 sağlayıcının paket özeti \(hash\) değiştiği için yüklenemedi/,
    )

    const bannerButton = within(banner).getByRole('button', { name: 'Bundle Pack: 2 özeti onayla' })
    await userEvent.click(bannerButton)

    // While waiting for synchronous reload, spinner/loading text is visible.
    expect(await within(banner).findByText('Onaylanıyor ve yükleniyor…')).toBeInTheDocument()

    resolveApprove!({
      data: manifest({
        id: '42',
        url: 'https://bundle.addon.example/main/manifest.json',
        label: 'Bundle Pack',
        auto_approve_hashes: false,
        providers: [
          {
            id: 'p1',
            name: 'P1',
            filename: 'providers/p1.js',
            categories: ['movie'],
            formats: ['hls'],
            loaded: true,
            load_error: '',
            sha256: 'ccc',
            size_bytes: 1024,
          },
          {
            id: 'p2',
            name: 'P2',
            filename: 'providers/p2.js',
            categories: ['series'],
            formats: ['hls'],
            loaded: true,
            load_error: '',
            sha256: 'ddd',
            size_bytes: 1024,
          },
        ],
      }),
    })

    expect(await screen.findByText('Bundle Pack: 2/2 sağlayıcı yüklendi.')).toBeInTheDocument()
    expect(screen.queryByTestId('hash-mismatch-banner')).toBeNull()

    // Toggle "Otomatik güncelle" switch for Bundle Pack.
    await expand('Bundle Pack')
    const autoSwitch = screen.getByRole('switch', { name: 'Bundle Pack otomatik güncelle' })
    expect(autoSwitch).not.toBeChecked()
    await userEvent.click(autoSwitch)

    await waitFor(() => {
      const puts = callsTo(`${MANIFESTS_URL}/42`).filter((c) => c.method === 'put')
      expect(puts).toHaveLength(1)
      expect(puts[0].body).toEqual({
        label: 'Bundle Pack',
        enabled: true,
        sort_order: 10,
        auto_approve_hashes: true,
      })
    })
    expect(screen.getByRole('switch', { name: 'Bundle Pack otomatik güncelle' })).toBeChecked()
  })

  it('TestManifestsPageNamesTheCatalogueOwner', async () => {
    listAnswers([
      manifest({
        has_catalogs: true,
        catalogs: [
          { id: 'top', type: 'movie', name: 'Filmler', via: 'bundle', enabled: true, owner: 'provider-a' },
          { id: 'populer', type: 'movie', name: 'Popüler', via: 'http', enabled: true, owner: '' },
        ],
      }),
    ])

    render(<ManifestsPage />)
    await expand('Addon One')

    const ownerRow = screen.getByText('Filmler').closest('li')
    if (!ownerRow) throw new Error('the catalogue is not inside a list item')
    expect(within(ownerRow).getByText('provider-a')).toBeInTheDocument()

    const httpRow = screen.getByText('Popüler').closest('li')
    if (!httpRow) throw new Error('the http catalogue is not inside a list item')
    expect(within(httpRow).getByText('http')).toBeInTheDocument()
  })

  it('TestManifestsPageShowsTheEmptyStateWhenThereAreNoManifests', async () => {
    listAnswers([])

    render(<ManifestsPage />)

    expect(await screen.findByText(/Henüz manifest eklenmemiş/)).toBeInTheDocument()
    expect(screen.queryByRole('list')).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('TestManifestsPageShowsTheLoadFailureDistinctly', async () => {
    onRoute('get', MANIFESTS_URL, () => {
      throw new Error('boom')
    })

    render(<ManifestsPage />)

    expect(await screen.findByRole('alert')).toHaveTextContent('Manifestler yüklenemedi')
  })

  it('TestManifestsPageKeepsTheAddFormAfterARejectedCreate', async () => {
    listAnswers([])
    onRoute('post', MANIFESTS_URL, () => {
      const rejection = Object.assign(new Error('Request failed with status code 400'), {
        response: {
          status: 400,
          data: { detail: 'Manifest adresi geçersiz: yalnızca https kullanılabilir' },
        },
      })
      throw rejection
    })

    render(<ManifestsPage />)
    await screen.findByText(/Henüz manifest eklenmemiş/)

    await userEvent.type(screen.getByLabelText('Manifest adresi'), 'http://lan.example/manifest.json')
    await userEvent.click(screen.getByRole('button', { name: 'Ekle' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('yalnızca https kullanılabilir')
    expect(screen.getByLabelText('Manifest adresi')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Ekle' })).toBeInTheDocument()
    expect(screen.getByLabelText('Manifest adresi')).toHaveValue('http://lan.example/manifest.json')
  })

  it('TestManifestsPageRendersAnUnusablePayloadAsAnEmptyList', async () => {
    onRoute('get', MANIFESTS_URL, () => ({ data: { detail: 'Veritabanı hatası' } }))

    render(<ManifestsPage />)

    expect(await screen.findByText(/Henüz manifest eklenmemiş/)).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
  })
})

describe('ManifestsPage sync', () => {
  it('TestManifestsPageSyncShowsTheReturnedErrorWithoutBlankingTheList', async () => {
    const failing = manifest({
      consecutive_failures: 1,
      last_error: 'manifests: fetch https://addon.example/manifest.json: HTTP 403',
      providers: [
        {
          id: 'provider-a',
          name: 'Provider A',
          filename: 'providers/provider-a.js',
          categories: ['movie'],
          formats: [],
          loaded: false,
          load_error: '',
          sha256: '',
          size_bytes: 0,
        },
      ],
    })
    listAnswers([manifest()])
    replyWith('post', `${MANIFESTS_URL}/1/sync`, {
      manifest: failing,
      providers: failing.providers,
      catalogs: [],
      error: failing.last_error,
    })

    render(<ManifestsPage />)
    await expand('Addon One')

    await userEvent.click(screen.getByRole('button', { name: /Şimdi eşitle/ }))

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('HTTP 403')

    expect(screen.getByText('Addon One')).toBeInTheDocument()
    expect(screen.getByText('1 ardışık hata')).toBeInTheDocument()
    expect(callsTo(MANIFESTS_URL).filter((call) => call.method === 'get')).toHaveLength(1)
  })

  it('TestManifestsPageSyncReportsAnUnusableBody', async () => {
    listAnswers([manifest()])
    replyWith('post', `${MANIFESTS_URL}/1/sync`, null)

    render(<ManifestsPage />)
    await expand('Addon One')

    await userEvent.click(screen.getByRole('button', { name: /Şimdi eşitle/ }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Sunucudan beklenmeyen bir yanıt geldi')
    expect(screen.getByText('Addon One')).toBeInTheDocument()
  })

  it('TestManifestsPageSyncCallsTheEndpointForTheRightManifest', async () => {
    listAnswers([manifest({ id: '7', label: 'Yedi' })])
    replyWith('post', `${MANIFESTS_URL}/7/sync`, {
      manifest: manifest({ id: '7', label: 'Yedi' }),
      providers: [],
      catalogs: [],
    })

    render(<ManifestsPage />)
    await expand('Yedi')
    await userEvent.click(screen.getByRole('button', { name: /Şimdi eşitle/ }))

    await waitFor(() => {
      expect(callsTo(`${MANIFESTS_URL}/7/sync`)).toHaveLength(1)
    })
    expect(screen.queryByRole('alert')).toBeNull()
  })
})

describe('ManifestsPage create', () => {
  it('TestManifestsPageRefusesAnEmptyURLClientSide', async () => {
    listAnswers([])

    render(<ManifestsPage />)
    await screen.findByText(/Henüz manifest eklenmemiş/)

    const submit = screen.getByRole('button', { name: 'Ekle' })
    expect(submit).toBeDisabled()
    await userEvent.click(submit)

    expect(callsTo(MANIFESTS_URL).filter((call) => call.method === 'post')).toHaveLength(0)
  })

  it('TestManifestsPageCreatesAManifestAndReloadsTheList', async () => {
    listAnswers([], [manifest({ id: '9', label: 'Yeni' })])
    replyWith('post', MANIFESTS_URL, manifest({ id: '9', label: 'Yeni' }))

    render(<ManifestsPage />)
    await screen.findByText(/Henüz manifest eklenmemiş/)

    await userEvent.type(screen.getByLabelText('Manifest adresi'), 'https://new.example/manifest.json')
    await userEvent.type(screen.getByLabelText('Etiket (isteğe bağlı)'), 'Yeni')
    await userEvent.click(screen.getByRole('button', { name: 'Ekle' }))

    expect(await screen.findByText('Yeni')).toBeInTheDocument()
    const posts = callsTo(MANIFESTS_URL).filter((call) => call.method === 'post')
    expect(posts).toHaveLength(1)
    expect(posts[0].body).toEqual({ url: 'https://new.example/manifest.json', label: 'Yeni' })
    expect(screen.getByLabelText('Manifest adresi')).toHaveValue('')
  })
})

describe('ManifestsPage delete', () => {
  it('TestManifestsPageDeleteAsksForConfirmationAndWarnsItIsPermanent', async () => {
    listAnswers([manifest()])

    render(<ManifestsPage />)
    await expand('Addon One')

    await userEvent.click(screen.getByRole('button', { name: 'Sil' }))

    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent('Manifest silinsin mi?')
    expect(dialog).toHaveTextContent(/kalıcı olarak silinecek/)
    expect(callsTo(`${MANIFESTS_URL}/1`)).toHaveLength(0)

    await userEvent.type(screen.getByRole('dialog'), '{Escape}')
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull()
    })
    expect(callsTo(`${MANIFESTS_URL}/1`)).toHaveLength(0)
  })

  it('TestManifestsPageDeleteRemovesTheRowOnConfirm', async () => {
    listAnswers([manifest()], [])
    onRoute('delete', `${MANIFESTS_URL}/1`, () => ({ data: null, status: 204 }))

    render(<ManifestsPage />)
    await expand('Addon One')

    await userEvent.click(screen.getByRole('button', { name: 'Sil' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Kalıcı olarak sil' }))

    expect(await screen.findByText(/Henüz manifest eklenmemiş/)).toBeInTheDocument()
    expect(callsTo(`${MANIFESTS_URL}/1`).filter((call) => call.method === 'delete')).toHaveLength(1)
  })
})

describe('ManifestsPage individual provider toggles', () => {
  it('TestManifestsPageTogglesIndividualProviderAndShowsUsage', async () => {
    const initialProvider = {
      id: 'provider-a',
      name: 'Provider A',
      filename: 'providers/provider-a.js',
      categories: ['movie'],
      formats: ['hls'],
      loaded: true,
      load_error: '',
      sha256: 'e9ab1234cdef5678901234567890abcdef0123456789abcdef0123456789abcd',
      size_bytes: 4096,
      enabled: true,
      bytes_streamed: Math.round(1.4 * 1024 ** 3),
      bytes_downloaded: 0,
      total_bytes: Math.round(1.4 * 1024 ** 3),
      play_count: 4,
      download_count: 1,
    }
    listAnswers([
      manifest({
        id: '1',
        providers: [
          initialProvider,
          {
            id: 'provider-b',
            name: 'Provider B',
            filename: 'providers/provider-b.js',
            categories: ['series'],
            formats: [],
            loaded: false,
            load_error: '',
            sha256: '',
            size_bytes: 0,
            enabled: false,
          },
        ],
      }),
    ])
    replyWith(
      'put',
      `${MANIFESTS_URL}/1/providers/provider-a`,
      manifest({
        id: '1',
        providers: [
          { ...initialProvider, enabled: false },
          {
            id: 'provider-b',
            name: 'Provider B',
            filename: 'providers/provider-b.js',
            categories: ['series'],
            formats: [],
            loaded: false,
            load_error: '',
            sha256: '',
            size_bytes: 0,
            enabled: false,
          },
        ],
      }),
    )

    render(<ManifestsPage />)

    await expand('Addon One')
    const providerASwitch = await screen.findByRole('switch', { name: 'Provider A sağlayıcısı etkin' })
    const providerBSwitch = screen.getByRole('switch', { name: 'Provider B sağlayıcısı etkin' })
    expect(providerASwitch).toBeChecked()
    expect(providerBSwitch).not.toBeChecked()

    expect(screen.getByText('1,4 GB, 5 kullanım')).toBeInTheDocument()

    await userEvent.click(providerASwitch)

    await waitFor(() => {
      const puts = callsTo(`${MANIFESTS_URL}/1/providers/provider-a`).filter((call) => call.method === 'put')
      expect(puts).toHaveLength(1)
      expect(puts[0].body).toEqual({ enabled: false })
    })
    expect(screen.getByRole('switch', { name: 'Provider A sağlayıcısı etkin' })).not.toBeChecked()
  })
})

describe('ManifestsPage provider list', () => {
  const many = Array.from({ length: 30 }, (_, i) => ({
    id: `p${i}`,
    name: i === 3 ? 'İçerik Sağlayıcı' : `Sağlayıcı ${i}`,
    filename: `providers/p${i}.js`,
    categories: ['movie'],
    formats: [],
    loaded: i !== 5,
    load_error: i === 5 ? 'bundle hash changed' : '',
    sha256: '',
    size_bytes: 0,
    enabled: i !== 7,
  }))

  it('TestManifestsPageSearchesAndFiltersProviders', async () => {
    listAnswers([manifest({ providers: many })])
    render(<ManifestsPage />)
    await expand('Addon One')

    const rows = () =>
      within(screen.getByRole('list', { name: 'Addon One sağlayıcıları' })).getAllByRole('listitem')
    expect(rows()).toHaveLength(24)
    await userEvent.click(screen.getByRole('button', { name: 'Kalan 6 sağlayıcıyı göster' }))
    expect(rows()).toHaveLength(30)

    // Turkish casing: a plain toLowerCase turns "İ" into two characters and finds nothing.
    await userEvent.type(screen.getByRole('searchbox', { name: 'Addon One sağlayıcılarında ara' }), 'içerik')
    expect(rows()).toHaveLength(1)
    await userEvent.clear(screen.getByRole('searchbox', { name: 'Addon One sağlayıcılarında ara' }))

    await userEvent.click(screen.getByRole('button', { name: 'Hatalı (1)' }))
    expect(rows()).toHaveLength(1)
    expect(rows()[0]).toHaveTextContent('Paket özeti değişti, yüklenmedi')

    await userEvent.click(screen.getByRole('button', { name: 'Kapalı (1)' }))
    expect(rows()[0]).toHaveTextContent('Sağlayıcı 7')
  })

  it('TestManifestsPageGroupsCataloguesAndTogglesThemTogether', async () => {
    const catalogs = [
      { id: 'a', type: 'serie', name: 'Diziler', via: 'http', enabled: true, owner: '' },
      { id: 'b', type: 'movie', name: 'Filmler', via: 'http', enabled: true, owner: '' },
    ]
    listAnswers([manifest({ catalogs })])
    replyWith(
      'put',
      `${MANIFESTS_URL}/1/catalogs`,
      manifest({ catalogs: catalogs.map((c) => ({ ...c, enabled: false })) }),
    )
    render(<ManifestsPage />)
    await expand('Addon One')

    expect(screen.getAllByRole('heading', { level: 5 }).map((h) => h.textContent)).toEqual([
      'Film (1)',
      'Dizi (1)',
    ])

    await userEvent.click(screen.getByRole('switch', { name: 'Addon One ana sayfa katalogları' }))
    await waitFor(() => {
      expect(callsTo(`${MANIFESTS_URL}/1/catalogs`)[0]?.body).toEqual({ enabled: false })
    })
    expect(screen.getByRole('switch', { name: 'Addon One ana sayfa katalogları' })).not.toBeChecked()
  })

  it('TestManifestsPageHasNoAxeViolations', async () => {
    listAnswers([
      manifest({
        providers: many,
        catalogs: [{ id: 'top', type: 'movie', name: 'Top', via: 'http', enabled: true, owner: '' }],
      }),
    ])
    const { container } = render(<ManifestsPage />)
    await expand('Addon One')

    expect(await axe(container)).toHaveNoViolations()
  })

  it('TestManifestsPageFollowsUpAfterAsyncCreateSoLoadedProvidersAppear', async () => {
    const initial = manifest({ id: '9', label: 'New Addon', last_checked_at: null, providers: [] })
    const synced = manifest({
      id: '9',
      label: 'New Addon',
      last_checked_at: '2026-12-26 12:00:00',
      providers: [
        {
          id: 'p1',
          name: 'Loaded Provider',
          filename: 'p1.js',
          categories: ['movie'],
          formats: ['hls'],
          loaded: true,
          load_error: '',
          sha256: 'abc',
          size_bytes: 128,
        },
      ],
    })
    listAnswers([], [initial], [synced])
    replyWith('post', MANIFESTS_URL, initial)

    render(<ManifestsPage />)
    const urlInput = await screen.findByLabelText('Manifest adresi')
    await userEvent.type(urlInput, 'https://addon.example/manifest.json')
    await userEvent.click(screen.getByRole('button', { name: 'Ekle' }))

    await screen.findByRole('heading', { name: 'New Addon' })
    expect(screen.getByText('henüz kontrol edilmedi')).toBeInTheDocument()

    // Background follow-up refresh picks up the sidecar-loaded provider without a manual reload.
    expect(await screen.findByText('1 sağlayıcı', undefined, { timeout: 5_000 })).toBeInTheDocument()
  })

  it('TestManifestsPageDelayedFocusRefreshDoesNotResurrectDeletedManifest', async () => {
    const first = manifest({ id: '1', label: 'Addon One' })
    const second = manifest({ id: '2', label: 'Addon Two' })
    const staleRefresh = deferredResponse()
    let step = 0
    onRoute('get', MANIFESTS_URL, () => {
      step += 1
      if (step === 1) return { data: [first, second] }
      if (step === 2) return staleRefresh.promise
      return { data: [second] }
    })
    replyWith('delete', `${MANIFESTS_URL}/1`, { ok: true })

    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)

    render(<ManifestsPage />)
    await expand('Addon One')

    // Start a silent focus refresh while the operator deletes Addon One.
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    now += 2_000
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => expect(callsTo(MANIFESTS_URL)).toHaveLength(2))

    await userEvent.click(screen.getByRole('button', { name: 'Sil' }))
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Kalıcı olarak sil' }))
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Addon One' })).toBeNull())

    // The earlier focus refresh lands after the delete completed; Addon One must stay gone.
    await act(async () => {
      staleRefresh.resolve({ data: [first, second] })
      await Promise.resolve()
    })

    expect(screen.queryByRole('heading', { name: 'Addon One' })).toBeNull()
    expect(screen.getByRole('heading', { name: 'Addon Two' })).toBeInTheDocument()
  })
})
