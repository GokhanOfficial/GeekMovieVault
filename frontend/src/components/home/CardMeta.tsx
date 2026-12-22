import { Star } from 'lucide-react'
import { useT } from '../../i18n'

/** Same caption row as MediaCard: facts left, rating right, artwork clean. */
export default function CardMeta({ year, rating, extra }: { year?: string; rating?: number; extra?: string }) {
  const t = useT()
  return (
    <span className="flex min-h-[1.375rem] items-baseline gap-2.5 text-sm text-muted-foreground">
      {year && <span className="tabular-nums">{year}</span>}
      {extra && <span className="min-w-0 truncate">{extra}</span>}
      {rating != null && rating > 0 && (
        <span className="ml-auto inline-flex shrink-0 items-baseline gap-1 tabular-nums">
          <Star className="h-3 w-3 translate-y-px fill-primary text-primary" aria-hidden="true" />
          <span aria-hidden="true">{rating.toFixed(1)}</span>
          <span className="sr-only">{t('home.ratingLabel', { rating: rating.toFixed(1) })}</span>
        </span>
      )}
    </span>
  )
}
