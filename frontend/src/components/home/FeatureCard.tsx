import { Link } from 'react-router-dom'
import type { MediaItem } from '../../api/media'
import { mediaHref } from '../media/MediaCard'
import { useT } from '../../i18n'
import { genreLabel } from '../../lib/genres'
import { tmdbSize } from '../../lib/image'
import CardMeta from './CardMeta'

/** A wide still with its title set like a lobby card. */
export default function FeatureCard({ item }: { item: MediaItem }) {
  // Subscribes to language changes: the genre names below are translated.
  useT()
  const image = item.backdrop || item.poster
  return (
    <Link to={mediaHref(item)} className="group block rounded-art">
      <span className="block aspect-backdrop overflow-hidden rounded-art bg-muted">
        {image && (
          <img
            src={tmdbSize(image, 'w780')}
            alt=""
            width={780}
            height={439}
            loading="lazy"
            decoding="async"
            className="h-full w-full object-cover transition-[filter] duration-200 group-hover:brightness-110"
          />
        )}
      </span>
      <span className="mt-3 line-clamp-1 font-display text-2xl font-bold leading-tight transition-colors group-hover:text-primary md:text-3xl">
        {item.title}
      </span>
      <span className="mt-0.5 block">
        <CardMeta year={item.year} rating={item.vote_average} extra={item.genres.slice(0, 2).map((g) => genreLabel(g.key, g.label_tr)).join(', ')} />
      </span>
    </Link>
  )
}
