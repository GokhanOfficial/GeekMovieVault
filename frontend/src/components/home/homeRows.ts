import { getGenre, searchMedia, toMediaType, type HomeData, type MediaItem, type Shelf } from '../../api/media'
import { translateDynamic, type MessageKey } from '../../i18n'

/**
 * Frozen empty array. `data?.latest_movies || []` allocates a *new* array on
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

/** Two backend genre shelves arrive titled with their raw key or without Turkish letters. */
const TITLE_FIXES: Record<string, MessageKey> = { korean: 'home.shelf.korean', crime: 'genres.name.crime' }

function shelfTitle(shelf: Shelf): string {
  const fix = Object.prototype.hasOwnProperty.call(TITLE_FIXES, shelf.key) ? TITLE_FIXES[shelf.key] : undefined
  return (fix && translateDynamic(fix)) || shelf.title
}

/** Rows derived from the legacy nine keys, for a backend without /shelves. */
function legacyShelves(data: HomeData): Shelf[] {
  const specs: Array<[string, string, string, string, Shelf['variant']]> = [
    ['new_releases', 'Son Filmler', 'yeni eklenen filmler', 'movie', 'poster'],
    ['new_series', 'Son Diziler', 'yeni eklenen diziler', 'serie', 'poster'],
    ['anime', 'Son Animeler', 'yeni eklenen animeler', 'anime', 'poster'],
    ['new_episodes', 'Yeni Bölümler', 'yayınlanan son bölümler', 'serie', 'wide'],
    ['crime_movies', 'Suç Filmleri', 'suç ve gerilim', 'movie', 'poster'],
    ['mystery_movies', 'Gizem Filmleri', 'gizem ve dedektif', 'movie', 'poster'],
    ['action_movies', 'Aksiyon Filmleri', 'aksiyon filmleri', 'movie', 'poster'],
    ['korean_series', 'Kore Dizileri', 'kore yapımı diziler', 'serie', 'backdrop'],
    ['animation_movies', 'Animasyon Filmleri', 'animasyon filmleri', 'movie', 'poster'],
  ]
  const source: Record<string, MediaItem[]> = {
    new_releases: data.latest_movies ?? EMPTY,
    new_series: data.latest_series ?? EMPTY,
    anime: data.latest_anime ?? EMPTY,
    new_episodes: data.latest_episodes ?? EMPTY,
    crime_movies: data.crime_movies ?? EMPTY,
    mystery_movies: data.mystery_movies ?? EMPTY,
    action_movies: data.action_movies ?? EMPTY,
    korean_series: data.korean_series ?? EMPTY,
    animation_movies: data.animation_movies ?? EMPTY,
  }
  return specs
    .map(([key, title, subtitle, type, variant]) => ({
      key,
      title,
      subtitle,
      type,
      variant,
      items: source[key] ?? EMPTY,
      genre_key: key.endsWith('_movies') || key === 'korean_series' ? key.replace('_movies', '').replace('_series', '') : undefined,
    }))
    .filter((shelf) => shelf.items.length > 0)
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
  const shelves = data.shelves?.length ? data.shelves : legacyShelves(data)
  let posterRun = 0
  return shelves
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
