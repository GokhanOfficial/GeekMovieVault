import { MEDIA_TYPE_LABEL, type AddonShelf, type MediaType } from '../../api/media'
import { useT } from '../../i18n'
import Rail, { RailItem, SLOT } from '../home/Rail'
import RankedSlot from '../home/RankedSlot'
import { plainMeta, stripEmoji } from '../home/text'
import AddonCardTile from './AddonCard'

/** "En Yüksek Puanlı Filmler", "Top 100": the order is the point of the list. */
export function isRankedShelf(title: string): boolean {
  return /en yüksek puan|en iyi|\btop\b|imdb/.test(stripEmoji(title).toLocaleLowerCase('tr'))
}

const isMediaType = (type: string): type is MediaType => Object.prototype.hasOwnProperty.call(MEDIA_TYPE_LABEL, type)

/** The server words the type in Turkish ("Film · Addon"); the addon's own label stays as sent. */
function localizedSubtitle(shelf: AddonShelf): string {
  const [, ...label] = shelf.subtitle.split(' · ')
  return isMediaType(shelf.type) && label.length > 0
    ? [MEDIA_TYPE_LABEL[shelf.type], ...label].join(' · ')
    : shelf.subtitle
}

interface AddonShelfRowProps {
  shelf: AddonShelf
  /** The page's leading shelf hangs bigger prints. */
  large?: boolean
  /** Names the addon next to the title; noise when every shelf is the same addon's. */
  showSource?: boolean
}

/**
 * A horizontal row of addon cards.
 *
 * Deliberately NOT MediaRow. MediaRow pages by fetching the next catalogue page,
 * which an addon shelf cannot do: paging a Stremio catalogue means rebuilding a
 * path with `skip=`, and which extras a catalogue supports is per-catalogue, so
 * promising a next page here would promise pages that may not exist. The home
 * shelf is one page of at most twenty cards, and this row scrolls through exactly
 * those. The catalogue itself, with paging, is one chip away in CatalogRail.
 */
export default function AddonShelfRow({ shelf, large = false, showSource = true }: AddonShelfRowProps) {
  const t = useT()
  if (shelf.items.length === 0) return null

  // `source` is the catalogue's own name; without one the server's heading is a generic Turkish word.
  const title = shelf.source
    ? stripEmoji(shelf.title)
    : isMediaType(shelf.type)
      ? t(`media.shelfTitle.${shelf.type}`)
      : t('media.shelfTitle.other')
  const subtitle = showSource && shelf.subtitle ? plainMeta(localizedSubtitle(shelf)) : undefined
  // The token is the only stable identity an addon gives us: two cards can
  // legitimately share a title, and an addon id is not unique across addons.

  if (isRankedShelf(shelf.title)) {
    return (
      <Rail title={title} subtitle={subtitle} ordered>
        {shelf.items.slice(0, 10).map((card, position) => (
          <RankedSlot key={card.token} rank={position + 1}>
            <AddonCardTile card={card} sourceContext={shelf.title} />
          </RankedSlot>
        ))}
      </Rail>
    )
  }

  return (
    <Rail title={title} subtitle={subtitle}>
      {shelf.items.map((card) => (
        <RailItem key={card.token} className={large ? SLOT.large : SLOT.poster}>
          <AddonCardTile card={card} sourceContext={shelf.title} />
        </RailItem>
      ))}
    </Rail>
  )
}
