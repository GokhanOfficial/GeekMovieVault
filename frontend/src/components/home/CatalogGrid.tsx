import { ArrowLeft, Loader2 } from 'lucide-react'
import type { AddonCard, AddonCatalogMeta } from '../../api/media'
import AddonCardTile from '../media/AddonCard'
import { Button } from '../ui/button'
import { EmptyState } from '../ui/empty-state'
import { Skeleton } from '../ui/skeleton'
import { plainMeta, stripEmoji } from './text'

interface CatalogGridProps {
  catalog: AddonCatalogMeta
  items: AddonCard[]
  hasNext: boolean
  loading: boolean
  error: string
  onBack: () => void
  onMore: () => void
  onRetry: () => void
}

/** The chosen catalogue, in the shelves' place. */
export default function CatalogGrid({ catalog, items, hasNext, loading, error, onBack, onMore, onRetry }: CatalogGridProps) {
  const name = stripEmoji(catalog.name)
  return (
    <section className="gutter" aria-label={name} aria-busy={loading}>
      <div className="mb-7 flex flex-wrap items-end justify-between gap-x-8 gap-y-4">
        <div>
          <h2 className="page-title">{name}</h2>
          {catalog.manifest_label && <p className="mt-2 text-muted-foreground">{plainMeta(catalog.manifest_label)}</p>}
        </div>
        <Button variant="secondary" onClick={onBack}>
          <ArrowLeft className="mr-2 h-4 w-4" aria-hidden="true" />
          Öne çıkanlara dön
        </Button>
      </div>

      {items.length > 0 ? (
        <>
          <ul className="poster-grid">
            {items.map((card) => (
              <li key={card.token}>
                <AddonCardTile card={card} sourceContext={catalog.name} />
              </li>
            ))}
          </ul>
          {error ? (
            <div className="mt-10 flex flex-wrap items-center gap-4" role="alert">
              <p>Katalogun devamı yüklenemedi.</p>
              <Button variant="secondary" onClick={onRetry}>
                Tekrar dene
              </Button>
            </div>
          ) : (
            hasNext && (
              <Button variant="secondary" size="lg" className="mt-10" disabled={loading} onClick={onMore}>
                {loading && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                Daha fazla
              </Button>
            )
          )}
        </>
      ) : loading ? (
        <div className="poster-grid">
          {Array.from({ length: 18 }, (_, i) => (
            <div key={i}>
              <Skeleton className="aspect-poster" />
              <Skeleton className="mt-2.5 h-4 w-3/4" />
            </div>
          ))}
        </div>
      ) : error ? (
        <EmptyState
          className="min-h-0 py-6"
          role="alert"
          title={error}
          description="Bağlantını kontrol edip tekrar dene. Eklenti o anda yanıt vermiyor da olabilir."
          action={<Button onClick={onRetry}>Tekrar dene</Button>}
        />
      ) : (
        <EmptyState
          className="min-h-0 py-6"
          title="Bu katalog şu anda boş"
          description="Eklenti bu katalog için hiç başlık göndermedi. Başka bir katalog seçebilirsin."
        />
      )}
    </section>
  )
}
