import type { Manifest, ManifestCatalog } from '../../api/admin'
import { lower, useT } from '../../i18n'
import { cn } from '../../lib/utils'
import { Switch } from '../settings/Switch'

const KNOWN_TYPES = {
  movie: { heading: 'admin.mediaType.movie', list: 'admin.catalogs.movieList' },
  serie: { heading: 'admin.mediaType.series', list: 'admin.catalogs.seriesList' },
  anime: { heading: 'admin.mediaType.anime', list: 'admin.catalogs.animeList' },
} as const
const TYPE_ORDER = ['movie', 'serie', 'anime']

function groupByType(catalogs: ManifestCatalog[]): [string, ManifestCatalog[]][] {
  const groups = new Map<string, ManifestCatalog[]>()
  for (const catalog of catalogs) {
    groups.set(catalog.type, [...(groups.get(catalog.type) ?? []), catalog])
  }
  const rank = (type: string) => (TYPE_ORDER.includes(type) ? TYPE_ORDER.indexOf(type) : TYPE_ORDER.length)
  return [...groups].sort(([a], [b]) => rank(a) - rank(b))
}

interface ManifestCatalogsProps {
  manifest: Manifest
  busy: boolean
  onToggle: (enabled: boolean) => void
}

export function ManifestCatalogs({ manifest, busy, onToggle }: ManifestCatalogsProps) {
  const name = manifest.label || manifest.url
  const t = useT()
  const known = (type: string) => (Object.prototype.hasOwnProperty.call(KNOWN_TYPES, type) ? KNOWN_TYPES[type as keyof typeof KNOWN_TYPES] : null)
  const headingOf = (type: string) => {
    const entry = known(type)
    return entry ? t(entry.heading) : type
  }
  const listLabelOf = (type: string) => {
    const entry = known(type)
    return entry ? t(entry.list, { name }) : t('admin.catalogs.otherList', { name, type: lower(type) })
  }
  return (
    <section aria-label={t('admin.catalogs.sectionLabel', { name })}>
      <div className="flex flex-wrap items-center justify-between gap-x-8 gap-y-2">
        <h4 className="font-display text-2xl font-bold">{t('admin.catalogs.title')}</h4>
        <div className="flex items-center gap-2 text-sm text-muted-foreground">
          <span aria-hidden="true">{t('admin.catalogs.showOnHome')}</span>
          <Switch
            label={t('admin.catalogs.homeSwitch', { name })}
            checked={manifest.catalogs.some((c) => c.enabled)}
            disabled={busy}
            onCheckedChange={onToggle}
          />
        </div>
      </div>

      <div className="mt-3 space-y-8">
        {groupByType(manifest.catalogs).map(([type, catalogs]) => (
          <div key={type}>
            <h5 className="border-t border-border/50 pt-3 text-sm font-semibold text-muted-foreground">
              {headingOf(type)} ({catalogs.length})
            </h5>
            <ul
              aria-label={listLabelOf(type)}
              className="mt-2 gap-x-12 sm:columns-2 xl:columns-3"
            >
              {catalogs.map((catalog) => (
                <li
                  key={`${catalog.id}:${catalog.type}`}
                  className="flex break-inside-avoid items-baseline justify-between gap-4 py-1"
                >
                  <span className={cn('min-w-0 break-words', !catalog.enabled && 'text-muted-foreground')}>
                    {catalog.name || catalog.id}
                  </span>
                  {/* The owner is the only thing that distinguishes "this
                      catalogue returns nothing" from "the bundle that owns
                      it never loaded" — two operator problems with the same
                      symptom in a shelf that renders empty. */}
                  <span className="max-w-[45%] shrink-0 truncate text-sm text-muted-foreground">
                    {catalog.owner || catalog.via}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>
    </section>
  )
}
