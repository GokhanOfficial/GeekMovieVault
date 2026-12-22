import type { Translate } from '../i18n/core'

/** The language tags the sidecar writes itself; any other text is the provider's and stays as it is. */
const KNOWN_LANGS: Record<string, 'sources.lang.dub' | 'sources.lang.sub' | 'sources.lang.dubSub'> = {
  'TR Dublaj': 'sources.lang.dub',
  'TR Altyazı': 'sources.lang.sub',
  'TR Dublaj / Altyazı': 'sources.lang.dubSub',
}

/** A source's language tag as the viewer reads it. */
export function sourceLangLabel(lang: string, t: Translate): string {
  const key = KNOWN_LANGS[lang]
  return key ? t(key) : lang
}
