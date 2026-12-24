import type Artplayer from 'artplayer'
import type { Language } from '../../../i18n/languages'
import { artMessages } from './artText'
import { sanitizeVttText } from './helpers'
import { PLAYER_ICONS } from './icons'

interface ArtOptionsInput {
  container: HTMLDivElement
  src: string
  format: 'hls' | 'mp4'
  poster?: string
  /** True when a rebuild has to stay paused. */
  paused?: boolean
  language: Language
  m3u8: (video: HTMLVideoElement, url: string, art: Artplayer) => Promise<void>
}

export function artOptions({
  container,
  src,
  format,
  poster,
  paused,
  language,
  m3u8,
}: ArtOptionsInput): ConstructorParameters<typeof Artplayer>[0] {
  return {
    container,
    url: src,
    type: format === 'hls' ? 'm3u8' : '',
    poster: poster || '',
    volume: 1,
    // Choosing a source is the play gesture; a browser that still objects
    // simply leaves the poster and the play button up.
    autoplay: !paused,
    playsInline: true,
    setting: true,
    playbackRate: true,
    aspectRatio: true,
    pip: true,
    fullscreen: true,
    fullscreenWeb: true,
    miniProgressBar: true,
    hotkey: true,
    mutex: true,
    backdrop: true,
    // Managed explicitly via our subtitle-offset setting to avoid colliding
    // with ArtPlayer's built-in range item of the same name.
    subtitleOffset: false,
    // STRICT requirement: disable built-in swipe-to-seek gesture.
    gesture: false,
    fastForward: false,
    autoPlayback: false,
    theme: '#ffc76b',
    icons: {
      loading: PLAYER_ICONS.loading,
      state: PLAYER_ICONS.state,
      play: PLAYER_ICONS.play,
      pause: PLAYER_ICONS.pause,
      volume: PLAYER_ICONS.volume,
      volumeClose: PLAYER_ICONS.volumeClose,
      setting: PLAYER_ICONS.setting,
      pip: PLAYER_ICONS.pip,
      fullscreenWebOn: PLAYER_ICONS.wideOn,
      fullscreenWebOff: PLAYER_ICONS.wideOff,
      fullscreenOn: PLAYER_ICONS.fullscreenOn,
      fullscreenOff: PLAYER_ICONS.fullscreenOff,
    },
    // ArtPlayer writes its text once, so a language change rebuilds it.
    lang: language.toLowerCase() as never,
    i18n: { [language.toLowerCase()]: artMessages() } as never,
    moreVideoAttr: {
      playsInline: true,
      preload: 'metadata',
    },
    subtitle: {
      url: '',
      type: 'vtt',
      escape: true,
      onVttLoad: sanitizeVttText,
    },
    customType: { m3u8 },
  }
}
