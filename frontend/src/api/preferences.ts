import api from './client'
import type { Language } from '../i18n'

export interface Preferences {
  ui_language: string | null
}

export const getPreferences = (signal?: AbortSignal) => api.get<Preferences>('/user/preferences', { signal })

/** An unknown id answers 400 with code `invalid_language`. */
export const updatePreferences = (preferences: { ui_language: Language }) =>
  api.put<Preferences>('/user/preferences', preferences)
