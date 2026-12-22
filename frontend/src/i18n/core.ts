/**
 * The language store. Framework-free, so code in lib/ and api/ can translate;
 * components subscribe to it through useT() in react.tsx.
 */
import tr from './locales/tr'
import { isLanguage, LANGUAGES, LOCALES, type Language } from './languages'
import type { MessageArgs, MessageAt, MessageKeys, PluralForms, Translation } from './message'

export type Dictionary = Translation<typeof tr>
export type MessageKey = MessageKeys<typeof tr>
export type Translate = <K extends MessageKey>(key: K, ...args: MessageArgs<MessageAt<typeof tr, K>>) => string

type Loader = () => Promise<{ default: Dictionary }>
type Params = Record<string, unknown>

/** Every language besides Turkish is its own chunk. Adding one is one line here. */
const BUILT_IN_LOADERS: Partial<Record<Language, Loader>> = {
  en: () => import('./locales/en'),
  de: () => import('./locales/de'),
  fr: () => import('./locales/fr'),
  es: () => import('./locales/es'),
  'pt-BR': () => import('./locales/pt-BR'),
  it: () => import('./locales/it'),
  ru: () => import('./locales/ru'),
}

const STORAGE_KEY = 'gmv_ui_language'

let loaders = { ...BUILT_IN_LOADERS }
let language: Language = 'tr'
let dictionary: unknown = tr
let requested: Language = 'tr'
const listeners = new Set<() => void>()

export const getLanguage = () => language
export const getLocale = () => LOCALES[language]

export function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

/** Languages that have a dictionary. */
export function availableLanguages(): Language[] {
  return LANGUAGES.filter((id) => id === 'tr' || loaders[id])
}

function lookup(source: unknown, key: string): unknown {
  let node = source
  for (const part of key.split('.')) {
    if (typeof node !== 'object' || node === null || !Object.prototype.hasOwnProperty.call(node, part)) return undefined
    node = (node as Params)[part]
  }
  return node
}

function render(message: unknown, lang: Language, params: Params | undefined): string | undefined {
  let template: string
  let isPlural = false
  if (typeof message === 'string') {
    template = message
  } else {
    const forms = (message as { plural?: PluralForms } | undefined)?.plural
    if (!forms) return undefined
    isPlural = true
    const category = new Intl.PluralRules(LOCALES[lang]).select(Number(params?.count))
    template = forms[category] ?? forms.other
  }
  return template.replace(/\{(\w+)\}/g, (placeholder, name: string) => {
    const value = params?.[name]
    if (value === undefined || value === null) return placeholder
    // The counted number is written the way the language writes numbers; every
    // other value (years, episode numbers, names) is left exactly as passed.
    if (isPlural && name === 'count') return new Intl.NumberFormat(LOCALES[lang]).format(Number(value))
    return String(value)
  })
}

/**
 * For keys only known at run time (error codes, genre keys). Undefined when the
 * message exists neither in the current language nor in Turkish.
 */
export function translateDynamic(key: string, params?: Params): string | undefined {
  return render(lookup(dictionary, key), language, params) ?? render(lookup(tr, key), 'tr', params)
}

/** Translate with the current language. Components use useT() so they re-render. */
export const t: Translate = (key, ...args) => translateDynamic(key, args[0] as Params | undefined) ?? key

/** A Turkish message whatever the current language; for matching text the server writes in Turkish. */
export const turkish: Translate = (key, ...args) => render(lookup(tr, key), 'tr', args[0] as Params | undefined) ?? key

function apply(next: Language, messages: unknown) {
  language = next
  dictionary = messages
  document.documentElement.lang = next
  listeners.forEach((listener) => listener())
}

/**
 * Switches language. Returns a promise only when a chunk has to be fetched, so
 * callers can stay synchronous for Turkish. A failed load keeps what is on
 * screen; the latest call wins.
 */
export function setLanguage(next: Language): Promise<void> | undefined {
  if (!availableLanguages().includes(next)) return undefined
  requested = next
  if (next === language) return undefined
  if (next === 'tr') {
    apply('tr', tr)
    return undefined
  }
  return loaders[next]!().then(
    (module) => {
      if (requested === next) apply(next, module.default)
    },
    (error: unknown) => {
      console.error(`Could not load the "${next}" dictionary`, error)
    },
  )
}

function readMirror(): string | null {
  try {
    return localStorage.getItem(STORAGE_KEY)
  } catch {
    return null
  }
}

/** Account, then this browser's mirror of it, then the browser's languages, then English. */
export function resolveLanguage({
  account,
  stored,
  browser = [],
  available,
}: {
  account?: string | null
  stored?: string | null
  browser?: readonly string[]
  available: readonly Language[]
}): Language {
  const usable = (id: unknown): id is Language => isLanguage(id) && available.includes(id)
  if (usable(account)) return account
  if (usable(stored)) return stored
  for (const tag of browser) {
    const lower = tag.toLowerCase()
    const base = lower.split('-')[0]
    const match =
      available.find((id) => id.toLowerCase() === lower) ?? available.find((id) => id.toLowerCase().split('-')[0] === base)
    if (match) return match
  }
  return available.includes('en') ? 'en' : 'tr'
}

/** Mirrors the account's language, so the next visit starts in it. */
export function rememberLanguage(id: Language) {
  try {
    localStorage.setItem(STORAGE_KEY, id)
  } catch {
    // A blocked storage only costs the head start on the next visit.
  }
}

/**
 * Picks and applies the language for this visitor. With no argument it is the
 * signed-out choice; after sign-in it receives the account's `ui_language`,
 * which is mirrored so the next visit starts in it.
 */
export function applyPreferredLanguage(account?: string | null): Promise<void> | undefined {
  const available = availableLanguages()
  if (isLanguage(account) && available.includes(account)) rememberLanguage(account)
  return setLanguage(
    resolveLanguage({ account, stored: readMirror(), browser: navigator.languages, available }),
  )
}

/** Test seam: stand-in dictionaries, undone by resetI18n(). */
export function registerLocale(id: Language, load: () => Promise<{ default: unknown }>) {
  loaders[id] = load as Loader
}

export function resetI18n() {
  loaders = { ...BUILT_IN_LOADERS }
  requested = 'tr'
  apply('tr', tr)
  try {
    localStorage.removeItem(STORAGE_KEY)
  } catch {
    // Nothing to undo.
  }
}
