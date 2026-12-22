import { lower } from '../i18n/format'

const KEY = 'recent-searches'
const LIMIT = 8

/** Newest first. Storage can be blocked or hold anything, so it is never trusted. */
export function readRecentSearches(): string[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(KEY) ?? '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.filter((entry): entry is string => typeof entry === 'string' && entry.trim() !== '').slice(0, LIMIT)
  } catch {
    return []
  }
}

function write(list: string[]): string[] {
  try {
    if (list.length > 0) localStorage.setItem(KEY, JSON.stringify(list))
    else localStorage.removeItem(KEY)
  } catch {
    // A private window keeps no history; the search itself is unaffected.
  }
  return list
}

// A dotted capital I folds to a plain "i" in every language, not only in Turkish.
const fold = (value: string) => lower(value.replace(/\u0130/g, 'i'))

export function addRecentSearch(term: string): string[] {
  const value = term.trim().replace(/\s+/g, ' ')
  if (value.length < 2) return readRecentSearches()
  const rest = readRecentSearches().filter((entry) => fold(entry) !== fold(value))
  return write([value, ...rest].slice(0, LIMIT))
}

export function removeRecentSearch(term: string): string[] {
  return write(readRecentSearches().filter((entry) => entry !== term))
}

export function clearRecentSearches(): string[] {
  return write([])
}

const strip = (value: string) => fold(value).normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/ı/g, 'i')

/**
 * The original title, when that is the name the query actually matched: a search
 * for "Inception" answers with "Başlangıç", which looks like a wrong result
 * until the card says why it is there.
 */
export function matchedOriginalTitle(query: string, title: string, original: string): string {
  const q = strip(query.trim())
  if (!q || !original || original === title) return ''
  return !strip(title).includes(q) && strip(original).includes(q) ? original : ''
}
