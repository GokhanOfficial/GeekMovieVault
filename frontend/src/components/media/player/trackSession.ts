import type { SubtitleTrack } from '../../../api/media'
import type { PlaybackPreferences, TrackChoice } from '../../../api/preferences'
import {
  SUBTITLES_OFF,
  chooseAudio,
  chooseSubtitle,
  embeddedKey,
  rememberAudio,
  rememberEmbedded,
  rememberExternal,
  type PlayingInfo,
  type StreamTrack,
} from './trackChoice'

/** What the page knows about the viewer and the source; the player adds the tracks. */
export interface TrackSetup {
  /** The preferences and the saved choice have loaded, or failed to. */
  ready: boolean
  defaults: PlaybackPreferences
  /** What was picked by hand and still holds; a part that is absent was not. */
  choice: TrackChoice
  playing: PlayingInfo
  /** A pick by hand, never an automatic one. */
  onPick: (part: TrackChoice) => void
}

interface TrackOutput {
  audio: (id: number) => void
  /** '' turns subtitles off. */
  subtitle: (key: string) => void
}

/**
 * Applies the opening tracks of one player. The stream's tracks, the external
 * subtitles and the viewer's preferences arrive in any order; each part (audio,
 * subtitle) is decided once, as soon as its answer is certain, and a pick by
 * hand settles its part for good.
 */
export class TrackSession {
  private setup: TrackSetup | null = null
  /** Null until the stream has announced them. */
  private audio: StreamTrack[] | null = null
  private embedded: StreamTrack[] | null = null
  private external: SubtitleTrack[] = []
  private externalSettled = false
  private playingAudio = -1
  private decided = { audio: false, subtitle: false }

  constructor(private readonly output: TrackOutput) {}

  /** A new player. The same stream rebuilt keeps its tracks, which the player puts back itself. */
  restart(sameStream: boolean) {
    this.audio = null
    this.embedded = null
    this.playingAudio = -1
    if (!sameStream) this.decided = { audio: false, subtitle: false }
  }

  /** Null for a player that chooses and remembers nothing (live TV). */
  setSetup(setup: TrackSetup | null) {
    this.setup = setup
    this.decide()
  }

  setExternal(tracks: SubtitleTrack[], settled: boolean) {
    this.external = tracks
    this.externalSettled = settled
    this.decide()
  }

  /** Audio can be chosen before the stream's subtitles are known, and so before any of it is downloaded. */
  setAudio(tracks: StreamTrack[]) {
    this.audio = tracks
    this.decide()
  }

  /** Everything the stream has; `playing` is the audio track now heard. */
  setStream(audio: StreamTrack[], embedded: StreamTrack[], playing: number) {
    this.audio = audio
    this.embedded = embedded
    this.playingAudio = playing
    this.decide()
  }

  audioStarted(id: number) {
    this.playingAudio = id
  }

  pickAudio(id: number) {
    this.decided.audio = true
    this.playingAudio = id
    const track = this.audio?.find((entry) => entry.id === id)
    if (track) this.setup?.onPick({ audio: rememberAudio(track) })
  }

  pickSubtitle(key: string) {
    this.decided.subtitle = true
    const embedded = this.embedded?.find((entry) => embeddedKey(entry) === key)
    const external = this.external.find((entry) => entry.id === key)
    const subtitle = !key
      ? SUBTITLES_OFF
      : embedded
        ? rememberEmbedded(embedded)
        : external && rememberExternal(external)
    if (subtitle) this.setup?.onPick({ subtitle })
  }

  private audioLanguage(playing: PlayingInfo): string {
    const tracks = this.audio ?? []
    const lang = tracks.find((track) => track.id === this.playingAudio)?.lang
    // A stream with one audio track may not list it, or not say what it is.
    return lang || (tracks.length <= 1 ? playing.audioLang : '')
  }

  private decide() {
    const setup = this.setup
    if (!setup?.ready || !this.audio) return
    const { defaults, choice, playing } = setup

    if (!this.decided.audio) {
      const id = chooseAudio({ defaults: defaults.audio, saved: choice.audio, tracks: this.audio })
      if (id !== null) {
        this.decided.audio = true
        this.playingAudio = id
        this.output.audio(id)
      }
    }

    if (!this.decided.subtitle && this.embedded) {
      const key = chooseSubtitle({
        defaults: defaults.subtitle,
        saved: choice.subtitle,
        embedded: this.embedded,
        external: this.external,
        settled: this.externalSettled,
        audioLang: this.audioLanguage(playing),
        playing,
      })
      if (key !== null) {
        this.decided.subtitle = true
        this.output.subtitle(key)
      }
    }
  }
}
