import { tmdbSize } from '../../lib/image'
import { Children, Fragment, isValidElement, type ReactElement, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { Star } from 'lucide-react'
import { cn } from '../../lib/utils'
import { MEDIA_TYPE_LABEL, type MediaItem, type MediaType } from '../../api/media'
import { useT } from '../../i18n/react'

export function mediaHref(item: Pick<MediaItem, 'id' | 'type'>): string {
  return `/media/${item.id}?type=${item.type}`
}

/** Detail link of a specific episode, so a card lands on the episode it names. */
export function episodeHref(item: Pick<MediaItem, 'id' | 'type'>, season: number, episode: number): string {
  return `${mediaHref(item)}&season=${season}&ep=${episode}`
}

/**
 * Rating chip for artwork. A title with no votes (vote_average === 0) renders
 * nothing: an empty "—" box reads as a data gap and steals attention from real
 * ratings. No backdrop-blur here on purpose: this chip is repeated across a
 * whole grid and each blurred layer is real GPU work on a phone.
 */
export function RatingBadge({ value, className }: { value: number; className?: string }) {
  const t = useT()
  if (!(value > 0)) return null
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1 rounded-sm bg-black/75 px-1.5 py-0.5 text-xs font-semibold tabular-nums text-white',
        className
      )}
    >
      <Star className="h-3 w-3 fill-primary text-primary" aria-hidden="true" />
      {value.toFixed(1)}
      <span className="sr-only">{t('media.rating')}</span>
    </span>
  )
}

export function TypeBadge({ type, className }: { type: MediaType; className?: string }) {
  // The label is read from the current language; this re-renders when it changes.
  useT()
  return (
    <span className={cn('rounded-sm bg-black/75 px-1.5 py-0.5 text-xs font-medium text-white', className)}>
      {MEDIA_TYPE_LABEL[type]}
    </span>
  )
}

/**
 * Rating and type are facts about the title, so the card sets them in its
 * caption and leaves the artwork alone. Anything else a caller passes as
 * `badge` (a chart position) is about the picture and stays on it.
 */
function sortBadges(badge: ReactNode): { rating?: number; type?: MediaType; onArt: ReactElement[] } {
  const sorted: { rating?: number; type?: MediaType; onArt: ReactElement[] } = { onArt: [] }
  const visit = (node: ReactNode) => {
    Children.forEach(node, (child) => {
      if (!isValidElement(child)) return
      const props = child.props as { children?: ReactNode; value: number; type: MediaType }
      if (child.type === Fragment) visit(props.children)
      else if (child.type === RatingBadge) sorted.rating = props.value
      else if (child.type === TypeBadge) sorted.type = props.type
      else sorted.onArt.push(<Fragment key={sorted.onArt.length}>{child}</Fragment>)
    })
  }
  visit(badge)
  return sorted
}

/** Plate colours for a title with no artwork: the room's own velvets. */
const PLATES = [272, 296, 324, 346, 250]

function plateHue(title: string): number {
  let sum = 0
  for (let i = 0; i < title.length; i++) sum = (sum * 31 + title.charCodeAt(i)) >>> 0
  return PLATES[sum % PLATES.length]
}

/** A title with no artwork gets a typographic poster instead of an empty box. */
function NoArt({ title, poster }: { title: string; poster: boolean }) {
  const t = useT()
  const hue = plateHue(title)
  // Set as large as the plate allows: total length decides, the longest word caps.
  const longest = Math.max(...title.split(/\s+/).map((word) => word.length))
  const byLength = title.length <= 8 ? 34 : title.length <= 16 ? 26 : title.length <= 34 ? 19 : 14
  const size = Math.min(poster ? byLength : 13, 205 / longest)
  return (
    <div className="h-full w-full [container-type:inline-size]">
      <div
        className="flex h-full w-full flex-col justify-between p-[8cqw]"
        style={{ backgroundColor: `hsl(${hue} 30% 19%)`, color: `hsl(${hue} 60% 90%)` }}
      >
        {/* Set as generated content: the caption under the card is the one real
            copy of the title. */}
        <span
          data-title={title}
          className={cn(
            'break-words font-display font-extrabold leading-[0.92] before:content-[attr(data-title)]',
            poster ? 'line-clamp-6' : 'line-clamp-2',
          )}
          style={{ fontSize: `${size}cqw` }}
          aria-hidden="true"
        />
        <span className="text-2xs opacity-75">{poster ? t('media.noPoster') : t('media.noImage')}</span>
      </div>
    </div>
  )
}

interface MediaCardProps {
  item: MediaItem
  /** `poster` is the 2:3 catalogue grid, `backdrop` is the 16:9 episode row. */
  variant?: 'poster' | 'backdrop'
  /** Overrides the destination, e.g. to deep-link a season/episode. */
  to?: string
  /**
   * Rating and type badges move to the caption row; any other node sits in the
   * image's top-left corner. Without a rating badge the item's own is shown.
   */
  badge?: ReactNode
  /** Secondary line under the title (episode name, S1E3, …). */
  caption?: ReactNode
  /**
   * Action buttons. Rendered as a sibling of the link, never inside it, since
   * interactive content nested in an <a> is invalid and breaks keyboard
   * activation. Must be absolutely positioned by the caller; the top-right
   * corner of the art is always free.
   */
  actions?: ReactNode
  className?: string
}

/**
 * Catalogue card. Navigation is a real `<Link>`, which is what makes the card
 * keyboard-activatable, focusable, middle-clickable, copy-link-able and
 * announced as a link by screen readers, none of which a `<div onClick>`
 * gives you. The whole card is the hit target, so it clears 44px everywhere.
 */
export default function MediaCard({
  item,
  variant = 'poster',
  to,
  badge,
  caption,
  actions,
  className,
}: MediaCardProps) {
  const t = useT()
  const isPoster = variant === 'poster'
  const image = isPoster ? tmdbSize(item.poster, 'w342') : item.backdrop || item.poster
  const dimensions = isPoster ? { width: 400, height: 600 } : { width: 640, height: 360 }
  const { rating = item.vote_average, type, onArt } = sortBadges(badge)
  const line = caption || item.year

  return (
    <div
      className={cn(
        /**
         * `overflow-hidden` is the card's half of the containment guarantee for
         * the action overlay, which is positioned against this box rather than
         * against the image. Without it the overlay is only *visually* kept in
         * place while nothing overflows: the two action buttons are 232px of
         * `whitespace-nowrap` content and a 2-column card at a 320px viewport is
         * 136px, so the row ran out of room, spilled past both edges, widened
         * the document to 352px and put each card's copy button on top of the
         * next card's download button. The image wrapper below already clipped
         * it — which is exactly why the bug survived a first look, because the
         * clipping was real and in the wrong element: the overflow happens
         * *downwards*, past the bottom of the poster, and the copy button's
         * right-hand overflow was only hidden by the *next* card's image.
         */
        'group relative w-full overflow-hidden rounded-t-art',
        className,
      )}
    >
      <Link
        to={to ?? mediaHref(item)}
        className="group/link block focus-visible:outline-none"
        aria-label={t(`media.openDetails.${item.type}`, { title: item.title })}
      >
        <div
          className={cn(
            'relative w-full overflow-hidden rounded-art bg-foreground/[0.06]',
            isPoster ? 'aspect-poster' : 'aspect-backdrop'
          )}
        >
          {image ? (
            <img
              src={image}
              alt=""
              {...dimensions}
              loading="lazy"
              decoding="async"
              className="h-full w-full object-cover"
            />
          ) : (
            <NoArt title={item.title} poster={isPoster} />
          )}

          {/* Resting on a poster opens its synopsis. Generated content, like the
              plate above: the same words are on the detail page, and a grid of
              hidden paragraphs would swamp find-in-page. Only where a pointer
              can rest; a tap on a phone goes straight to the title. */}
          {isPoster && item.overview && (
            <div
              className="pointer-events-none absolute inset-0 flex items-end bg-gradient-to-t from-background via-background/75 via-55% to-background/10 p-3 opacity-0 transition-opacity duration-200 group-focus-visible/link:opacity-100 [@media(hover:hover)]:group-hover:opacity-100 [@media(hover:hover)]:group-hover:delay-150"
              aria-hidden="true"
            >
              <span
                data-overview={item.overview}
                className="line-clamp-6 text-xs text-foreground/90 before:content-[attr(data-overview)]"
              />
            </div>
          )}

          {/* A hairline so dark artwork keeps its edge on the dark wall, and the
              focus ring, drawn inside the art where nothing can clip it. */}
          <div className="pointer-events-none absolute inset-0 rounded-art shadow-[inset_0_0_0_1px_hsl(var(--foreground)/0.08)] group-focus-visible/link:shadow-[inset_0_0_0_3px_hsl(var(--ring)),inset_0_0_0_5px_hsl(var(--background))]" />

          {onArt.length > 0 && <div className="absolute left-2 top-2 flex items-center gap-1">{onArt}</div>}
        </div>

        <div className="pt-2.5">
          <div className="truncate font-semibold leading-snug transition-colors group-hover:text-primary group-focus-visible/link:text-primary">
            {item.title}
          </div>
          <div className="mt-0.5 flex items-baseline gap-2 text-sm text-muted-foreground">
            {line && <span className="min-w-0 truncate">{line}</span>}
            {type && <span className="shrink-0">{MEDIA_TYPE_LABEL[type]}</span>}
            {rating > 0 && (
              <span className="ml-auto inline-flex shrink-0 items-baseline gap-1 tabular-nums">
                <Star className="h-3 w-3 translate-y-px fill-primary text-primary" aria-hidden="true" />
                {rating.toFixed(1)}
                <span className="sr-only">{t('media.rating')}</span>
              </span>
            )}
          </div>
        </div>
      </Link>
      {actions}
    </div>
  )
}
