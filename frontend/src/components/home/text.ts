import { getLanguage, t } from '../../i18n/core'
import { lower } from '../../i18n/format'

/**
 * Addon catalogues name themselves with a leading emoji ("💥 Aksiyon"). The app
 * carries no emoji in its chrome, so they go at display time only: the raw name
 * stays in state, because it is the addon's and not ours to rewrite.
 *
 * Keycap digits are spared on purpose (\p{Emoji} would eat the 2 of
 * "2. Dünya Savaşı"), and so are ©/®/™.
 */
const PICTOGRAPH =
  /(?![©®™])[\p{Extended_Pictographic}\p{Regional_Indicator}\u{1F3FB}-\u{1F3FF}\u{E0020}-\u{E007F}]|️|‍|⃣/gu

export function stripEmoji(value: string): string {
  const clean = value.replace(PICTOGRAPH, '').replace(/\s+/g, ' ').trim()
  return clean || value
}

/** "Film · İzlemeli.com Katalog" → "Film, İzlemeli.com Katalog". */
export function plainMeta(value: string): string {
  return stripEmoji(value).replace(/\s+·\s+/g, ', ')
}

/** Case- and punctuation-blind key, so "Bilim Kurgu" meets "Bilim-Kurgu". */
export function foldName(value: string): string {
  // Add-on names are often Turkish: a dotted capital I must fold to a plain "i" in every locale.
  return lower(stripEmoji(value).replace(/\u0130/g, 'i'))
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
}

/**
 * True when the viewer reads every letter of the title: Latin in every language,
 * Cyrillic too in Russian. Digits-only titles count.
 */
export function isReadableTitle(title: string): boolean {
  const known = getLanguage() === 'ru' ? /[\p{Script=Latin}\p{Script=Cyrillic}]/gu : /\p{Script=Latin}/gu
  return !/\p{L}/u.test(title.replace(known, ''))
}

/** "S1 B5": sezon, bölüm. */
export function episodeLabel(season: number, episode: number): string {
  return t('home.episodeLabel', { season, episode })
}
