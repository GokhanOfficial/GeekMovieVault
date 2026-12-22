import type { MediaDetail, MediaType } from '../../api/media'
import { tmdbSize } from '../../lib/image'
import { cn } from '../../lib/utils'
import { creditLines, formatAirDate } from './detailCopy'
import { useT } from '../../i18n'

/**
 * The künye, set the way the foot of a film poster sets it: small role words
 * run into tall condensed names, next to the one-sheet they come from.
 */
export default function Credits({ data, type }: { data: MediaDetail; type: MediaType }) {
  const t = useT()
  const credits = creditLines(data.crew)
  const seasonCount = data.seasons?.filter((s) => s.season_number > 0).length ?? 0
  const episodeCount = data.seasons?.reduce((sum, s) => sum + (s.episodes?.length ?? 0), 0) ?? 0

  const facts: [string, string][] = []
  if (data.release_date) facts.push([type === 'movie' ? t('detail.credits.released') : t('detail.credits.firstAired'), formatAirDate(data.release_date)])
  if (type !== 'movie' && seasonCount > 0) facts.push([
      t('detail.credits.length'),
      t('detail.credits.lengthValue', {
        seasons: t('detail.credits.seasonCount', { count: seasonCount }),
        episodes: t('detail.credits.episodeCount', { count: episodeCount }),
      }),
    ])

  return (
    <section aria-labelledby="credits-title" className="gutter">
      <div
        className={cn(
          'grid grid-cols-[7rem_minmax(0,1fr)] gap-x-5 gap-y-6 md:grid-rows-[auto_1fr] md:gap-x-12 md:gap-y-7',
          credits.length > 0 && 'md:grid-cols-[12rem_minmax(0,1fr)] lg:grid-cols-[15rem_minmax(0,1fr)]',
        )}
      >
        <div className="md:row-span-2">
          <div className="aspect-poster overflow-hidden rounded-art bg-muted">
            {data.poster ? (
              <img
                src={data.poster}
                srcSet={/image\.tmdb\.org/.test(data.poster) ? `${tmdbSize(data.poster, 'w342')} 342w, ${tmdbSize(data.poster, 'w500')} 500w` : undefined}
                sizes="(max-width: 767px) 7rem, 15rem"
                alt={t('detail.credits.posterAlt', { title: data.title })}
                width={240}
                height={360}
                loading="lazy"
                decoding="async"
                className="h-full w-full object-cover"
              />
            ) : (
              <div className="flex h-full w-full flex-col justify-end bg-secondary p-4">
                <span
                  data-title={data.title}
                  aria-hidden="true"
                  className="line-clamp-5 font-display text-3xl font-bold leading-none text-foreground/80 before:content-[attr(data-title)]"
                />
                <span className="mt-2 text-2xs text-muted-foreground">{t('detail.credits.noPoster')}</span>
              </div>
            )}
          </div>
        </div>

        <div className="min-w-0 md:flex md:flex-wrap md:items-baseline md:justify-between md:gap-x-12 md:gap-y-3">
          <h2 id="credits-title" className="section-title">
            {t('detail.credits.heading')}
          </h2>
          {facts.length > 0 && (
            <dl className="mt-4 flex flex-col gap-3 md:mt-0 md:flex-row md:flex-wrap md:gap-x-10">
              {facts.map(([label, value]) => (
                <div key={label} className="md:flex md:items-baseline md:gap-2.5">
                  <dt className="text-sm text-muted-foreground">{label}</dt>
                  <dd className="font-medium">{value}</dd>
                </div>
              ))}
            </dl>
          )}
        </div>

        {credits.length > 0 && (
          <dl className="col-span-2 flex flex-wrap content-start items-baseline gap-x-5 gap-y-2 font-display text-[clamp(2rem,3.2vw,3.25rem)] font-semibold leading-[1.02] md:col-span-1">
            {credits.map((credit, index) => (
              <div key={index} className="flex flex-wrap items-baseline gap-x-2">
                <dt className="font-sans text-sm font-normal text-muted-foreground">{credit.label}</dt>
                {credit.names.map((name, i) => (
                  <dd key={name}>
                    {name}
                    {i < credit.names.length - 1 && ','}
                  </dd>
                ))}
              </div>
            ))}
          </dl>
        )}
      </div>
    </section>
  )
}
