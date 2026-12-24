import { t } from '../../../i18n/core'

export const BUILT_IN_CONTROLS =
  '.art-icon-play, .art-icon-pause, .art-control-setting, .art-control-pip, .art-control-fullscreenWeb, .art-control-fullscreen'

/** ArtPlayer looks its own text up by these English strings. */
export function artMessages(): Record<string, string> {
  return {
    'Video Info': t('player.art.videoInfo'),
    Close: t('player.art.close'),
    'Video Load Failed': t('player.art.videoLoadFailed'),
    Volume: t('player.art.volume'),
    Play: t('player.art.play'),
    Pause: t('player.art.pause'),
    Rate: t('player.art.rate'),
    Mute: t('player.art.mute'),
    'Video Flip': t('player.art.videoFlip'),
    Horizontal: t('player.art.horizontal'),
    Vertical: t('player.art.vertical'),
    Reconnect: t('player.art.reconnect'),
    'Show Setting': t('player.art.showSetting'),
    'Hide Setting': t('player.art.hideSetting'),
    Screenshot: t('player.art.screenshot'),
    'Play Speed': t('player.art.playSpeed'),
    'Aspect Ratio': t('player.art.aspectRatio'),
    Default: t('player.art.default'),
    Normal: t('player.art.normal'),
    'Open Subtitle': t('player.art.openSubtitle'),
    'Close Subtitle': t('player.art.closeSubtitle'),
    'Switch Subtitle': t('player.art.switchSubtitle'),
    'Subtitle Offset': t('player.art.subtitleOffset'),
    Fullscreen: t('player.art.fullscreen'),
    'Exit Fullscreen': t('player.art.exitFullscreen'),
    'Web Fullscreen': t('player.art.webFullscreen'),
    'Exit Web Fullscreen': t('player.art.exitWebFullscreen'),
    'Mini Player': t('player.art.miniPlayer'),
    'PIP Mode': t('player.art.pipMode'),
    'Exit PIP Mode': t('player.art.exitPipMode'),
    'PIP Not Supported': t('player.art.pipNotSupported'),
    'Fullscreen Not Supported': t('player.art.fullscreenNotSupported'),
    Subtitle: t('player.art.subtitle'),
    AirPlay: 'AirPlay',
    'AirPlay Not Available': t('player.art.airPlayNotAvailable'),
  }
}

/**
 * The video info panel's labels are fixed English markup that bypasses
 * ArtPlayer's i18n. They are written once and only their values are updated, so
 * replacing the text keeps the panel working; an unrecognised label is left alone.
 */
export const INFO_LABELS = {
  'Player version:': 'player.info.playerVersion',
  'Video url:': 'player.info.videoUrl',
  'Video volume:': 'player.info.videoVolume',
  'Video time:': 'player.info.videoTime',
  'Video duration:': 'player.info.videoDuration',
  'Video resolution:': 'player.info.videoResolution',
} as const
