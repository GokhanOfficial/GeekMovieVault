/**
 * Choosing the interface language: shown at once, then saved to the account. It
 * lives outside React so a save still finishes, or is undone, after the viewer
 * has left the settings page.
 */
import { updatePreferences } from '../../api/preferences'
import { getLanguage, rememberLanguage, setLanguage, type Language } from '../../i18n'

export interface LanguageChoice {
  /** The choice still being loaded or saved. */
  pending: Language | null
  /** Why the last choice was undone. */
  error: 'saveFailed' | 'loadFailed' | null
}

const IDLE: LanguageChoice = { pending: null, error: null }

let state = IDLE
const listeners = new Set<() => void>()

/** The newest choice, and the newest one whose language file arrived: only that one is worth saving. */
let latest = 0
let latestLoaded = 0
let outstanding = 0
/** The language to go back to: the one before these choices, or the last one saved. */
let confirmed: Language = 'tr'
/** Saves run one at a time, so the server cannot receive them out of order. */
let queue: Promise<void> = Promise.resolve()

export const getLanguageChoice = () => state

export function subscribeLanguageChoice(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

function update(patch: Partial<LanguageChoice>) {
  state = { ...state, ...patch }
  listeners.forEach((listener) => listener())
}

async function save(id: number, next: Language, onSaved: (saved: Language) => void) {
  if (id !== latestLoaded) return
  try {
    await updatePreferences({ ui_language: next })
  } catch (error) {
    console.error('Could not save the interface language', error)
    if (id === latestLoaded) update({ error: 'saveFailed' })
    return
  }
  confirmed = next
  rememberLanguage(next)
  onSaved(next)
  // An older save that failed while this one was loading no longer matters.
  if (state.error === 'saveFailed') update({ error: null })
}

export async function chooseLanguage(next: Language, onSaved: (saved: Language) => void): Promise<void> {
  const id = ++latest
  if (outstanding === 0) confirmed = getLanguage()
  outstanding += 1
  update({ pending: next, error: null })
  try {
    await setLanguage(next)
    if (id !== latest) return
    // A failed download leaves the previous language on screen.
    if (getLanguage() !== next) {
      update({ error: 'loadFailed' })
      return
    }
    latestLoaded = id
    queue = queue.then(() => save(id, next, onSaved))
    await queue
  } finally {
    outstanding -= 1
    if (id === latest) update({ pending: null })
    // Everything has settled: the screen must show what the account holds.
    if (outstanding === 0 && getLanguage() !== confirmed) await setLanguage(confirmed)
  }
}

/** Test seam. */
export function resetLanguageChoice() {
  state = IDLE
  outstanding = 0
  queue = Promise.resolve()
}
