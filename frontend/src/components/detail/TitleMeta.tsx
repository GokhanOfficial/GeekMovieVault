import { Star } from 'lucide-react'
import { Link } from 'react-router-dom'
import { MEDIA_TYPE_LABEL, type MediaDetail, type MediaType } from '../../api/media'
import { cn, formatRuntime } from '../../lib/utils'
import { statusLabel } from './detailCopy'
import { useT } from '../../i18n'
import { genreLabel } from '../../lib/genres'

/** The facts a viewer weighs before pressing play, on one line. */
export default function TitleMeta({ data, type, className }: { data: MediaDetail; type: MediaType; className?: string }) {
  const t = useT()
  const runtime = formatRuntime(data.runtime)
  const seasonCount = data.seasons?.filter((s) => s.season_number > 0).length ?? 0
  return (
    <div className={cn('flex flex-wrap items-center gap-x-6 gap-y-0.5', className)}>
      <ul className="flex flex-wrap items-center gap-x-5 gap-y-1 font-medium" aria-label={t('detail.meta.facts')}>
        {data.vote_average > 0 && (
          <li className="flex items-center gap-1.5">
            <Star className="h-4 w-4 fill-primary text-primary" aria-hidden="true" />
            <span aria-hidden="true">{data.vote_average.toFixed(1)}</span>
            <span className="sr-only">{t('detail.meta.rating', { rating: data.vote_average.toFixed(1) })}</span>
          </li>
        )}
        {data.year && <li>{data.year}</li>}
        {runtime && <li>{runtime}</li>}
        {seasonCount > 1 && <li>{t('detail.meta.seasons', { count: seasonCount })}</li>}
        <li>{MEDIA_TYPE_LABEL[type]}</li>
        {data.status && <li>{statusLabel(data.status)}</li>}
      </ul>
      {data.genres.length > 0 && (
        <ul className="flex flex-wrap gap-x-4 text-foreground/80" aria-label={t('detail.meta.genres')}>
          {data.genres.slice(0, 4).map((genre) => (
            <li key={genre.key}>
              <Link
                to={`/discover?type=${type}&genre=${encodeURIComponent(genre.key)}`}
                className="inline-flex min-h-11 items-center underline decoration-foreground/25 underline-offset-4 hover:text-foreground hover:decoration-primary md:min-h-8"
              >
                {genreLabel(genre.key, genre.label_tr)}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
