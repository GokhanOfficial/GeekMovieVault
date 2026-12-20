/**
 * Turkish names for the `group` column of the genre dictionary.
 *
 * `GET /api/media/genres` returns rows grouped under internal keys
 * (`aksiyon`, `komedi`, `dram`, `bilim_kurgu`, `korku_gerilim`, `animasyon`,
 * `belgesel`, `diger` — the seeds in
 * `backend-go/internal/database/migrations/003_genres.sql`, carried through 006
 * unchanged). Those keys are stable storage values, not words to put on screen,
 * and nothing in the frontend had a display name for them: the picker has to
 * invent one, and the picker can read groups that this list does not know (the
 * table is editable), which is what the fallback is for.
 *
 * A raw key is shown as its own first letter upper-cased, so an unknown group
 * degrades to a readable label instead of leaking `bilim_kurgu` into the UI.
 *
 * `kore` was removed here because migration 006 deleted the genre that carried
 * it: "Korean" is a language filter in TMDB (`with_original_language=ko`), not a
 * genre, and the home page's korean_series shelf expresses it directly. Keeping
 * the entry would have left a group heading for a category the backend can no
 * longer return.
 */
export const GENRE_GROUP_LABEL: Record<string, string> = {
  aksiyon: 'Aksiyon ve macera',
  komedi: 'Komedi ve romantik',
  dram: 'Dram ve suç',
  bilim_kurgu: 'Bilim kurgu ve fantastik',
  korku_gerilim: 'Korku ve gerilim',
  animasyon: 'Animasyon ve aile',
  belgesel: 'Belgesel ve tarih',
  diger: 'Diğer',
}

/** Human-readable group heading, with a readable fallback for unknown keys. */
export function genreGroupLabel(group: string): string {
  const known = GENRE_GROUP_LABEL[group]
  if (known) return known
  const trimmed = group.trim()
  if (!trimmed) return 'Diğer'
  return trimmed.charAt(0).toLocaleUpperCase('tr-TR') + trimmed.slice(1)
}

/**
 * Display names by genre key. They override `label_tr` because the seeded rows
 * carry ASCII spellings ("Suc") and English ones ("Drama"), and they give a
 * filter chip a name before the dictionary request has answered.
 */
const GENRE_LABEL: Record<string, string> = {
  action: 'Aksiyon',
  adventure: 'Macera',
  animation: 'Animasyon',
  comedy: 'Komedi',
  crime: 'Suç',
  documentary: 'Belgesel',
  drama: 'Dram',
  family: 'Aile',
  fantasy: 'Fantastik',
  history: 'Tarih',
  horror: 'Korku',
  music: 'Müzik',
  mystery: 'Gizem',
  romance: 'Romantik',
  scifi: 'Bilim kurgu',
  thriller: 'Gerilim',
  tv_movie: 'TV filmi',
  war: 'Savaş',
  western: 'Batı',
}

/** What a genre is called on screen; unknown keys keep the server's own label. */
export function genreLabel(key: string, serverLabel?: string): string {
  const known = GENRE_LABEL[key]
  if (known) return known
  const label = (serverLabel || key.replace(/_/g, ' ')).trim()
  return label.charAt(0).toLocaleUpperCase('tr-TR') + label.slice(1)
}
