import { getGenre, searchMedia, toMediaType, type HomeData, type MediaItem, type Shelf } from '../../api/media'
import { translateDynamic } from '../../i18n'

/**
 * Frozen empty array. An inline `items || []` allocates a *new* array on
 * every render, so the effect that copies it into row state re-ran forever
 * (setItems → render → fresh [] → effect). One failed section therefore froze
 * the tab in a spinner. A single shared instance keeps the reference stable.
 */
export const EMPTY: MediaItem[] = []

/** How a row is hung: poster prints, episode stills, wide features or a ranking. */
export type RowLook = 'poster' | 'still' | 'feature' | 'ranked'

export interface HomeRow {
  /** Shelf key, used as the React key. Named `id` because `key` is reserved. */
  id: string
  title: string
  initialItems: MediaItem[]
  look: RowLook
  fetchMore?: (page: number, signal: AbortSignal) => Promise<{ data: { items: MediaItem[] } }>
  isEpisode: boolean
}

/**
 * Progressive loader for a shelf.
 *
 * Genre shelves page through /genre/{key}; the rest page through search, whose
 * empty query is exactly "latest of this type". `top_rated` is derived from the
 * already-fetched sections server-side, so there is nothing to page.
 */
function shelfLoader(shelf: Shelf): HomeRow['fetchMore'] {
  if (shelf.key === 'top_rated') return undefined
  if (shelf.genre_key) {
    const key = shelf.genre_key
    const type = toMediaType(shelf.type)
    return (page, signal) => getGenre(key, type, page, signal)
  }
  const type = toMediaType(shelf.type)
  return (page, signal) => searchMedia('', type, page, signal)
}

/** Latest episodes carry SxE metadata; everything else is a title. */
function isEpisodeShelf(shelf: Shelf): boolean {
  return shelf.key === 'new_episodes' || shelf.items.some((item) => item.season_number != null && item.episode_number != null)
}

/**
 * Shelves are named by their stable key, or by their genre. A shelf nothing here
 * knows (operator-made) keeps the server's title.
 */
function shelfTitle(shelf: Shelf): string {
  return (
    translateDynamic(`home.shelf.${shelf.key}`) ||
    (shelf.genre_key === shelf.key && translateDynamic(`genres.name.${shelf.key}`)) ||
    shelf.title
  )
}

function baseLook(shelf: Shelf): RowLook {
  if (shelf.variant === 'top10') return 'ranked'
  if (isEpisodeShelf(shelf) || shelf.variant === 'wide') return 'still'
  return shelf.variant === 'backdrop' ? 'feature' : 'poster'
}

/**
 * Turns the payload into row descriptors.
 *
 * Memoised as a whole by the page so each row keeps a stable `initialItems`
 * *and* a stable `fetchMore`: rebuilding the loaders during render would hand
 * every row a new prop identity on every cycle.
 */
export function buildRows(data: HomeData): HomeRow[] {
  let posterRun = 0
  return (data.shelves ?? [])
    .filter((shelf) => (shelf.items ?? EMPTY).length > 0)
    .map((shelf) => {
      let look = baseLook(shelf)
      posterRun = look === 'poster' ? posterRun + 1 : 0
      // The feed ends in five poster shelves in a row. Every third becomes wide
      // stills, if the artwork is there, so the page keeps changing pace.
      if (posterRun === 3 && shelf.items.every((item) => item.backdrop)) {
        look = 'feature'
        posterRun = 0
      }
      return {
        id: shelf.key,
        title: shelfTitle(shelf),
        initialItems: shelf.items ?? EMPTY,
        look,
        fetchMore: shelfLoader(shelf),
        isEpisode: isEpisodeShelf(shelf),
      }
    })
}
