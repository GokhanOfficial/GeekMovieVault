import api from './client'
import type { Language } from '../i18n'
import type { TrackLanguage } from '../lib/trackLanguages'

/** Series and anime share one group. */
export type PlaybackGroup = 'movie' | 'series'

/** Primary, then secondary; an empty string means no preference. */
export type LanguagePair = [TrackLanguage | '', TrackLanguage | '']

export interface PlaybackPreferences {
  audio: LanguagePair
  subtitle: LanguagePair
}

export interface Preferences {
  ui_language: string | null
  /** Off: picks are neither saved nor used. */
  remember_tracks: boolean
  playback: Record<PlaybackGroup, PlaybackPreferences>
}

/** Only the fields that change; a group that is sent is sent whole. */
export interface PreferencesPatch {
  ui_language?: Language
  remember_tracks?: boolean
  playback?: Partial<Record<PlaybackGroup, PlaybackPreferences>>
}

export const getPreferences = (signal?: AbortSignal) => api.get<Preferences>('/user/preferences', { signal })

/** Answers the stored preferences. An unknown id is a 400: `invalid_language` or `invalid_track_language`. */
export const updatePreferences = (patch: PreferencesPatch) => api.put<Preferences>('/user/preferences', patch)

export interface AudioChoice {
  lang: string
  name: string
}

export interface SubtitleChoice {
  kind: 'off' | 'embedded' | 'external'
  lang: string
  name: string
  /** The release name of an external subtitle. */
  release: string
  source: string
}

/** What the viewer picked by hand for one title. */
export interface TrackChoice {
  audio?: AudioChoice
  subtitle?: SubtitleChoice
}

export const getTrackChoice = (mediaId: string, signal?: AbortSignal) =>
  api.get<{ choice: TrackChoice | null }>(`/user/track-choice/${mediaId}`, { signal })

/** A part that is not sent keeps its stored value. */
export const saveTrackChoice = (mediaId: string, choice: TrackChoice) =>
  api.put<{ choice: TrackChoice | null }>(`/user/track-choice/${mediaId}`, choice)

export const clearTrackChoices = () => api.delete('/user/track-choices')
