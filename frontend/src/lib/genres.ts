import { translateDynamic } from '../i18n/core'
import { upper } from '../i18n/format'

/**
 * Display names for the `group` column of the genre dictionary.
 *
 * `GET /api/media/genres` returns rows grouped under internal keys
 * (`aksiyon`, `komedi`, `dram`, `bilim_kurgu`, `korku_gerilim`, `animasyon`,
 * `belgesel`, `diger` — the seeds in
 * `backend/internal/database/migrations/003_genres.sql`, carried through 006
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
/** Human-readable group heading, with a readable fallback for unknown keys. */
export function genreGroupLabel(group: string): string {
  const known = translateDynamic(`genres.group.${group}`)
  if (known) return known
  const trimmed = group.trim()
  if (!trimmed) return translateDynamic('genres.group.diger')!
  return upper(trimmed.charAt(0)) + trimmed.slice(1)
}

/**
 * What a genre is called on screen. The dictionary wins over the server's
 * `label_tr` (seeded with ASCII and English spellings, and it names a chip before
 * the request has answered); unknown keys keep the server's own label.
 */
export function genreLabel(key: string, serverLabel?: string): string {
  const known = translateDynamic(`genres.name.${key}`)
  if (known) return known
  const label = (serverLabel || key.replace(/_/g, ' ')).trim()
  return upper(label.charAt(0)) + label.slice(1)
}
