import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { getHome, type AddonCatalogMeta, type AddonShelf, type HomeData } from '../api/media'
import CatalogGrid from '../components/home/CatalogGrid'
import CatalogRail from '../components/home/CatalogRail'
import Hero from '../components/home/Hero'
import { HeroSkeleton, RowsSkeleton } from '../components/home/HomeSkeleton'
import MediaRow from '../components/home/MediaRow'
import { pickHeroes } from '../components/home/heroPicks'
import { buildRows } from '../components/home/homeRows'
import { useAddonCatalog } from '../components/home/useAddonCatalog'
import AddonShelfRow from '../components/media/AddonShelfRow'
import ContinueWatchingRow from '../components/media/ContinueWatchingRow'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useT } from '../i18n'
import { cn } from '../lib/utils'

/**
 * Shared empty arrays, for the same reason as EMPTY in homeRows: a fresh `[]`
 * per render is one edit away from an effect loop, and the instance costs
 * nothing.
 */
const EMPTY_ADDON_SHELVES: AddonShelf[] = []
const EMPTY_ADDON_CATALOGS: AddonCatalogMeta[] = []

export default function HomePage() {
  useDocumentTitle()
  const t = useT()
  const [data, setData] = useState<HomeData | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const controllerRef = useRef<AbortController | null>(null)

  const load = useCallback(() => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    setLoading(true)
    setError(false)
    getHome(controller.signal)
      .then((res) => {
        if (controller.signal.aborted || controllerRef.current !== controller) return
        setData(res.data)
      })
      .catch((err) => {
        if (controller.signal.aborted || controllerRef.current !== controller) return
        console.error('Anasayfa yüklenemedi', err)
        setError(true)
      })
      .finally(() => {
        if (!controller.signal.aborted && controllerRef.current === controller) setLoading(false)
      })
  }, [])

  useEffect(() => {
    load()
    return () => controllerRef.current?.abort()
  }, [load])

  // useMemo pins the identity. Without it the rows would be a fresh array on
  // every render and every row's reset effect would re-fire forever.
  // Row titles are translated inside buildRows, so a language change (a new `t`) rebuilds them.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const rows = useMemo(() => (data ? buildRows(data) : []), [data, t])
  const heroes = useMemo(() => (data ? pickHeroes(data) : []), [data])
  const addonShelves = useMemo(
    () => (data?.addon_shelves ?? EMPTY_ADDON_SHELVES).filter((s) => s.items.length > 0),
    [data],
  )
  const addonCatalogs = data?.addon_catalogs ?? EMPTY_ADDON_CATALOGS
  // Shelf keys read `addon:{manifest}:{catalogue}`.
  const manyAddons = new Set(addonShelves.map((shelf) => shelf.key.split(':')[1])).size > 1
  const addonMode = addonShelves.length > 0 || addonCatalogs.length > 0

  const catalog = useAddonCatalog()
  const catalogTop = useRef<HTMLDivElement>(null)
  const selectCatalog = useCallback(
    (cat: AddonCatalogMeta | null) => {
      catalog.select(cat)
      // The grid replaces shelves the viewer may be far below.
      catalogTop.current?.scrollIntoView({ block: 'start' })
    },
    [catalog],
  )

  if (error) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          role="alert"
          title={t('home.loadFailed')}
          description={t('home.checkConnection')}
          action={<Button onClick={load}>{t('common.retry')}</Button>}
        />
      </div>
    )
  }

  if (!loading && heroes.length === 0 && rows.length === 0 && !addonMode) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          title={t('home.empty.title')}
          description={
            data?.meta.degraded
              ? t('home.empty.degraded')
              : t('home.empty.none')
          }
          action={
            <Link
              to="/search"
              className="inline-flex min-h-11 items-center rounded-full bg-primary px-6 text-sm font-semibold text-primary-foreground transition-colors hover:bg-[hsl(37_100%_79%)]"
            >
              {t('nav.discover')}
            </Link>
          }
        />
      </div>
    )
  }

  const hasHero = loading || heroes.length > 0

  return (
    <div className="pb-16" aria-busy={loading}>
      {loading ? <HeroSkeleton /> : heroes.length > 0 ? <Hero picks={heroes} /> : <h1 className="sr-only">{t('nav.home')}</h1>}

      {/* The first row climbs into the hero's dissolve: the two are one scene. */}
      <div className={cn('relative space-y-12 md:space-y-16', hasHero ? 'md:-mt-14' : 'pt-[calc(var(--header-h)+2rem)]')}>
        {/* Mounted while the catalogue loads too, so both requests leave together
            and the row does not arrive late and push the page down. */}
        <ContinueWatchingRow />

        {addonCatalogs.length > 0 && !loading && (
          <div ref={catalogTop} className="scroll-mt-[calc(var(--header-h)+1rem)]">
            <CatalogRail
              catalogs={addonCatalogs}
              genres={data?.genres ?? []}
              selected={catalog.selected}
              onSelect={selectCatalog}
            />
          </div>
        )}

        {loading ? (
          <RowsSkeleton />
        ) : catalog.selected ? (
          <CatalogGrid
            catalog={catalog.selected}
            items={catalog.items}
            hasNext={catalog.hasNext}
            loading={catalog.loading}
            error={catalog.error}
            onBack={() => selectCatalog(null)}
            onMore={catalog.loadMore}
            onRetry={catalog.retry}
          />
        ) : addonMode ? (
          addonShelves.map((shelf, position) => (
            <AddonShelfRow key={shelf.key} shelf={shelf} large={position === 0} showSource={manyAddons} />
          ))
        ) : (
          rows.map(({ id, ...row }) => <MediaRow key={id} {...row} />)
        )}

        {data?.meta.degraded && (
          <p className="gutter text-sm text-muted-foreground" role="status">
            {t('home.partial')}
          </p>
        )}
      </div>
    </div>
  )
}
