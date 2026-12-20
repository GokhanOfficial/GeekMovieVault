import type { CredentialSource, IntegrationProvider, IntegrationStatus } from '../../api/tracking'

export interface ProviderFormState {
  api_key: string
  api_secret: string
  access_token: string
  enabled: boolean
}

export interface ProviderMeta {
  title: string
  /** What connecting this service does for the viewer. */
  tagline: string
  /** Where the viewer creates the credentials this form asks for. */
  consoleUrl: string
  consoleLabel: string
  oauthButtonLabel?: string
  deviceButtonLabel?: string
  deviceCodeLabel?: string
}

export const PROVIDERS: readonly IntegrationProvider[] = ['trakt', 'simkl', 'mdblist']

export const PROVIDER_META: Record<IntegrationProvider, ProviderMeta> = {
  trakt: {
    title: 'Trakt',
    tagline: 'İzleme ilerlemen, izlediklerin, listelerin ve koleksiyonların iki yönlü eşitlenir.',
    consoleUrl: 'https://trakt.tv/oauth/applications',
    consoleLabel: 'Trakt uygulamalarını aç',
    oauthButtonLabel: 'Trakt ile bağlan',
    deviceButtonLabel: 'Cihaz kodu ile bağlan',
    deviceCodeLabel: 'Trakt cihaz kodu',
  },
  simkl: {
    title: 'SIMKL',
    tagline: 'Film, dizi ve anime geçmişin ile izleyeceklerin eşitlenir.',
    consoleUrl: 'https://simkl.com/settings/developer/',
    consoleLabel: 'SIMKL geliştirici sayfasını aç',
    oauthButtonLabel: 'SIMKL ile bağlan',
    deviceButtonLabel: 'Kodla bağlan',
    deviceCodeLabel: 'SIMKL cihaz kodu',
  },
  mdblist: {
    title: 'MDBList',
    tagline: 'Watchlist’in ve özel listelerin Kütüphane’deki koleksiyonlara aktarılır.',
    consoleUrl: 'https://mdblist.com/preferences/',
    consoleLabel: 'MDBList tercihlerini aç',
  },
}

/** What the console calls its redirect field; it has to match byte for byte. */
export function buildCallbackUri(provider: 'trakt' | 'simkl'): string {
  const origin = typeof window !== 'undefined' && window.location?.origin ? window.location.origin : ''
  return `${origin}/api/auth/callback/${provider}`
}

/**
 * Keeps the stored object for every service whose data did not change, so a
 * poll that finds nothing new re-renders nothing, and one that finds news
 * touches only that service. Returns `prev` itself when nothing differs.
 */
export function shareUnchanged(
  prev: Record<IntegrationProvider, IntegrationStatus>,
  next: Record<IntegrationProvider, IntegrationStatus>,
): Record<IntegrationProvider, IntegrationStatus> {
  let changed = false
  const merged = { ...prev }
  for (const provider of PROVIDERS) {
    if (JSON.stringify(prev[provider]) !== JSON.stringify(next[provider])) {
      merged[provider] = next[provider]
      changed = true
    }
  }
  return changed ? merged : prev
}

/**
 * The same rules the server applies to a viewer's own app: Trakt is a public
 * client (ID is enough), SIMKL needs ID and secret. Null when the form is fine.
 */
export function validateOwnApp(
  provider: 'trakt' | 'simkl',
  form: Pick<ProviderFormState, 'api_key' | 'api_secret'>,
  source?: CredentialSource,
): string | null {
  const id = form.api_key.trim()
  const secret = form.api_secret.trim()
  if (source === 'user') {
    // Already the viewer's own app: a blank field keeps the stored value.
    if (!id && !secret) return 'Değiştirmek istediğin Client ID ya da Client Secret’i gir.'
    if (provider === 'simkl' && id && !secret) return 'Client ID değişince SIMKL için Client Secret de gerekli.'
    return null
  }
  if (!id) return 'Client ID gerekli.'
  if (provider === 'simkl' && !secret) return 'SIMKL için Client Secret de gerekli.'
  return null
}
