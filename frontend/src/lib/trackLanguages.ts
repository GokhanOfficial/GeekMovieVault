/**
 * The languages a viewer can prefer for audio and subtitles, and the spellings
 * streams and add-ons use for them. The API accepts the same ids
 * (`trackLanguages` in `backend/internal/handler/preferences.go`).
 */
export const TRACK_LANGUAGES = ['tr', 'en', 'de', 'fr', 'es', 'it', 'pt', 'ru', 'ja', 'ko', 'ar'] as const

export type TrackLanguage = (typeof TRACK_LANGUAGES)[number]

/** The three-letter codes of each language. */
const OTHER_CODES: Record<TrackLanguage, readonly string[]> = {
  tr: ['tur'],
  en: ['eng'],
  de: ['deu', 'ger'],
  fr: ['fra', 'fre'],
  es: ['spa'],
  it: ['ita'],
  pt: ['por'],
  ru: ['rus'],
  ja: ['jpn'],
  ko: ['kor'],
  ar: ['ara'],
}

/** Every code of a language a stream or add-on uses, to its id; `und` is "not known". */
export const LANGUAGE_IDS: Readonly<Record<string, TrackLanguage | 'und' | undefined>> = {
  und: 'und',
  ...Object.fromEntries(TRACK_LANGUAGES.flatMap((id) => [id, ...OTHER_CODES[id]].map((code) => [code, id]))),
}
