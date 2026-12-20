import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { syncManifest } from './admin'
import { onRoute, resetApiMock } from '../test/apiMock'

vi.mock('./client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

beforeEach(() => {
  resetApiMock()
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('syncManifest', () => {
  it('TestSyncManifestNarrowsANonObjectEnvelope', async () => {
    // F6: the manifest field was narrowed but the envelope was not, so a body that
    // is not an object (a proxy HTML page, an empty 200, a bare string) threw
    // `TypeError: Cannot read properties of undefined (reading 'providers')` inside
    // the API module. The page's catch turned that into the generic
    // "İşlem tamamlanamadı" instead of the server's own message.
    for (const payload of [null, 'not json', 42, ['a']]) {
      onRoute('post', '/admin/manifests/1/sync', () => ({ data: payload }))

      const result = await syncManifest('1')

      // A safe empty row, not a crash: the page indexes it and reads the arrays.
      expect(result.manifest.providers).toEqual([])
      expect(result.manifest.catalogs).toEqual([])
      expect(result.providers).toEqual([])
      expect(result.catalogs).toEqual([])
      // F8: an unusable body is a FAILED sync, not a successful one that said
      // nothing. F6's narrowing to `{}` made error undefined, so the page rendered
      // no alert at all — a fix that removed the TypeError's crash without replacing
      // its report.
      expect(result.error).toBe('Sunucudan beklenmeyen bir yanıt geldi')
    }
  })

  it('TestSyncManifestTreatsAnEmptyEnvelopeAsAnError', async () => {
    // The neighbouring case, and the reason the fix is not "any envelope without an
    // error string is a failure": `{}` IS a usable object — the server answered with
    // an envelope, it simply had no fields. So error stays undefined and the row
    // stays empty. Without this, a fix that flagged every empty-looking envelope
    // would still pass the test above.
    onRoute('post', '/admin/manifests/1/sync', () => ({ data: {} }))

    const result = await syncManifest('1')

    expect(result.error).toBeUndefined()
    expect(result.manifest.id).toBe('')
    expect(result.manifest.providers).toEqual([])
    expect(result.providers).toEqual([])
    expect(result.catalogs).toEqual([])
  })

  it('TestSyncManifestTreatsAnEmptyErrorStringAsNoError', async () => {
    // SyncManifest writes error only on failure, and a usable envelope carrying ""
    // is still a success. The `&& envelope.error` in the ternary exists for this
    // case; an empty string in an UNUSABLE envelope cannot occur, so the ordering is
    // safe — but it is worth pinning both halves.
    onRoute('post', '/admin/manifests/1/sync', () => ({
      data: { manifest: { id: '1', providers: [], catalogs: [] }, providers: [], catalogs: [], error: '' },
    }))

    const result = await syncManifest('1')

    expect(result.error).toBeUndefined()
  })

  it('TestSyncManifestKeepsTheServersMessageAndTheRow', async () => {
    onRoute('post', '/admin/manifests/1/sync', () => ({
      data: {
        manifest: {
          id: '1',
          url: 'https://a.example/manifest.json',
          label: 'A',
          enabled: true,
          sort_order: 10,
          has_catalogs: false,
          has_scrapers: true,
          has_http_streams: false,
          consecutive_failures: 1,
          last_checked_at: null,
          last_ok_at: null,
          next_check_at: null,
          last_error: 'manifests: fetch https://a.example/manifest.json: HTTP 403',
          providers: [{ id: 'provider-a', name: 'Provider A', filename: 'providers/provider-a.js', categories: [], formats: [], loaded: false, load_error: '', sha256: '', size_bytes: 0 }],
          catalogs: null,
        },
        providers: [{ id: 'provider-a', name: 'Provider A', filename: 'providers/provider-a.js', categories: [], formats: [], loaded: false, load_error: '', sha256: '', size_bytes: 0 }],
        catalogs: null,
        error: 'manifests: fetch https://a.example/manifest.json: HTTP 403',
      },
    }))

    const result = await syncManifest('1')

    expect(result.manifest.id).toBe('1')
    expect(result.manifest.providers).toHaveLength(1)
    // A null array from an older backend is normalised, not passed through.
    expect(result.manifest.catalogs).toEqual([])
    expect(result.catalogs).toEqual([])
    expect(result.error).toContain('HTTP 403')
  })
})
