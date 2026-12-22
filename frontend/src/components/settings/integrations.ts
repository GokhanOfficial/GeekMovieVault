import { t } from '../../i18n'
import type { CredentialSource, IntegrationProvider, IntegrationStatus } from '../../api/tracking'

export interface ProviderFormState {
  api_key: string
  api_secret: string
  access_token: string
  enabled: boolean
}

export interface ProviderMeta {
  /** The service's own name; the other texts are under `integrations.<provider>`. */
  title: string
  /** Where the viewer creates the credentials this form asks for. */
  consoleUrl: string
}

export const PROVIDERS: readonly IntegrationProvider[] = ['trakt', 'simkl', 'mdblist']

export const PROVIDER_META: Record<IntegrationProvider, ProviderMeta> = {
  trakt: {
    title: 'Trakt',
    consoleUrl: 'https://trakt.tv/oauth/applications',
  },
  simkl: {
    title: 'SIMKL',
    consoleUrl: 'https://simkl.com/settings/developer/',
  },
  mdblist: {
    title: 'MDBList',
    consoleUrl: 'https://mdblist.com/preferences/',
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
    if (!id && !secret) return t('integrations.ownApp.enterChange')
    if (provider === 'simkl' && id && !secret) return t('integrations.ownApp.simklSecretWithId')
    return null
  }
  if (!id) return t('integrations.ownApp.idRequired')
  if (provider === 'simkl' && !secret) return t('integrations.ownApp.simklSecretRequired')
  return null
}
