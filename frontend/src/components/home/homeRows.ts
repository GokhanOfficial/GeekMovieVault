import { getGenre, searchMedia, toMediaType, type HomeData, type MediaItem, type Shelf } from '../../api/media'
import { getLanguage, t, translateDynamic } from '../../i18n'

/**
 * Frozen empty array. `data?.latest_movies || []` allocates a *new* array on
 * every render, so the effect that copies it into row state re-ran forever
 * (setItems → render → fresh [] → effect). One failed section therefore froze
 * the tab in a spinner. A single shared instance keeps the reference stable.
 */
export const EMPTY: MediaItem[] = []

type LegacyKey =
  | 'new_releases'
  | 'new_series'
  | 'anime'
  | 'new_episodes'
  | 'crime_movies'
  | 'mystery_movies'
  | 'action_movies'
  | 'korean_series'
  | 'animation_movies'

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
 * The server titles its shelves in Turkish, so Turkish shows that text and other
 * languages translate by the stable shelf key. `korean` and `crime` arrive as a
 * raw key or without Turkish letters, so they are always translated. A shelf
 * nothing here knows (operator-made) keeps the server's title.
 */
function shelfTitle(shelf: Shelf): string {
  if (shelf.key === 'korean') return t('home.shelf.korean')
  if (shelf.key === 'crime') return t('genres.name.crime')
  if (getLanguage() === 'tr') return shelf.title
  return (
    translateDynamic(`home.shelf.${shelf.key}`) ||
    (shelf.genre_key === shelf.key && translateDynamic(`genres.name.${shelf.key}`)) ||
    shelf.title
  )
}

/** Rows derived from the legacy nine keys, for a backend without /shelves. */
function legacyShelves(data: HomeData): Shelf[] {
  const specs: Array<[LegacyKey, string, Shelf['variant']]> = [
    ['new_releases', 'movie', 'poster'],
    ['new_series', 'serie', 'poster'],
    ['anime', 'anime', 'poster'],
    ['new_episodes', 'serie', 'wide'],
    ['crime_movies', 'movie', 'poster'],
    ['mystery_movies', 'movie', 'poster'],
    ['action_movies', 'movie', 'poster'],
    ['korean_series', 'serie', 'backdrop'],
    ['animation_movies', 'movie', 'poster'],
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
    .map(([key, type, variant]) => ({
      key,
      title: t(`home.legacyShelf.${key}`),
      // Home rows show no subtitle.
      subtitle: '',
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
  const legacy = !data.shelves?.length
  const shelves = legacy ? legacyShelves(data) : data.shelves!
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
        title: legacy ? shelf.title : shelfTitle(shelf),
        initialItems: shelf.items ?? EMPTY,
        look,
        fetchMore: shelfLoader(shelf),
        isEpisode: isEpisodeShelf(shelf),
      }
    })
}
