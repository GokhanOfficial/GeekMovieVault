import type Hls from 'hls.js'
import type { StreamTrack } from './trackChoice'
import { trackLanguage } from './tracks'

/** Stream facts only; what they are called is decided at render, in the current language. */
export interface QualityLevelItem {
  index: number
  height?: number
  name?: string
}

export interface RawAudioTrack {
  id: number
  name?: string
  lang?: string
}

export interface RawSubtitleTrack {
  id: number
  lang?: string
  label?: string
  forced?: boolean
}

export const audioFacts = (track: RawAudioTrack): StreamTrack => ({
  id: track.id,
  lang: trackLanguage(track),
  name: track.name ?? '',
})

export const subtitleFacts = (track: RawSubtitleTrack): StreamTrack => ({
  id: track.id,
  lang: trackLanguage({ lang: track.lang, name: track.label }),
  name: track.label ?? '',
  forced: track.forced,
})

export type PlaybackError = 'player.error.hlsUnsupported' | 'player.error.loadFailed' | 'player.error.playbackFailed'

/** What a rebuild in another language has to put back. */
export interface Carry {
  src: string
  format: 'hls' | 'mp4'
  position: number
  paused: boolean
  volume: number
  muted: boolean
  rate: number
  live: boolean
}

/** A sliding or still growing playlist: its start is not the start of the film. */
export const isLive = (hls: Hls | null) => Boolean(hls?.levels?.some((level) => level.details?.live))
