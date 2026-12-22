/** Ids shared with the backend's `ui_language` allow-list. */
export const LANGUAGES = ['tr', 'en', 'de', 'fr', 'es', 'pt-BR', 'it', 'ru'] as const

export type Language = (typeof LANGUAGES)[number]

/** Each language's name for itself, so it can be found from any interface language. Never translated. */
export const LANGUAGE_NAMES: Record<Language, string> = {
  tr: 'Türkçe',
  en: 'English',
  de: 'Deutsch',
  fr: 'Français',
  es: 'Español',
  'pt-BR': 'Português (Brasil)',
  it: 'Italiano',
  ru: 'Русский',
}

/** The Intl locale each language formats with. */
export const LOCALES: Record<Language, string> = {
  tr: 'tr-TR',
  en: 'en-US',
  de: 'de-DE',
  fr: 'fr-FR',
  es: 'es-ES',
  'pt-BR': 'pt-BR',
  it: 'it-IT',
  ru: 'ru-RU',
}

export function isLanguage(value: unknown): value is Language {
  return (LANGUAGES as readonly unknown[]).includes(value)
}
