import { useCallback, useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { Trash2 } from 'lucide-react'
import { listFavorites, removeFavorite, type FavoriteOut, type FavoritesOut } from '../api/favorites'
import { MEDIA_TYPE_LABEL } from '../api/media'
import Ambient from '../components/layout/Ambient'
import PosterGridSkeleton from '../components/browse/PosterGridSkeleton'
import RemoveButton from '../components/library/RemoveButton'
import MediaCard, { RatingBadge, TypeBadge } from '../components/media/MediaCard'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import { removeFavoriteFromList } from '../lib/favorites'
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '../components/ui/dialog'

/**
 * An unresolvable row carries the server's stand-in title, recognised by having
 * no metadata at all rather than by its wording.
 */
function unresolvedName(favorite: FavoriteOut): string {
  const { title, year, poster } = favorite.item
  const standIn = !favorite.resolved && !year && !poster
  return title && !standIn ? title : `Kayıt #${favorite.media_id}`
}

interface FavoritesPageProps {
  /** Inside the library's tab: no page frame and no page title of its own. */
  embedded?: boolean
  onCount?: (count: number) => void
}

export default function FavoritesPage({ embedded = false, onCount }: FavoritesPageProps) {
  const [data, setData] = useState<FavoritesOut | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [pendingRemoval, setPendingRemoval] = useState<FavoriteOut | null>(null)
  const [removing, setRemoving] = useState(false)

  /**
   * `load` is the single entry point for the list, and it is called from a
   * button as well as from the mount effect, so two of those can overlap: a
   * double click on "Tekrar dene" used to start two GETs whose responses land in
   * either order, and the slow one overwrote the newer data. The guard is the
   * same `inFlight` pattern SearchPage uses for paging — the second call is
   * refused, not queued, because the second request wants the same thing.
   */
  const inFlight = useRef(false)
  const controllerRef = useRef<AbortController | null>(null)

  const load = useCallback(() => {
    if (inFlight.current) return
    const controller = new AbortController()
    controllerRef.current = controller
    inFlight.current = true
    setLoading(true)
    setError('')
    listFavorites({}, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        setData(res.data)
      })
      .catch((err) => {
        if (controller.signal.aborted) return
        console.error('Favoriler yüklenemedi', err)
        setError('Favoriler yüklenemedi. Bağlantını kontrol edip tekrar dene.')
      })
      .finally(() => {
        // Identity check, same reason as SearchPage's loadMore: `abort()` only
        // rejects the request in a microtask, so by the time an abandoned run
        // reaches its `finally` a newer run may already own the flag. Clearing
        // it unconditionally would open the gate under the request that is
        // still going.
        if (controllerRef.current !== controller) return
        controllerRef.current = null
        inFlight.current = false
        setLoading(false)
      })
  }, [])

  useEffect(() => {
    load()
    return () => {
      controllerRef.current?.abort()
      controllerRef.current = null
      // The rejected run only reaches its `finally` — and only then clears the
      // guard — in a microtask. Until that happens a re-run of this effect in
      // the same commit would be refused as "already in flight", so the page
      // would sit on its skeleton forever with nothing left to clear it.
      inFlight.current = false
    }
  }, [load])

  // GET /favorites already ships the full MediaItem for every row, so the grid
  // needs no further requests. The previous version looped over the favourites
  // and called getMediaDetail() once per entry — 20 favourites meant 20
  // upstream detail calls, each pulling every season, episode and video source,
  // just to print a poster and a title.
  const confirmRemove = async () => {
    if (!pendingRemoval) return
    setRemoving(true)
    const target = pendingRemoval
    try {
      await removeFavorite(target.media_id, target.media_type)
      // The whole payload moves with the row, not just `items`: the header
      // renders `unresolved`, and `counts` is what a genre filter counts.
      setData((prev) => (prev ? removeFavoriteFromList(prev, target) : prev))
      setPendingRemoval(null)
    } catch (err) {
      console.error('Favori silinemedi', err)
      setPendingRemoval(null)
      setError('Favori silinemedi. Tekrar dene.')
    } finally {
      setRemoving(false)
    }
  }

  const count = data?.items.length
  useEffect(() => {
    if (count !== undefined) onCount?.(count)
  }, [count, onCount])

  const frame = embedded ? undefined : 'page'

  if (loading) {
    return (
      <div className={frame} aria-busy="true">
        {!embedded && <h1 className="page-title mb-8">Favorilerim</h1>}
        <PosterGridSkeleton count={14} />
      </div>
    )
  }

  if (error && !data) {
    return (
      <div className={frame}>
        <EmptyState
          role="alert"
          as={embedded ? 'h2' : 'h1'}
          title="Favorilerine ulaşılamadı"
          description={error}
          action={<Button onClick={() => load()}>Tekrar dene</Button>}
        />
      </div>
    )
  }

  const favorites = data?.items ?? []

  if (favorites.length === 0) {
    return (
      <div className={frame}>
        <EmptyState
          as={embedded ? 'h2' : 'h1'}
          title="Henüz favori eklemedin"
          description="Bir filmin sayfasındaki kalbe bastığında burada saklanır."
          action={
            <Link
              to="/discover"
              className="inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-semibold text-primary-foreground transition-colors hover:bg-[hsl(37_100%_79%)]"
            >
              Keşfet
            </Link>
          }
        />
      </div>
    )
  }

  const resolved = favorites.filter((favorite) => favorite.resolved)
  const unresolved = favorites.filter((favorite) => !favorite.resolved)
  const lead = resolved[0]?.item

  return (
    <div className={frame}>
      <Ambient src={lead?.backdrop || lead?.poster} strength={0.28} />
      {/* The library's tab already carries the count; what it cannot say is that
          some of it is out of reach. */}
      <div
        className={
          embedded
            ? unresolved.length > 0 ? 'mb-5' : 'sr-only'
            : 'mb-8 flex flex-wrap items-baseline justify-between gap-2'
        }
      >
        {!embedded && <h1 className="page-title">Favorilerim</h1>}
        <p className="text-sm text-muted-foreground" role="status">
          {favorites.length} içerik
          {data && data.unresolved > 0 && `, ${data.unresolved} kayıt çözümlenemedi`}
        </p>
      </div>

      {error && (
        <p className="mb-5 text-sm text-destructive" role="alert">
          {error}
        </p>
      )}

      {resolved.length > 0 && (
        <div className="poster-grid">
          {resolved.map((favorite) => (
            <MediaCard
              key={favorite.id}
              item={favorite.item}
              badge={
                <>
                  <TypeBadge type={favorite.item.type} />
                  <RatingBadge value={favorite.item.vote_average} />
                </>
              }
              actions={
                <RemoveButton
                  label={`${favorite.item.title} — favorilerden çıkar`}
                  onClick={() => setPendingRemoval(favorite)}
                />
              }
            />
          ))}
        </div>
      )}

      {unresolved.length > 0 && (
        <section aria-labelledby="unresolved-heading" className={resolved.length > 0 ? 'mt-16 max-w-3xl' : 'max-w-3xl'}>
          <h2 id="unresolved-heading" className="section-title">
            Artık açılamayan kayıtlar
          </h2>
          <p className="mt-2 text-sm text-muted-foreground">
            Bunlar eski arşivden kaldı ve bugünkü katalogda karşılığı yok. Yerine yenisini eklediysen kaldırabilirsin.
          </p>
          <ul className="mt-4 divide-y divide-border/70">
            {unresolved.map((favorite) => {
              const name = unresolvedName(favorite)
              const id = `Kayıt #${favorite.media_id}`
              return (
                <li key={favorite.id} className="flex min-h-14 items-center gap-4">
                  <div className="min-w-0 flex-1 truncate">
                    <span className="text-foreground/90">{name}</span>
                    {name !== id && <span className="ml-3 text-sm text-muted-foreground">{id}</span>}
                  </div>
                  <span className="shrink-0 text-sm text-muted-foreground">{MEDIA_TYPE_LABEL[favorite.media_type]}</span>
                  <button
                    type="button"
                    onClick={() => setPendingRemoval(favorite)}
                    aria-label={`${name} — favorilerden çıkar`}
                    className="-mr-3 flex h-11 w-11 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-foreground/10 hover:text-destructive"
                  >
                    <Trash2 className="h-4 w-4" aria-hidden="true" />
                  </button>
                </li>
              )
            })}
          </ul>
        </section>
      )}

      <Dialog open={Boolean(pendingRemoval)} onOpenChange={(open) => !open && setPendingRemoval(null)}>
        <DialogHeader>
          <DialogTitle>Favorilerden çıkarılsın mı?</DialogTitle>
          <DialogDescription>
            {pendingRemoval && (pendingRemoval.resolved ? pendingRemoval.item.title : unresolvedName(pendingRemoval))}{' '}
            favorilerinden kaldırılacak. Bu işlem geri alınamaz.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setPendingRemoval(null)} disabled={removing}>
            Vazgeç
          </Button>
          <Button variant="destructive" onClick={confirmRemove} disabled={removing}>
            {removing ? 'Kaldırılıyor' : 'Kaldır'}
          </Button>
        </DialogFooter>
      </Dialog>
    </div>
  )
}
