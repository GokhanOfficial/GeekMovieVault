import { Fragment, useId, useState } from 'react'
import { ChevronDown, Loader2 } from 'lucide-react'
import type { Manifest, ManifestProvider } from '../../api/admin'
import { cn, formatDateTime, formatRelative } from '../../lib/utils'
import { Switch } from '../settings/Switch'
import { Button } from '../ui/button'
import { hostOf } from './format'
import { ManifestCatalogs } from './ManifestCatalogs'
import { ManifestProviders } from './ManifestProviders'
import { serverText, t, upper, useT } from '../../i18n'

export interface ManifestSectionProps {
  manifest: Manifest
  busy: boolean
  syncing: boolean
  approving: boolean
  busyProviderKey: string | null
  onToggle: (enabled: boolean) => void
  onToggleAutoApprove: (enabled: boolean) => void
  onToggleCatalogs: (enabled: boolean) => void
  onToggleProvider: (provider: ManifestProvider, enabled: boolean) => void
  onSync: () => void
  onApprove: () => void
  onDelete: () => void
}

/** What the manifest offers, with a count where there is one to give. */
function offersOf(manifest: Manifest): string[] {
  const offers: string[] = []
  if (manifest.has_scrapers || manifest.providers.length > 0)
    offers.push(t('admin.manifests.providerCount', { count: manifest.providers.length }))
  if (manifest.has_catalogs || manifest.catalogs.length > 0)
    offers.push(t('admin.manifests.catalogCount', { count: manifest.catalogs.length }))
  if (manifest.has_http_streams) offers.push(t('admin.manifest.offersStreams'))
  if (manifest.has_subtitles) offers.push(t('admin.manifest.offersSubtitles'))
  const [first, ...rest] = offers
  return first ? [upper(first.charAt(0)) + first.slice(1), ...rest] : []
}

export function ManifestSection(props: ManifestSectionProps) {
  const { manifest, busy } = props
  const [open, setOpen] = useState(false)
  const panelId = useId()
  const name = manifest.label || hostOf(manifest.url)
  useT()
  const refused = manifest.providers.filter((p) => Boolean(p.load_error)).length
  const failing = manifest.consecutive_failures > 0 || Boolean(manifest.last_error)

  return (
    <li className="border-t border-border/70">
      <article aria-label={name}>
        <div className="relative grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-4 py-6 md:items-center">
          <div
            className={cn(
              'grid min-w-0 gap-x-6 gap-y-3 lg:gap-x-10 md:grid-cols-[minmax(13rem,1.25fr)_minmax(0,1fr)_minmax(0,1fr)] md:items-center',
            )}
          >
            <div className="min-w-0">
              <h3>
                {/* Stretched over the row, so the whole row opens it; the switch sits above. */}
                <button
                  type="button"
                  aria-expanded={open}
                  aria-controls={panelId}
                  onClick={() => setOpen(!open)}
                  className="group flex max-w-full items-center gap-2.5 rounded-md text-left after:absolute after:inset-0 after:content-['']"
                >
                  <span
                    className={cn(
                      'min-w-0 break-words font-display text-[2rem] font-bold leading-none group-hover:text-primary',
                      !manifest.enabled && 'text-muted-foreground',
                    )}
                  >
                    {name}
                  </span>
                  <ChevronDown
                    className={cn(
                      'h-5 w-5 shrink-0 text-muted-foreground transition-transform',
                      open && 'rotate-180',
                    )}
                    aria-hidden="true"
                  />
                </button>
              </h3>
              <p className="mt-1.5 truncate text-sm text-muted-foreground" title={manifest.url}>
                {hostOf(manifest.url)}
              </p>
            </div>

            <p className="text-base">
              {offersOf(manifest).map((offer, index) => (
                <Fragment key={offer}>
                  {index > 0 && ', '}
                  <span className="whitespace-nowrap">{offer}</span>
                </Fragment>
              ))}
              {offersOf(manifest).length === 0 && (
                <span className="text-muted-foreground">{t('admin.manifest.offersNothing')}</span>
              )}
            </p>

            <div className="text-sm">
              <p className="flex items-center gap-2">
                <span
                  aria-hidden="true"
                  className={cn(
                    'h-2.5 w-2.5 shrink-0 rounded-full',
                    failing
                      ? 'bg-destructive'
                      : refused > 0
                        ? 'bg-primary'
                        : manifest.last_checked_at
                          ? 'bg-positive'
                          : 'shadow-[inset_0_0_0_2px_hsl(var(--muted-foreground))]',
                  )}
                />
                <span title={formatDateTime(manifest.last_checked_at, t('admin.manifest.notCheckedTitle'))}>
                  {manifest.last_checked_at
                    ? t('admin.manifest.checked', { time: formatRelative(manifest.last_checked_at) })
                    : t('admin.manifest.notChecked')}
                </span>
              </p>
              {manifest.consecutive_failures > 0 && (
                <p className="font-semibold text-destructive">
                  {t('admin.manifest.consecutiveFailures', { count: manifest.consecutive_failures })}
                </p>
              )}
              {refused > 0 && <p className="text-primary">{t('admin.manifest.refused', { count: refused })}</p>}
            </div>
          </div>

          <Switch
            className="relative z-10"
            label={t('admin.manifest.enabledSwitch', { name })}
            checked={manifest.enabled}
            disabled={busy}
            onCheckedChange={props.onToggle}
          />
        </div>

        {manifest.last_error && (
          <p className="-mt-2 max-w-[90ch] break-words pb-6 text-sm text-destructive" role="note">
            {serverText(manifest.last_error, manifest.last_error_code)}
          </p>
        )}

        <div id={panelId} hidden={!open}>
          {open && <Detail {...props} refused={refused} name={name} />}
        </div>
      </article>
    </li>
  )
}

function Detail(props: ManifestSectionProps & { refused: number; name: string }) {
  const { manifest, busy, name } = props
  const [copied, setCopied] = useState(false)
  useT()

  const copyUrl = async () => {
    try {
      await navigator.clipboard?.writeText(manifest.url)
      setCopied(true)
    } catch (err) {
      console.error('Manifest adresi kopyalanamadı', err)
    }
  }

  return (
    <div className="space-y-12 pb-14 pt-2">
      <div className="grid gap-x-16 gap-y-8 lg:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)]">
        <div className="space-y-5">
          <div>
            <p className="text-sm text-muted-foreground">{t('admin.manifest.address')}</p>
            <p className="mt-0.5 break-all text-sm">{manifest.url}</p>
            <Button variant="link" size="sm" className="-ml-3.5 min-h-11" onClick={() => void copyUrl()}>
              {copied ? t('admin.manifest.addressCopied') : t('admin.manifest.copyAddress')}
            </Button>
          </div>
          <dl className="flex flex-wrap gap-x-10 gap-y-4 text-sm">
            <Moment term={t('admin.manifest.lastCheck')} value={manifest.last_checked_at} />
            <Moment term={t('admin.manifest.lastSuccessfulCheck')} value={manifest.last_ok_at} />
            {manifest.next_check_at && <Moment term={t('admin.manifest.nextCheck')} value={manifest.next_check_at} />}
          </dl>
        </div>

        <div className="space-y-6">
          <div className="flex items-start justify-between gap-6">
            <div>
              <p className="font-semibold">{t('admin.manifest.autoUpdate')}</p>
              <p className="max-w-[46ch] text-sm text-muted-foreground">
                {t('admin.manifest.autoUpdateDescription')}
              </p>
            </div>
            <Switch
              label={t('admin.manifest.autoUpdateSwitch', { name })}
              checked={Boolean(manifest.auto_approve_hashes)}
              disabled={busy}
              onCheckedChange={props.onToggleAutoApprove}
            />
          </div>
          <div className="flex flex-wrap gap-x-1 gap-y-2">
            {props.refused > 0 && (
              <Button disabled={busy} onClick={props.onApprove} className="mr-1">
                {props.approving && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                {props.approving ? t('admin.manifest.approvingHashes') : t('admin.manifest.approveHashes')}
              </Button>
            )}
            <Button variant="secondary" disabled={busy} onClick={props.onSync} className="mr-1">
              {props.syncing && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
              {t('admin.manifest.syncNow')}
            </Button>
            <Button
              variant="ghost"
              className="text-muted-foreground hover:text-destructive"
              disabled={busy}
              onClick={props.onDelete}
            >
              {t('admin.manifest.delete')}
            </Button>
          </div>
        </div>
      </div>

      {manifest.providers.length > 0 && (
        <ManifestProviders
          manifest={manifest}
          isBusy={(provider) => busy || props.busyProviderKey === `${manifest.id}:${provider.id}`}
          onToggle={props.onToggleProvider}
        />
      )}

      {manifest.catalogs.length > 0 && (
        <ManifestCatalogs manifest={manifest} busy={busy} onToggle={props.onToggleCatalogs} />
      )}
    </div>
  )
}

function Moment({ term, value }: { term: string; value: string | null }) {
  const t = useT()
  return (
    <div>
      <dt className="text-muted-foreground">{term}</dt>
      <dd className="mt-0.5">
        {value ? (
          <>
            {formatRelative(value)}
            <span className="block text-muted-foreground">{formatDateTime(value)}</span>
          </>
        ) : (
          t('admin.manifest.never')
        )}
      </dd>
    </div>
  )
}
