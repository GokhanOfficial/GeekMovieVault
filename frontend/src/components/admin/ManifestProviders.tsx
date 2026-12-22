import { useMemo, useState } from 'react'
import type { Manifest, ManifestProvider } from '../../api/admin'
import { cn } from '../../lib/utils'
import { Switch } from '../settings/Switch'
import { Button } from '../ui/button'
import { Input } from '../ui/input'
import { formatBytes, formatCount } from './format'
import { serverText, t, useT } from '../../i18n'

/**
 * How much of a provider's digest the panel shows inline.
 *
 * Twelve hex characters is what the backend's own `SourceID` uses, so an operator
 * comparing the panel against a log line is comparing the same prefix. The full
 * value is one click away, because the digest is the only handle the supply-chain
 * gate has: the next push sends it as `expected_sha256`, and a bundle whose bytes
 * changed is refused rather than run. Truncating it in the DOM is a layout
 * decision, not a disclosure one.
 */
const DIGEST_PREVIEW_LENGTH = 12

/** Below this a search box is furniture. */
const SEARCHABLE_FROM = 8
const FIRST_PAGE = 24

const CATEGORY_LABEL: Record<string, string> = {
  movie: 'film',
  series: 'dizi',
  serie: 'dizi',
  anime: 'anime',
}

type Filter = 'all' | 'error' | 'off'

function usageOf(provider: ManifestProvider): string {
  const bytes = provider.total_bytes ?? (provider.bytes_streamed ?? 0) + (provider.bytes_downloaded ?? 0)
  const hits = (provider.play_count ?? 0) + (provider.download_count ?? 0)
  const parts: string[] = []
  if (bytes > 0) parts.push(formatBytes(bytes))
  if (hits > 0) parts.push(`${formatCount(hits)} kullanım`)
  return parts.join(', ')
}

function usageDetail(provider: ManifestProvider): string {
  return (
    `İzleme: ${formatBytes(provider.bytes_streamed ?? 0)}, ${formatCount(provider.play_count ?? 0)} oynatma. ` +
    `İndirme: ${formatBytes(provider.bytes_downloaded ?? 0)}, ${formatCount(provider.download_count ?? 0)} adet.`
  )
}

/** The sidecar's own words, except for the one refusal that happens all the time. */
function readableLoadError(error: string, code?: string): string {
  // Servers that predate `load_error_code` only send the sidecar's fixed string.
  const hashChanged = code ? code === 'bundle_hash_changed' : error === 'bundle hash changed'
  return hashChanged ? t('admin.bundleHashChanged') : serverText(error, code)
}

interface ManifestProvidersProps {
  manifest: Manifest
  isBusy: (provider: ManifestProvider) => boolean
  onToggle: (provider: ManifestProvider, enabled: boolean) => void
}

export function ManifestProviders({ manifest, isBusy, onToggle }: ManifestProvidersProps) {
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [showAll, setShowAll] = useState(false)
  const providers = manifest.providers

  const counts = useMemo(
    () => ({
      error: providers.filter((p) => Boolean(p.load_error)).length,
      off: providers.filter((p) => p.enabled === false).length,
    }),
    [providers],
  )

  const matches = useMemo(() => {
    const term = query.trim().toLocaleLowerCase('tr-TR')
    return providers.filter((p) => {
      if (filter === 'error' && !p.load_error) return false
      if (filter === 'off' && p.enabled !== false) return false
      return !term || `${p.name} ${p.id}`.toLocaleLowerCase('tr-TR').includes(term)
    })
  }, [providers, query, filter])

  const visible = showAll ? matches : matches.slice(0, FIRST_PAGE)
  const name = manifest.label || manifest.url
  const filters: { id: Filter; label: string }[] = [
    { id: 'all', label: 'Tümü' },
    { id: 'error', label: `Hatalı (${counts.error})` },
    { id: 'off', label: `Kapalı (${counts.off})` },
  ]

  return (
    <section aria-label={`${name} sağlayıcı listesi`}>
      <div className="flex flex-wrap items-center justify-between gap-x-8 gap-y-3">
        <h4 className="font-display text-2xl font-bold">Sağlayıcılar</h4>
        {providers.length >= SEARCHABLE_FROM && (
          <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
            {filters
              .filter((option) => option.id === 'all' || counts[option.id] > 0)
              .map((option) => (
                <button
                  key={option.id}
                  type="button"
                  className="chip min-h-11"
                  aria-pressed={filter === option.id}
                  onClick={() => setFilter(option.id)}
                >
                  {option.label}
                </button>
              ))}
            <Input
              type="search"
              aria-label={`${name} sağlayıcılarında ara`}
              placeholder="Sağlayıcı ara"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              className="min-w-0 flex-1 basis-40 rounded-full sm:w-56 sm:flex-none"
            />
          </div>
        )}
      </div>

      {matches.length === 0 ? (
        <p className="py-8 text-sm text-muted-foreground">Bu aramaya uyan sağlayıcı yok.</p>
      ) : (
        <ul
          aria-label={`${name} sağlayıcıları`}
          className="mt-3 grid gap-x-12 md:grid-cols-2 2xl:grid-cols-3"
        >
          {visible.map((provider) => (
            <ProviderItem
              key={provider.id}
              provider={provider}
              busy={isBusy(provider)}
              onToggle={(enabled) => onToggle(provider, enabled)}
            />
          ))}
        </ul>
      )}

      {matches.length > FIRST_PAGE && (
        <Button
          variant="secondary"
          className="mt-4"
          aria-expanded={showAll}
          onClick={() => setShowAll(!showAll)}
        >
          {showAll ? 'Daha az göster' : `Kalan ${matches.length - FIRST_PAGE} sağlayıcıyı göster`}
        </Button>
      )}
    </section>
  )
}

function ProviderItem({
  provider,
  busy,
  onToggle,
}: {
  provider: ManifestProvider
  busy: boolean
  onToggle: (enabled: boolean) => void
}) {
  useT()
  const [fullDigest, setFullDigest] = useState(false)
  const enabled = provider.enabled !== false
  const name = provider.name || provider.id
  const usage = usageOf(provider)
  const categories = [...new Set((provider.categories ?? []).map((c) => CATEGORY_LABEL[c] ?? c))].join(', ')

  return (
    <li className="flex items-start gap-3 border-t border-border/50 py-2.5">
      <Switch
        label={`${name} sağlayıcısı etkin`}
        checked={enabled}
        disabled={busy}
        onCheckedChange={onToggle}
      />
      <div className="min-w-0 flex-1 pt-2">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4">
          <p className={cn('min-w-0 break-words font-semibold', !enabled && 'text-muted-foreground')}>
            {name}
          </p>
          {usage && (
            <p className="text-sm text-muted-foreground" title={usageDetail(provider)}>
              {usage}
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-baseline gap-x-3 text-sm text-muted-foreground">
          {categories && <span>{categories}</span>}
          {/* The count alone cannot tell an operator whether the sidecar is running
              what the manifest declares. The digest is the only visible evidence that
              the supply-chain gate has something to compare against on the next push. */}
          {provider.sha256 ? (
            <button
              type="button"
              title={provider.sha256}
              aria-expanded={fullDigest}
              aria-label={`${name} özetinin ${fullDigest ? 'kısasını' : 'tamamını'} göster`}
              onClick={() => setFullDigest(!fullDigest)}
              className="-my-2 break-all py-2 text-left underline decoration-dotted underline-offset-4 hover:text-foreground"
            >
              {fullDigest ? provider.sha256 : provider.sha256.slice(0, DIGEST_PREVIEW_LENGTH)}
            </button>
          ) : (
            <span>henüz özet yok</span>
          )}
        </div>
        {provider.load_error && (
          <p className="break-words text-sm text-destructive" title={provider.load_error}>
            {readableLoadError(provider.load_error, provider.load_error_code)}
          </p>
        )}
      </div>
    </li>
  )
}
