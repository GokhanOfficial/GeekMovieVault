import { tmdbSize } from '../../lib/image'
import { Link } from 'react-router-dom'
import type { AddonCard } from '../../api/media'
import CardMeta from '../home/CardMeta'
import { plainMeta, stripEmoji } from '../home/text'
import { cn } from '../../lib/utils'

interface AddonCardTileProps {
  card: AddonCard
  /** Catalogue the card is listed under. A source that repeats it is not shown. */
  sourceContext?: string
  className?: string
}

/**
 * One card from a third-party addon catalogue.
 *
 * It is NOT a MediaCard, and the difference is not cosmetic. A MediaCard links to
 * `/media/{id}`, where the id is one this project mints; an addon's card carries
 * `tt14173636` or `provider-a:movie:sample-title`, which is nobody's media id. So
 * the link goes to `/addon/{token}`, a route whose whole job is to resolve the
 * token to a media id and then redirect — see AddonPage.
 *
 * The card renders the addon's fields as given: poster, title, year and rating
 * arrive already normalised by the server (releaseInfo → year, imdbRating →
 * rating with unmeasured at 0), and re-deriving either here would be a second
 * answer to a question the shelf builder already answered.
 */
export default function AddonCardTile({ card, sourceContext, className }: AddonCardTileProps) {
  const source =
    card.source && (!sourceContext || stripEmoji(card.source) !== stripEmoji(sourceContext)) ? plainMeta(card.source) : ''

  return (
    <Link
      to={`/addon/${encodeURIComponent(card.token)}`}
      // The whole tile is the hit target, so it clears 44px on every breakpoint.
      className={cn('group block rounded-art', className)}
    >
      <span className="block aspect-poster overflow-hidden rounded-art bg-muted">
        {card.poster ? (
          <img
            src={tmdbSize(card.poster, 'w342')}
            alt=""
            width={400}
            height={600}
            loading="lazy"
            decoding="async"
            className="h-full w-full object-cover transition-[filter] duration-200 group-hover:brightness-110"
          />
        ) : (
          // A card with no poster still has to be identifiable, so its title is
          // set where the print would hang. Generated content, so that the
          // caption stays the one real copy.
          <span className="flex h-full items-end bg-accent p-3" aria-hidden="true">
            <span
              data-title={card.title}
              className="line-clamp-5 font-display text-3xl font-bold leading-none text-foreground/80 before:content-[attr(data-title)]"
            />
          </span>
        )}
      </span>
      <span className="mt-2.5 line-clamp-1 font-semibold leading-tight transition-colors group-hover:text-primary">
        {card.title}
      </span>
      <span className="mt-0.5 block">
        <CardMeta year={card.year} rating={card.rating} extra={source} />
      </span>
    </Link>
  )
}
