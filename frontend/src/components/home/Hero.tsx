import { useState } from 'react'
import { Link } from 'react-router-dom'
import { Star } from 'lucide-react'
import { MEDIA_TYPE_LABEL, type HomeHero } from '../../api/media'
import { useT } from '../../i18n'
import { genreLabel } from '../../lib/genres'
import { tmdbSize } from '../../lib/image'
import { cn, formatRuntime } from '../../lib/utils'
import { mediaHref } from '../media/MediaCard'
import Ambient from '../layout/Ambient'
import { cancelUnfinishedImage } from '../../lib/cancelImage'

/** Shared with the skeleton, so the page does not move when the data lands. */
export const HERO_BOX = 'relative h-[84svh] min-h-[35rem] md:h-[84svh]'

/** A one-word title can fill the wall; a six-word one has to share it. */
function titleSize(title: string): string {
  if (title.length <= 11) return 'text-[clamp(4.5rem,min(11vw,22svh),11.5rem)]'
  if (title.length <= 20) return 'text-[clamp(3.75rem,min(8.4vw,16svh),9rem)]'
  if (title.length <= 36) return 'text-[clamp(3.25rem,min(6.6vw,13svh),7rem)]'
  return 'text-[clamp(2.75rem,min(5vw,10svh),5.25rem)]'
}

function srcSet(url: string): string | undefined {
  if (!url.includes('image.tmdb.org')) return undefined
  return [
    `${tmdbSize(url, 'w780')} 780w`,
    `${tmdbSize(url, 'w1280')} 1280w`,
    `${tmdbSize(url, 'w1920_and_h1080_bestv2')} 1920w`,
  ].join(', ')
}

/**
 * The lit wall.
 *
 * The artwork is masked rather than covered, so it dissolves into <Ambient>,
 * which is the same artwork out of focus. Copy sits on the dark side of that
 * dissolve. Changing the film is the viewer's move only; nothing rotates by
 * itself, because the light in the room changing unasked is a distraction.
 */
export default function Hero({ picks }: { picks: HomeHero[] }) {
  const t = useT()
  const [index, setIndex] = useState(0)
  const active = picks[Math.min(index, picks.length - 1)]
  const { item } = active
  const image = active.backdrop || item.backdrop || item.poster

  // The outgoing still stays lit until the incoming one has actually loaded.
  const [shown, setShown] = useState(image)
  const layers = shown === image ? [image] : [shown, image]

  const runtime = formatRuntime(item.runtime)
  const genres = item.genres.slice(0, 3).map((genre) => genreLabel(genre.key, genre.label_tr)).join(', ')

  return (
    <section className={HERO_BOX} aria-label={t('home.hero.region')}>
      <Ambient src={image} strength={0.5} />

      <div
        className={cn(
          'absolute inset-x-0 top-0 h-[70%] overflow-hidden lg:left-auto lg:h-full lg:w-[86%]',
          '[mask-image:linear-gradient(to_bottom,black_50%,rgb(0_0_0/0.7)_68%,rgb(0_0_0/0.25)_86%,transparent)]',
          'lg:[mask-image:linear-gradient(to_right,transparent,rgb(0_0_0/0.1)_14%,rgb(0_0_0/0.35)_28%,rgb(0_0_0/0.75)_43%,black_56%),linear-gradient(to_bottom,black_54%,rgb(0_0_0/0.55)_75%,rgb(0_0_0/0.14)_90%,transparent)]',
          'lg:[mask-composite:intersect]',
        )}
      >
        {layers.map(
          (src) =>
            src && (
              <img
                ref={cancelUnfinishedImage}
                key={src}
                src={src}
                srcSet={srcSet(src)}
                sizes="(min-width: 1024px) 86vw, 125vw"
                alt=""
                width={1280}
                height={720}
                decoding="async"
                onLoad={() => src === image && setShown(image)}
                onError={() => src === image && setShown(image)}
                {...{ fetchpriority: 'high' }}
                className={cn(
                  'absolute inset-0 h-full w-full object-cover object-[50%_25%] transition-opacity duration-700',
                  src === shown ? 'opacity-100' : 'opacity-0',
                )}
              />
            ),
        )}
      </div>

      {/* Shade for the copy only. It ends before the bright half of the picture. */}
      <div className="absolute inset-0 bg-gradient-to-t from-background/75 via-background/50 via-40% to-transparent to-65% [mask-image:linear-gradient(to_bottom,black_68%,transparent)] lg:bg-gradient-to-r lg:from-background/50 lg:via-background/40 lg:via-30% lg:to-transparent lg:to-[58%]" />

      <div className="gutter relative flex h-full flex-col justify-end gap-5 pb-5 pt-[var(--header-h)] md:gap-7 md:pb-28 xl:flex-row xl:items-end xl:justify-between xl:gap-12">
        <div key={item.id} className="max-w-[52rem] animate-fade-in">
          <h1 className={cn('display-title [overflow-wrap:anywhere] [text-shadow:0_2px_40px_hsl(var(--background)/0.45)]', titleSize(item.title))}>
            {item.title}
          </h1>
          <div className="mt-4 flex flex-wrap items-center gap-x-5 gap-y-1 font-medium md:mt-6">
            {item.vote_average > 0 && (
              <span className="inline-flex items-center gap-1.5 tabular-nums">
                <Star className="h-4 w-4 fill-primary text-primary" aria-hidden="true" />
                <span aria-hidden="true">{item.vote_average.toFixed(1)}</span>
                <span className="sr-only">{t('home.ratingLabel', { rating: item.vote_average.toFixed(1) })}</span>
              </span>
            )}
            <span>{MEDIA_TYPE_LABEL[item.type]}</span>
            {item.year && <span className="tabular-nums">{item.year}</span>}
            {runtime && <span>{runtime}</span>}
            {genres && <span className="text-foreground/85">{genres}</span>}
          </div>
          {item.overview && (
            <p className="mt-3 line-clamp-3 max-w-[54ch] text-sm text-foreground/90 md:mt-4 md:text-base">{item.overview}</p>
          )}
          <Link
            to={mediaHref(item)}
            className="mt-6 inline-flex min-h-[3.25rem] items-center rounded-full bg-primary px-8 text-base font-semibold text-primary-foreground transition-colors hover:bg-[hsl(37_100%_79%)] md:mt-8"
          >
            {t(`home.goTo.${item.type}`)}
          </Link>
          {/*
           * The hero has no direct-play button. A source is resolved on demand,
           * by a provider fan-out that takes seconds and has to pick between
           * several candidates, so the only honest route is the detail page,
           * where the picker and the player live.
           */}
        </div>

        {picks.length > 1 && (
          <ul
            className="grid shrink-0 grid-cols-5 gap-2 sm:max-w-md md:gap-3 xl:max-w-none xl:grid-cols-[repeat(5,minmax(0,7.5rem))] xl:[&:has(>:nth-child(4):last-child)]:grid-cols-[repeat(4,7.5rem)]"
            aria-label={t('home.hero.picks')}
          >
            {picks.map((pick, position) => {
              const current = pick === active
              return (
                <li key={pick.item.id}>
                  <button
                    type="button"
                    onClick={() => setIndex(position)}
                    aria-pressed={current}
                    aria-label={pick.item.title}
                    title={pick.item.title}
                    className="group block w-full py-2"
                  >
                    <span className="block aspect-backdrop overflow-hidden rounded-[4px] bg-muted">
                      <img
                        ref={cancelUnfinishedImage}
                        src={tmdbSize(pick.backdrop || pick.item.backdrop, 'w300')}
                        alt=""
                        width={300}
                        height={169}
                        decoding="async"
                        className={cn(
                          'h-full w-full object-cover transition-opacity duration-300',
                          current ? 'opacity-100' : 'opacity-50 group-hover:opacity-90',
                        )}
                      />
                    </span>
                    <span
                      className={cn(
                        'mt-2 block h-[3px] rounded-full transition-colors duration-300',
                        current ? 'bg-primary' : 'bg-transparent group-hover:bg-foreground/40',
                      )}
                    />
                  </button>
                </li>
              )
            })}
          </ul>
        )}
      </div>
    </section>
  )
}
