import { t } from '../../i18n/core'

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
  return stripEmoji(value)
    .toLocaleLowerCase('tr')
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
}

/** True when every letter of the title is Latin. Digits-only titles count. */
export function isLatinTitle(title: string): boolean {
  return !/\p{L}/u.test(title.replace(/\p{Script=Latin}/gu, ''))
}

/** "S1 B5": sezon, bölüm. */
export function episodeLabel(season: number, episode: number): string {
  return t('home.episodeLabel', { season, episode })
}
