import type { AddonCatalogMeta, Genre } from '../../api/media'
import { foldName, stripEmoji } from './text'
import { compare, t } from '../../i18n'
import { genreLabel } from '../../lib/genres'

/** The addon's own genre words that TMDB's dictionary spells differently. */
const GENRE_WORDS = [
  'aksiyon', 'macera', 'komedi', 'suç', 'dram', 'drama', 'korku', 'gizem', 'romantik', 'bilim kurgu', 'fantastik',
  'gerilim', 'animasyon', 'aile', 'savaş', 'vahşi batı', 'western', 'belgesel', 'müzik', 'tarih', 'çocuk',
]

/** "Yeni Çıkan Filmler", "Şu An Popüler": whole lists rather than a subject. */
const LIST_WORDS =
  /(?:^| )(?:filmler|filmleri|diziler|dizileri|popüler|popular|öneri|trend|en yüksek|yeni|öne çıkan|featured|top(?= |$))/

export interface CatalogGroup {
  /** Stable, unlike the translated label. */
  id: 'lists' | 'genres' | 'themes'
  label: string
  items: AddonCatalogMeta[]
}

export function catalogKey(cat: AddonCatalogMeta): string {
  return `${cat.manifest_id}:${cat.catalog_id}:${cat.type}`
}

/**
 * Sorts a flat list of catalogues into the three things they can be. Lists keep
 * the addon's order, which is editorial; genres and themes go alphabetical,
 * because there the viewer scans for a word.
 */
export function groupCatalogs(catalogs: AddonCatalogMeta[], genres: Genre[] = []): CatalogGroup[] {
  const genreNames = new Set([
    ...GENRE_WORDS,
    ...genres.flatMap((genre) => [genre.label_tr, genreLabel(genre.key, genre.label_tr)].map(foldName)),
  ])
  const lists: AddonCatalogMeta[] = []
  const kinds: AddonCatalogMeta[] = []
  const themes: AddonCatalogMeta[] = []
  for (const cat of catalogs) {
    const name = foldName(cat.name)
    if (genreNames.has(name)) kinds.push(cat)
    else if (LIST_WORDS.test(name)) lists.push(cat)
    else themes.push(cat)
  }
  const byName = (a: AddonCatalogMeta, b: AddonCatalogMeta) =>
    compare(stripEmoji(a.name), stripEmoji(b.name), { numeric: true })
  const groups: CatalogGroup[] = [
    { id: 'lists', label: t('home.catalogGroup.lists'), items: lists },
    { id: 'genres', label: t('home.catalogGroup.genres'), items: kinds.sort(byName) },
    { id: 'themes', label: t('home.catalogGroup.themes'), items: themes.sort(byName) },
  ]
  return groups.filter((group) => group.items.length > 0)
}
