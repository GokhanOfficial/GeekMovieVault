import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { ChevronLeft } from 'lucide-react'
import type Artplayer from 'artplayer'
import type Hls from 'hls.js'
import type { SkipSegment, SubtitleTrack } from '../../api/media'
import { t } from '../../i18n/core'
import { formatNumber } from '../../i18n/format'
import { useLanguage, useT } from '../../i18n/react'
import TrackPanel from './player/TrackPanel'
import { findActiveSegment, readSkipPrefs, resolveSkipAction, shouldAutoSkip } from './player/skipSegments'
import { PLAYER_ICONS, controlButton } from './player/icons'
import { useTouchGestures } from './player/useTouchGestures'
import type { StreamTrack } from './player/trackChoice'
import { TrackSession, type TrackSetup } from './player/trackSession'
import {
  formatTrackLabel,
  readSubtitleLook,
  trackLanguage,
  writeSubtitleLook,
  type SubtitleLook,
} from './player/tracks'

/**
 * Tuned low-buffer, zero-stall hls.js configuration.
 *
 * Keeps forward buffer tightly bounded (~20s target, 35s hard ceiling, 30 MB cap)
 * and trims watched segments promptly (15s back buffer) while prefetching the
 * initial segment and retrying transient segment/stall errors automatically.
 */
export const HLS_CONFIG = {
  enableWorker: true,
  lowLatencyMode: false,
  maxBufferLength: 20,
  maxMaxBufferLength: 35,
  backBufferLength: 15,
  maxBufferSize: 30 * 1000 * 1000,
  startFragPrefetch: true,
  fragLoadingMaxRetry: 6,
  fragLoadingRetryDelay: 800,
  manifestLoadingMaxRetry: 4,
  levelLoadingMaxRetry: 4,
  nudgeMaxRetry: 8,
} as const

export interface VideoPlayerProps {
  /** Same-origin playback URL from `playUrl()`. */
  src: string
  /** Which transport the server resolved; decided server-side, not guessed here. */
  format: 'hls' | 'mp4'
  title: string
  /** Second line of the in-player title bar, e.g. the episode. */
  subtitle?: string
  /** Opens the next episode; adds the control and the end-of-episode card. */
  onNext?: () => void
  /** What `onNext` opens, for the control's label. */
  nextLabel?: string
  onPrevious?: () => void
  /** Leaves the player; shown as the title bar's back button. */
  onClose?: () => void
  /** Optional poster image displayed before playback begins. */
  poster?: string
  /** Optional same-origin WebVTT subtitle tracks resolved from enabled Stremio subtitle addons. */
  subtitles?: SubtitleTrack[]
  /** False while `subtitles` is still being loaded. */
  subtitlesSettled?: boolean
  /** Default languages and remembered picks; without it the stream's own defaults stand. */
  tracks?: TrackSetup
  /** Optional intro/recap/outro spans; the active one gets a skip button. */
  segments?: SkipSegment[]
  /** Optional initial resume position in seconds. */
  initialTime?: number
  /** Throttled progress callback (~15s interval + pause + cleanup). */
  onProgress?: (position: number, duration: number) => void
  /** Called once when playback finishes. */
  onEnded?: () => void
  /** Why playback could not start or stopped. Called at most once per cause. */
  onError?: (message: string) => void
}

/** Stream facts only; what they are called is decided at render, in the current language. */
interface QualityLevelItem {
  index: number
  height?: number
  name?: string
}

interface RawAudioTrack {
  id: number
  name?: string
  lang?: string
}

interface RawSubtitleTrack {
  id: number
  lang?: string
  label?: string
  forced?: boolean
}

const audioFacts = (track: RawAudioTrack): StreamTrack => ({
  id: track.id,
  lang: trackLanguage(track),
  name: track.name ?? '',
})

const subtitleFacts = (track: RawSubtitleTrack): StreamTrack => ({
  id: track.id,
  lang: trackLanguage({ lang: track.lang, name: track.label }),
  name: track.label ?? '',
  forced: track.forced,
})

type PlaybackError = 'player.error.hlsUnsupported' | 'player.error.loadFailed' | 'player.error.playbackFailed'

/** What a rebuild in another language has to put back. */
interface Carry {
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
const isLive = (hls: Hls | null) => Boolean(hls?.levels?.some((level) => level.details?.live))

const levelLabel = (level: QualityLevelItem) =>
  level.height ? `${level.height}p` : level.name || t('player.levelNumber', { number: level.index + 1 })

const BUILT_IN_CONTROLS =
  '.art-icon-play, .art-icon-pause, .art-control-setting, .art-control-pip, .art-control-fullscreenWeb, .art-control-fullscreen'

/** ArtPlayer looks its own text up by these English strings. */
function artMessages(): Record<string, string> {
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
const INFO_LABELS = {
  'Player version:': 'player.info.playerVersion',
  'Video url:': 'player.info.videoUrl',
  'Video volume:': 'player.info.videoVolume',
  'Video time:': 'player.info.videoTime',
  'Video duration:': 'player.info.videoDuration',
  'Video resolution:': 'player.info.videoResolution',
} as const

const ASS_OVERRIDE_RE = /\{\\[^}]*\}/g
const SUB_HTML_TAG_RE = /<\/?(?:font|b|i|u|s|c|span|div|br)(?:\s[^>]*)?>/gi
const VTT_TIMING_RE = /^\d{1,2}:\d{2}(?::\d{2})?\.\d{3}\s*-->\s*\d{1,2}:\d{2}(?::\d{2})?\.\d{3}/

/** Cue markup (`<i>`, `<c.x>`, `{\\an8}`) as plain text; ArtPlayer escapes what it draws. */
function sanitizeCueText(text: string): string {
  return text.replace(ASS_OVERRIDE_RE, '').replace(/<[^>]+>/g, '')
}

/** Strips raw ASS/SSA override blocks ({\c&H...}, {\k42}, {\an8}) and inline HTML font tags from WebVTT cues. */
export function sanitizeVttText(vtt: string): string {
  return vtt
    .split('\n')
    .map((line) => {
      const trimmed = line.trim()
      if (!trimmed || trimmed.startsWith('WEBVTT') || VTT_TIMING_RE.test(trimmed)) {
        return line
      }
      return line
        .replace(ASS_OVERRIDE_RE, '')
        .replace(/\\N|\\n/g, '\n')
        .replace(/\\h/g, ' ')
        .replace(SUB_HTML_TAG_RE, '')
    })
    .join('\n')
}

function formatClock(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds))
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
}

/** True when the browser can play HLS without help (Safari and iOS browsers). */
function hasNativeHLS(video?: HTMLVideoElement | null): boolean {
  const el = video ?? (typeof document !== 'undefined' ? document.createElement('video') : null)
  if (!el || typeof el.canPlayType !== 'function') return false
  return el.canPlayType('application/vnd.apple.mpegurl') !== ''
}

function upsertArtSetting(art: Artplayer | null, setting: Record<string, unknown> & { name: string }) {
  if (!art || art.isDestroy || !art.setting) return
  try {
    // Remove and re-add so ArtPlayer never retains a stale cached sub-panel
    // when async audio/subtitle selector lists grow after initial render.
    if (art.setting.find?.(setting.name)) {
      art.setting.remove?.(setting.name)
    }
    art.setting.add?.(setting as never)
  } catch {
    // Ignore if ArtPlayer instance is tearing down or mocked without full setting API.
  }
}

function removeArtSetting(art: Artplayer | null, name: string) {
  if (!art || art.isDestroy || !art.setting) return
  try {
    if (art.setting.find?.(name)) {
      art.setting.remove?.(name)
    }
  } catch {
    // Ignore during teardown.
  }
}

/** Stable default, so an omitted prop does not re-run the subtitle effects every render. */
const NO_SUBTITLES: SubtitleTrack[] = []

/** (Re)registers a control; ArtPlayer throws on a duplicate name. */
function upsertArtControl(art: Artplayer | null, control: Parameters<Artplayer['controls']['add']>[0] & { name: string }) {
  if (!art || art.isDestroy || !art.controls) return
  removeArtControl(art, control.name)
  try {
    art.controls.add?.(control)
  } catch {
    // Instance is tearing down.
  }
}

function removeArtControl(art: Artplayer | null, name: string) {
  if (!art || art.isDestroy || !art.controls) return
  try {
    if (name in art.controls) art.controls.remove?.(name)
  } catch {
    // Not registered.
  }
}

const NO_SEGMENTS: SkipSegment[] = []

export default function VideoPlayer({
  src,
  format,
  title,
  subtitle,
  onNext,
  nextLabel,
  onPrevious,
  onClose,
  poster,
  subtitles = NO_SUBTITLES,
  subtitlesSettled = true,
  tracks,
  segments = NO_SEGMENTS,
  initialTime,
  onProgress,
  onEnded,
  onError,
}: VideoPlayerProps) {
  const tr = useT()
  const language = useLanguage()
  const carryRef = useRef<Carry | null>(null)
  const surfaceRef = useRef<HTMLDivElement>(null)
  const containerRef = useRef<HTMLDivElement>(null)
  const artRef = useRef<Artplayer | null>(null)
  const metadataRef = useRef({ title, poster })
  useEffect(() => {
    metadataRef.current = { title, poster }
    const art = artRef.current
    if (!art) return
    art.video?.setAttribute('aria-label', title)
    if (poster) {
      art.poster = poster
    }
  }, [title, poster])
  const hlsRef = useRef<Hls | null>(null)

  const onErrorRef = useRef(onError)
  const onProgressRef = useRef(onProgress)
  const onEndedRef = useRef(onEnded)
  const initialTimeRef = useRef(initialTime)

  useEffect(() => {
    onErrorRef.current = onError
  }, [onError])

  useEffect(() => {
    onProgressRef.current = onProgress
  }, [onProgress])

  useEffect(() => {
    onEndedRef.current = onEnded
  }, [onEnded])

  useEffect(() => {
    initialTimeRef.current = initialTime
  }, [initialTime])

  const [failed, setFailed] = useState<{ src: string; format: 'hls' | 'mp4'; key: PlaybackError } | null>(null)
  const activeError = failed && failed.src === src && failed.format === format ? tr(failed.key) : ''
  const [artReady, setArtReady] = useState(0)
  const [rawAudio, setAudioTracks] = useState<RawAudioTrack[]>([])
  const [currentAudioTrack, setCurrentAudioTrack] = useState(0)
  const [levels, setLevels] = useState<QualityLevelItem[]>([])
  const [currentLevel, setCurrentLevel] = useState(-1)
  const [rawSubtitles, setHlsSubtitles] = useState<RawSubtitleTrack[]>([])
  // `tr` is not passed in, but its identity changes with the language and the names do too.
  const audioTracks = useMemo(
    () =>
      rawAudio.map((track) => ({
        id: track.id,
        name: formatTrackLabel(track, track.id, 'audio'),
        lang: trackLanguage(track),
      })),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [rawAudio, tr],
  )
  const hlsSubtitles = useMemo(
    () =>
      rawSubtitles.map((track) => ({
        ...track,
        name: formatTrackLabel({ name: track.label, lang: track.lang }, track.id, 'subtitle'),
      })),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [rawSubtitles, tr],
  )
  // On-demand subtitle selection: start disabled ('') so ZERO external subtitle
  // URLs are fetched until one is chosen, by the viewer or by their preferences.
  const [selectedSubtitleKey, setSelectedSubtitleKey] = useState('')
  const [subtitleOffset, setSubtitleOffset] = useState(0)
  const [look, setLook] = useState<SubtitleLook>(readSubtitleLook)
  const [panelOpen, setPanelOpen] = useState(false)
  const [sheet, setSheet] = useState(false)
  const [ended, setEnded] = useState(false)
  const [activeSegment, setActiveSegment] = useState<SkipSegment | null>(null)
  /** Node inside ArtPlayer's root that React overlays render into, so they survive fullscreen. */
  const [host, setHost] = useState<HTMLElement | null>(null)

  const offsetRef = useRef(0)
  /** What was picked, by hand or automatically, so a playlist refresh can put it back. */
  const chosenRef = useRef<{ audio: number; level: number; subtitle: string }>({ audio: -1, level: -1, subtitle: '' })
  const applySubtitleRef = useRef<(key: string, quiet?: boolean) => void>(() => undefined)
  /** The stream's own subtitle track while ArtPlayer's layer is drawing it. */
  const embeddedRef = useRef<{ track: TextTrack; release: () => void } | null>(null)
  const onNextRef = useRef(onNext)
  const segmentsRef = useRef(segments)
  const hasNextRef = useRef(Boolean(onNext))
  /** Segments already auto-skipped this session, so a rewind shows the button instead. */
  const autoSkippedRef = useRef(new Set<string>())
  const onPreviousRef = useRef(onPrevious)
  useEffect(() => {
    onNextRef.current = onNext
    hasNextRef.current = Boolean(onNext)
    onPreviousRef.current = onPrevious
  }, [onNext, onPrevious])

  useEffect(() => {
    segmentsRef.current = segments
    const art = artRef.current
    if (!art || art.isDestroy || segments.length === 0) {
      setActiveSegment(null)
      return
    }
    const duration = Number.isFinite(art.duration) ? art.duration : 0
    setActiveSegment(findActiveSegment(segments, art.currentTime, duration))
  }, [segments])

  const skipAction = activeSegment
    ? resolveSkipAction(activeSegment, segments, artRef.current?.duration ?? 0, Boolean(onNext))
    : null

  const handleSkip = useCallback(() => {
    if (!skipAction) return
    if (skipAction.action === 'next') {
      onNextRef.current?.()
      return
    }
    const art = artRef.current
    if (!art || art.isDestroy || skipAction.target == null) return
    const duration = Number.isFinite(art.duration) && art.duration > 0 ? art.duration : Infinity
    art.currentTime = Math.max(0, Math.min(skipAction.target, duration))
  }, [skipAction])

  const applyAudioTrack = useCallback((id: number, label?: string) => {
    if (hlsRef.current) {
      hlsRef.current.audioTrack = id
    } else {
      const nativeAudio = (artRef.current?.video as (HTMLVideoElement & {
        audioTracks?: ArrayLike<{ enabled: boolean }>
      }) | undefined)?.audioTracks
      if (nativeAudio && nativeAudio.length > 0) {
        for (let i = 0; i < nativeAudio.length; i += 1) {
          nativeAudio[i].enabled = i === id
        }
      }
    }
    setCurrentAudioTrack(id)
    chosenRef.current.audio = id
    if (artRef.current && label) {
      artRef.current.notice.show = t('player.notice.audio', { label })
    }
  }, [])

  const applyQualityLevel = useCallback((index: number, label?: string) => {
    if (hlsRef.current) {
      hlsRef.current.currentLevel = index
    }
    setCurrentLevel(index)
    chosenRef.current.level = index
    if (artRef.current) {
      artRef.current.notice.show = t('player.notice.quality', {
        label: label || (index === -1 ? t('player.controls.auto') : String(index)),
      })
    }
  }, [])

  const applySubtitleSelection = useCallback(
    // Quiet for an automatic choice: its notice would cover the one about resuming.
    (key: string, quiet = false) => {
      setSelectedSubtitleKey(key)
      chosenRef.current.subtitle = key
      const art = artRef.current
      const hls = hlsRef.current
      const nativeTextTracks = art?.video?.textTracks

      embeddedRef.current?.release()
      embeddedRef.current = null
      // Clears a line left over from the previous track.
      if (art?.template?.$subtitle) art.template.$subtitle.innerHTML = ''

      const disableNativeTextTracks = () => {
        if (!nativeTextTracks) return
        for (let i = 0; i < nativeTextTracks.length; i += 1) {
          nativeTextTracks[i].mode = 'disabled'
        }
      }

      if (!key) {
        if (hls) {
          hls.subtitleTrack = -1
          hls.subtitleDisplay = false
        }
        disableNativeTextTracks()
        if (art?.subtitle) {
          art.subtitle.show = false
        }
        return
      }

      if (key.startsWith('hls:')) {
        const idx = Number(key.slice(4))
        if (art?.subtitle) {
          art.subtitle.show = false
        }
        if (hls && Number.isInteger(idx) && idx >= 0) {
          hls.subtitleTrack = idx
          // Hidden, not showing: the browser would paint cues under the control
          // bar. ArtPlayer's layer draws them instead, with the viewer's size.
          const track = Array.from(nativeTextTracks ?? []).filter(
            (t) => (t.kind === 'subtitles' || t.kind === 'captions') && t !== art?.template?.$track?.track,
          )[idx]
          hls.subtitleDisplay = !track
          if (art?.subtitle && track) {
            const draw = () => {
              for (const cue of Array.from(track.activeCues ?? []) as VTTCue[]) cue.text = sanitizeCueText(cue.text)
              // Typed as taking an option; the implementation takes none.
              if (track.activeCues) art.subtitle.update(undefined as never)
            }
            track.addEventListener('cuechange', draw)
            embeddedRef.current = { track, release: () => track.removeEventListener('cuechange', draw) }
            art.subtitle.show = true
          }
        } else if (nativeTextTracks && Number.isInteger(idx) && idx >= 0) {
          for (let i = 0; i < nativeTextTracks.length; i += 1) {
            nativeTextTracks[i].mode = i === idx ? 'showing' : 'disabled'
          }
        }
        const match = hlsSubtitles.find((t) => t.id === idx)
        if (art && match && !quiet) {
          art.notice.show = t('player.notice.subtitle', { label: match.name })
        }
        return
      }

      const track = subtitles.find((t) => t.id === key)
      if (!track) return
      if (hls) {
        hls.subtitleTrack = -1
        hls.subtitleDisplay = false
      }
      disableNativeTextTracks()
      if (art?.subtitle) {
        void art.subtitle.switch(track.url, { name: track.label, type: 'vtt' })
        art.subtitle.show = true
        if (!quiet) art.notice.show = t('player.notice.subtitle', { label: track.label })
      }
    },
    [hlsSubtitles, subtitles],
  )

  const applySubtitleOffset = useCallback((offset: number) => {
    offsetRef.current = offset
    setSubtitleOffset(offset)
    if (artRef.current) {
      artRef.current.subtitleOffset = offset
      const sign = offset > 0 ? '+' : ''
      artRef.current.notice.show = t('player.notice.subtitleOffset', {
        value: `${sign}${formatNumber(offset, { minimumFractionDigits: 1 })}`,
      })
    }
  }, [])

  const applyLook = useCallback((next: SubtitleLook) => {
    setLook(next)
    writeSubtitleLook(next)
  }, [])

  useEffect(() => {
    applySubtitleRef.current = applySubtitleSelection
  }, [applySubtitleSelection])

  const [session] = useState(
    () =>
      new TrackSession({
        audio: (id) => applyAudioTrack(id),
        subtitle: (key) => applySubtitleRef.current(key, true),
      }),
  )
  // After the effect above: a choice made here is applied with these subtitles.
  useEffect(() => session.setExternal(subtitles, subtitlesSettled), [session, subtitles, subtitlesSettled])
  useEffect(() => session.setSetup(tracks ?? null), [session, tracks])

  const pickAudio = useCallback(
    (id: number, label: string) => {
      applyAudioTrack(id, label)
      session.pickAudio(id)
    },
    [applyAudioTrack, session],
  )
  const pickSubtitle = useCallback(
    (key: string) => {
      applySubtitleSelection(key)
      session.pickSubtitle(key)
    },
    [applySubtitleSelection, session],
  )

  // Reset selected external subtitle if the available list changes and drops it.
  useEffect(() => {
    if (
      selectedSubtitleKey &&
      !selectedSubtitleKey.startsWith('hls:') &&
      !subtitles.some((t) => t.id === selectedSubtitleKey)
    ) {
      setSelectedSubtitleKey('')
      if (artRef.current?.subtitle) {
        artRef.current.subtitle.show = false
      }
    }
  }, [subtitles, selectedSubtitleKey])

  // Main ArtPlayer + hls.js lifecycle effect.
  useEffect(() => {
    // Set when only the language changed: same stream, so the choices stand.
    const restore = carryRef.current?.src === src && carryRef.current.format === format ? carryRef.current : null
    carryRef.current = null
    if (!restore) {
      setAudioTracks([])
      setCurrentAudioTrack(0)
      setLevels([])
      setCurrentLevel(-1)
      setHlsSubtitles([])
      setSelectedSubtitleKey('')
      offsetRef.current = 0
      chosenRef.current = { audio: -1, level: -1, subtitle: '' }
      setSubtitleOffset(0)
      setEnded(false)
    }
    session.restart(Boolean(restore))
    embeddedRef.current?.release()
    embeddedRef.current = null
    setPanelOpen(false)

    const containerEl = containerRef.current
    if (!containerEl) return

    let cancelled = false
    let art: Artplayer | null = null
    let hls: Hls | null = null
    let resumed = Boolean(restore)
    let restored = false
    const startAt = () => restore?.position || initialTimeRef.current
    let lastReportedAt = 0
    let lastReportedPos = -1

    const reportError = (key: PlaybackError) => {
      if (cancelled) return
      setFailed({ src, format, key })
      onErrorRef.current?.(t(key))
    }

    let streamAudio: RawAudioTrack[] = []
    let streamSubtitles: RawSubtitleTrack[] = []
    /** Tells the session what the stream has, once this round of track events is over. */
    const announceTracks = (playing: () => number) => {
      window.setTimeout(() => {
        if (cancelled) return
        session.setStream(streamAudio.map(audioFacts), streamSubtitles.map(subtitleFacts), playing())
      }, 0)
    }

    /** After a rebuild, once the new player knows its tracks. */
    const restorePlayer = () => {
      if (!restore || restored || cancelled || !art || art.isDestroy) return
      restored = true
      const video = art.video
      if (video) {
        const seek = () => {
          if (restore.position > 0 && Math.abs(video.currentTime - restore.position) > 1) {
            video.currentTime = restore.position
          }
        }
        // Earlier, hls.js would start there and skip the segment that sets the clock.
        if (hlsRef.current && !restore.live && video.readyState === 0) {
          video.addEventListener('loadedmetadata', seek, { once: true })
        } else seek()
        video.volume = restore.volume
        video.muted = restore.muted
        video.playbackRate = restore.rate
      }
      const chosen = chosenRef.current
      if (chosen.level >= 0 && hlsRef.current) hlsRef.current.currentLevel = chosen.level
      if (chosen.audio >= 0) applyAudioTrack(chosen.audio)
      if (chosen.subtitle) applySubtitleRef.current(chosen.subtitle)
    }

    const emitProgress = (force = false) => {
      if (!art || art.isDestroy) return
      const pos = art.currentTime
      const dur = art.duration
      if (!Number.isFinite(pos) || pos <= 0 || !Number.isFinite(dur) || dur <= 0) return
      const now = Date.now()
      if (!force && now - lastReportedAt < 15000) return
      if (!force && Math.abs(pos - lastReportedPos) < 1) return
      lastReportedAt = now
      lastReportedPos = pos
      onProgressRef.current?.(pos, dur)
    }

    const tryResume = () => {
      if (resumed || !art || art.isDestroy) return
      const target = initialTimeRef.current
      if (typeof target !== 'number' || !Number.isFinite(target) || target <= 5) return
      const dur = art.duration
      if (Number.isFinite(dur) && dur > 0 && target >= dur - 10) return
      resumed = true
      art.currentTime = target
      if (art.notice) {
        art.notice.show = t('player.notice.resumed', { time: formatClock(target) })
      }
    }

    void (async () => {
      const nativeHls = format === 'hls' && hasNativeHLS()
      if (format === 'hls' && !nativeHls && typeof window.MediaSource === 'undefined') {
        reportError('player.error.hlsUnsupported')
        return
      }

      let ArtplayerCtor: typeof Artplayer
      try {
        const mod = await import('artplayer')
        ArtplayerCtor = mod.default
      } catch (err) {
        if (cancelled) return
        console.error('ArtPlayer yüklenemedi', err)
        reportError('player.error.loadFailed')
        return
      }
      if (cancelled) return

      // Disable ArtPlayer's built-in mobile double-tap so our strict 3-zone
      // double-tap gesture handler has exclusive, conflict-free control.
      try {
        ArtplayerCtor.MOBILE_DBCLICK_PLAY = false
        ArtplayerCtor.LOG_VERSION = false
        // ArtPlayer sizes the settings panel in JS from these.
        ArtplayerCtor.SETTING_ITEM_HEIGHT = 46
        ArtplayerCtor.SETTING_WIDTH = 290
        ArtplayerCtor.SETTING_ITEM_WIDTH = 240
      } catch {
        // Ignore on frozen mock constructors.
      }

      const instance = new ArtplayerCtor({
        container: containerEl,
        url: src,
        type: format === 'hls' ? 'm3u8' : '',
        poster: metadataRef.current.poster || '',
        volume: 1,
        // Choosing a source is the play gesture; a browser that still objects
        // simply leaves the poster and the play button up.
        autoplay: !restore?.paused,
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
        customType: {
          m3u8: async (video: HTMLVideoElement, url: string, artInstance: Artplayer) => {
            const attachNativeHls = () => {
              video.src = url
              const syncNativeTracks = () => {
                if (cancelled) return
                let playing = -1
                const nativeAudio = (video as HTMLVideoElement & {
                  audioTracks?: ArrayLike<{ label?: string; language?: string; enabled?: boolean }>
                }).audioTracks
                if (nativeAudio && nativeAudio.length > 0) {
                  const list: RawAudioTrack[] = []
                  playing = 0
                  for (let i = 0; i < nativeAudio.length; i += 1) {
                    const t = nativeAudio[i]
                    list.push({ id: i, name: t.label, lang: t.language })
                    if (t.enabled) playing = i
                  }
                  streamAudio = list
                  setAudioTracks(list)
                  setCurrentAudioTrack(playing)
                }
                const nativeSubs = video.textTracks
                if (nativeSubs && nativeSubs.length > 0) {
                  const list: RawSubtitleTrack[] = []
                  for (let i = 0; i < nativeSubs.length; i += 1) {
                    const t = nativeSubs[i]
                    if (t.kind === 'metadata' || t.kind === 'chapters') continue
                    // A track that arrives late must not switch off the one being shown.
                    if (chosenRef.current.subtitle !== `hls:${i}`) t.mode = 'disabled'
                    list.push({ id: i, lang: t.language, label: t.label })
                  }
                  streamSubtitles = list
                  setHlsSubtitles(list)
                }
                // Before the metadata the lists are still incomplete.
                if (video.readyState > 0) announceTracks(() => playing)
              }
              video.addEventListener('loadedmetadata', syncNativeTracks)
              video.textTracks?.addEventListener?.('addtrack', syncNativeTracks)
            }

            if (typeof window.MediaSource === 'undefined') {
              if (hasNativeHLS(video)) {
                attachNativeHls()
                return
              }
              reportError('player.error.hlsUnsupported')
              return
            }

            try {
              const { default: HlsCtor } = await import('hls.js')
              if (cancelled || artInstance.isDestroy) return
              if (!HlsCtor.isSupported()) {
                if (hasNativeHLS(video)) {
                  attachNativeHls()
                  return
                }
                reportError('player.error.hlsUnsupported')
                return
              }

              const from = startAt()
              const initialResume =
                typeof from === 'number' && Number.isFinite(from) && (restore ? from > 0 : from > 5) ? from : -1
              // hls.js sets its clock by the first segment it loads: where that segment
              // starts according to the playlist. Playlists round their durations, so
              // half-way through a film that is off by the summed error (up to seconds),
              // and external subtitles with it. Only the first segment has no error:
              // load it, then seek (`tryResume` and `restorePlayer`, on loadedmetadata).
              const hlsInstance = new HlsCtor(
                initialResume > 0
                  ? { ...HLS_CONFIG, startPosition: restore?.live ? initialResume : 0 }
                  : { ...HLS_CONFIG },
              )
              hls = hlsInstance
              hlsRef.current = hlsInstance
              artInstance.hls = hlsInstance

              let networkRetries = 0
              let mediaRetries = 0
              let throttledRetries = 0
              let refreshedAt = 0
              let refreshing = false
              let refreshPending = false
              let refreshAbort: AbortController | null = null
              let resumeAt = 0
              let wasPlaying = false
              let wasLive = false
              /** Runs once the first segment after a refresh has set the clock. */
              let onClockSet: (() => void) | null = null

              // Re-signs and re-resolves the playlist in place when a signed URL expires
              // (e.g. a tab left paused past the 4-hour TTL) or an upstream CDN token
              // expires mid-film. Pre-warms /api/stream/play BEFORE calling loadSource so
              // the existing MediaSource buffer stays on screen (no multi-second black
              // screen while the provider re-resolves). The new load starts at the first
              // segment, which sets the clock (see above), and then seeks to the playhead.
              const refreshSource = (): boolean => {
                const now = Date.now()
                if (refreshPending || now - refreshedAt < 60_000) return false
                refreshedAt = now
                refreshPending = true
                hlsInstance.stopLoad()

                const reloadAtCurrentTime = () => {
                  refreshPending = false
                  if (cancelled || artInstance.isDestroy || hlsRef.current !== hlsInstance) return
                  refreshing = true
                  resumeAt = Number.isFinite(video.currentTime) ? video.currentTime : 0
                  wasPlaying = !video.paused
                  wasLive = isLive(hlsInstance)
                  onClockSet = null
                  if (hlsInstance.config) {
                    hlsInstance.config.startPosition = wasLive ? resumeAt : 0
                  }
                  hlsInstance.loadSource(url)
                }

                if (typeof fetch !== 'function') {
                  reloadAtCurrentTime()
                  return true
                }

                refreshAbort?.abort()
                const controller = new AbortController()
                refreshAbort = controller
                void fetch(url, { credentials: 'same-origin', signal: controller.signal })
                  .catch(() => undefined)
                  .finally(() => {
                    if (refreshAbort === controller) refreshAbort = null
                    reloadAtCurrentTime()
                  })
                return true
              }

              // hls.js exposes audioTrack and subtitleTrack as 0-based array indices,
              // whereas media.id is a shared incrementing counter across AUDIO and
              // SUBTITLES in parseMasterPlaylistMedia (e.g. subtitles get id 2,3,4).
              // Always index by array position `idx` so track selection never goes out of bounds.
              const syncAudioTracks = (tracks: Array<{ id?: number; name?: string; lang?: string }> | undefined) => {
                if (cancelled || !tracks) return
                const list = tracks.map((track, idx) => ({ id: idx, name: track.name, lang: track.lang }))
                streamAudio = list
                setAudioTracks(list)
                const activeIdx =
                  typeof hlsInstance.audioTrack === 'number' &&
                  hlsInstance.audioTrack >= 0 &&
                  hlsInstance.audioTrack < list.length
                    ? hlsInstance.audioTrack
                    : 0
                setCurrentAudioTrack(activeIdx)
              }

              const syncSubtitleTracks = (
                tracks: Array<{ id?: number; name?: string; lang?: string; forced?: boolean }> | undefined,
              ) => {
                if (cancelled || !tracks) return
                const list = tracks.map((track, idx) => ({
                  id: idx,
                  lang: track.lang,
                  label: track.name,
                  forced: track.forced,
                }))
                streamSubtitles = list
                setHlsSubtitles(list)
              }

              hlsInstance.on(HlsCtor.Events.ERROR, (_event, data) => {
                if (cancelled) return
                const status = (data as { response?: { code?: number } } | undefined)?.response?.code
                // Checked before `fatal`: hls.js may first try another level, and
                // every level carries the same expired signature. While a background
                // pre-warm is already in flight, ignore duplicate stale errors.
                if (status === 403 && (refreshPending || refreshSource())) return
                if (refreshPending) return
                if (!data?.fatal) return
                const errorTypes = HlsCtor.ErrorTypes
                // Our own rate limiter answered 429. hls.js does not retry a 4xx
                // either, so wait out the one-second window and carry on.
                if (status === 429 && throttledRetries < 5) {
                  throttledRetries += 1
                  window.setTimeout(() => {
                    if (!cancelled && !artInstance.isDestroy) hlsInstance.startLoad()
                  }, 1500 * throttledRetries)
                  return
                }
                if (errorTypes?.NETWORK_ERROR && data.type === errorTypes.NETWORK_ERROR && networkRetries < 3) {
                  networkRetries += 1
                  hlsInstance.startLoad()
                  if (artInstance.notice) {
                    artInstance.notice.show = t('player.notice.reconnecting')
                  }
                  return
                }
                // Persistent upstream 502 (e.g. an upstream CDN token expired mid-film):
                // re-resolve a fresh playlist once before giving up.
                if (errorTypes?.NETWORK_ERROR && data.type === errorTypes.NETWORK_ERROR && status === 502 && refreshSource()) {
                  if (artInstance.notice) {
                    artInstance.notice.show = t('player.notice.reconnecting')
                  }
                  return
                }
                if (errorTypes?.MEDIA_ERROR && data.type === errorTypes.MEDIA_ERROR && mediaRetries < 2) {
                  mediaRetries += 1
                  hlsInstance.recoverMediaError()
                  if (artInstance.notice) {
                    artInstance.notice.show = t('player.notice.recovering')
                  }
                  return
                }
                refreshing = false
                reportError('player.error.playbackFailed')
              })

              if (HlsCtor.Events.FRAG_LOADED) {
                hlsInstance.on(HlsCtor.Events.FRAG_LOADED, () => {
                  networkRetries = 0
                  mediaRetries = 0
                  throttledRetries = 0
                })
              }

              if (HlsCtor.Events.INIT_PTS_FOUND) {
                hlsInstance.on(HlsCtor.Events.INIT_PTS_FOUND, () => {
                  const run = onClockSet
                  onClockSet = null
                  if (!cancelled) run?.()
                })
              }

              if (HlsCtor.Events.MANIFEST_PARSED) {
                hlsInstance.on(HlsCtor.Events.MANIFEST_PARSED, (_event, data) => {
                  if (cancelled) return
                  const parsedLevels = (data?.levels ?? []).map((lvl, idx) => ({
                    index: idx,
                    height: lvl.height,
                    name: lvl.name,
                  }))
                  setLevels(parsedLevels)
                  if (refreshing) {
                    // Same playlist, fresh signatures: put back what was chosen.
                    refreshing = false
                    // loadSource rebuilds the MediaSource, which drops the playhead
                    // to 0; startPosition alone is not honoured on that path.
                    hlsInstance.startLoad(wasLive ? resumeAt : 0)
                    const restorePlayback = () => {
                      if (cancelled || artInstance.isDestroy) return
                      if (Math.abs(video.currentTime - resumeAt) > 1) video.currentTime = resumeAt
                      if (wasPlaying && video.paused) {
                        void video.play?.().catch(() => undefined)
                      }
                    }
                    const restoreWhenReady = () => {
                      if (video.readyState > 0) restorePlayback()
                      else video.addEventListener('loadedmetadata', restorePlayback, { once: true })
                    }
                    if (wasLive) restoreWhenReady()
                    else onClockSet = restoreWhenReady
                    const chosen = chosenRef.current
                    if (chosen.level >= 0 && chosen.level < parsedLevels.length) hlsInstance.currentLevel = chosen.level
                    if (chosen.audio >= 0) hlsInstance.audioTrack = chosen.audio
                    hlsInstance.subtitleTrack = -1
                    hlsInstance.subtitleDisplay = false
                    if (chosen.subtitle.startsWith('hls:')) {
                      const key = chosen.subtitle
                      // After the tracks are re-announced, so the index exists.
                      window.setTimeout(() => !cancelled && applySubtitleRef.current(key), 0)
                    }
                    return
                  }
                  setCurrentLevel(restore ? chosenRef.current.level : -1)
                  const parsedAudio =
                    Array.isArray(hlsInstance.audioTracks) && hlsInstance.audioTracks.length > 0
                      ? hlsInstance.audioTracks
                      : data?.audioTracks
                  if (Array.isArray(parsedAudio) && parsedAudio.length > 0) {
                    syncAudioTracks(parsedAudio)
                  }
                  const parsedSubs =
                    Array.isArray(hlsInstance.subtitleTracks) && hlsInstance.subtitleTracks.length > 0
                      ? hlsInstance.subtitleTracks
                      : data?.subtitleTracks
                  if (Array.isArray(parsedSubs) && parsedSubs.length > 0) {
                    syncSubtitleTracks(parsedSubs)
                  }
                  // Keep built-in HLS subtitles off by default so subtitles always start at Kapalı.
                  hlsInstance.subtitleTrack = -1
                  hlsInstance.subtitleDisplay = false
                  // After the tracks are announced, so the chosen ones exist.
                  if (restore) window.setTimeout(restorePlayer, 0)
                  announceTracks(() => hlsInstance.audioTrack)
                })
              }

              if (HlsCtor.Events.AUDIO_TRACKS_UPDATED) {
                hlsInstance.on(HlsCtor.Events.AUDIO_TRACKS_UPDATED, (_event, data) => {
                  syncAudioTracks(data?.audioTracks ?? hlsInstance.audioTracks)
                  if (cancelled) return
                  // hls.js picks its own default only after this event, and only
                  // when none is set: choosing now loads a single audio track.
                  session.setAudio(streamAudio.map(audioFacts))
                  announceTracks(() => hlsInstance.audioTrack)
                })
              }

              if (HlsCtor.Events.AUDIO_TRACK_SWITCHED) {
                hlsInstance.on(HlsCtor.Events.AUDIO_TRACK_SWITCHED, (_event, data) => {
                  if (!cancelled && typeof data?.id === 'number' && data.id >= 0) {
                    setCurrentAudioTrack(data.id)
                    session.audioStarted(data.id)
                  }
                })
              }

              if (HlsCtor.Events.SUBTITLE_TRACKS_UPDATED) {
                hlsInstance.on(HlsCtor.Events.SUBTITLE_TRACKS_UPDATED, (_event, data) => {
                  syncSubtitleTracks(data?.subtitleTracks ?? hlsInstance.subtitleTracks)
                  announceTracks(() => hlsInstance.audioTrack)
                })
              }

              // Attach media before loading source so SubtitleTrackController
              // and AudioTrackController have <video> ready on MANIFEST_PARSED.
              hlsInstance.attachMedia(video)
              hlsInstance.loadSource(url)

              artInstance.once('destroy', () => {
                refreshAbort?.abort()
                refreshAbort = null
                if (hlsRef.current === hlsInstance) hlsRef.current = null
                hlsInstance.destroy()
              })
            } catch (err) {
              if (cancelled) return
              console.error('hls.js yüklenemedi', err)
              reportError('player.error.loadFailed')
            }
          },
        },
      })

      art = instance
      artRef.current = instance
      setArtReady((n) => n + 1)

      const rootEl = instance.template?.$player ?? containerEl
      rootEl.classList.add('gmv-art')
      // ArtPlayer's own controls are bare divs: give them the role, the tab stop
      // and the keys of the buttons they are drawn as.
      for (const control of rootEl.querySelectorAll<HTMLElement>(BUILT_IN_CONTROLS)) {
        control.setAttribute('role', 'button')
        control.tabIndex = 0
        control.addEventListener('keydown', (event) => {
          if (event.target !== control || (event.key !== 'Enter' && event.key !== ' ')) return
          event.preventDefault()
          // The document hotkey would toggle playback as well.
          event.stopPropagation()
          control.click()
        })
      }
      for (const label of rootEl.querySelectorAll<HTMLElement>('.art-info-title')) {
        const key = INFO_LABELS[label.textContent?.trim() as keyof typeof INFO_LABELS]
        if (key) label.textContent = t(key)
      }
      const hostEl = document.createElement('div')
      hostEl.className = 'gmv-host'
      rootEl.appendChild(hostEl)
      setHost(hostEl)

      if (instance.video) {
        instance.video.setAttribute('aria-label', metadataRef.current.title)
        instance.video.setAttribute('playsinline', '')
      }
      if (instance.subtitle) {
        instance.subtitle.show = false
        // ArtPlayer reads cues from `video.textTracks[0]`. When the stream carries
        // its own subtitles hls.js owns that slot, and addon subtitles would load
        // but never be drawn. Point it at the track ArtPlayer itself created.
        Object.defineProperty(instance.subtitle, 'textTrack', {
          configurable: true,
          get: () => embeddedRef.current?.track ?? instance.template?.$track?.track ?? instance.video?.textTracks?.[0],
        })
      }
      // The offset lives on the track element, so a newly loaded one starts at 0.
      instance.on('subtitleLoad', () => {
        if (offsetRef.current !== 0) instance.subtitleOffset = offsetRef.current
      })

      instance.on('ready', tryResume)
      instance.on('video:loadedmetadata', tryResume)
      // hls.js restores from its manifest instead; native tracks exist one tick later.
      instance.on('video:loadedmetadata', () => {
        if (!hlsRef.current) window.setTimeout(restorePlayer, 0)
        // A plain file: its tracks are not exposed, external subtitles still apply.
        if (format === 'mp4') announceTracks(() => -1)
      })
      instance.on('setting', (state) => {
        if (state) setPanelOpen(false)
      })
      instance.on('video:playing', () => setEnded(false))
      const syncSegment = () => {
        const list = segmentsRef.current
        if (list.length === 0) {
          setActiveSegment((prev) => (prev === null ? prev : null))
          return
        }
        const duration = Number.isFinite(instance.duration) ? instance.duration : 0
        const seg = findActiveSegment(list, instance.currentTime, duration)
        if (seg && !autoSkippedRef.current.has(`${seg.type}:${seg.start}`) && shouldAutoSkip(seg, readSkipPrefs())) {
          autoSkippedRef.current.add(`${seg.type}:${seg.start}`)
          const act = resolveSkipAction(seg, list, duration, hasNextRef.current)
          if (act.action === 'seek' && act.target != null) {
            instance.currentTime = duration > 0 ? Math.min(act.target, duration) : act.target
          } else if (act.action === 'next') {
            onNextRef.current?.()
          }
          return
        }
        setActiveSegment((prev) => (prev === seg ? prev : seg))
      }
      instance.on('video:timeupdate', () => {
        emitProgress(false)
        syncSegment()
      })
      instance.on('video:seeked', syncSegment)
      instance.on('video:pause', () => emitProgress(true))
      instance.on('video:ended', () => {
        emitProgress(true)
        setEnded(true)
        onEndedRef.current?.()
      })
      let nativeRefreshedAt = 0
      instance.on('video:error', () => {
        // hls.js handles its own fatal/recoverable errors via Hls.Events.ERROR.
        if (hlsRef.current) return
        // Safari's own HLS hits the same signed playlist TTL. switchUrl keeps
        // the position; the extra parameter is what makes it a new URL.
        if (format === 'hls' && Date.now() - nativeRefreshedAt > 60_000) {
          nativeRefreshedAt = Date.now()
          void instance.switchUrl(`${src}${src.includes('?') ? '&' : '?'}r=${Date.now()}`).catch(() => {
            reportError('player.error.playbackFailed')
          })
          return
        }
        reportError('player.error.playbackFailed')
      })
    })()

    return () => {
      cancelled = true
      emitProgress(true)
      // Kept for a rebuild of the same stream; a new src or format ignores it.
      const video = art?.video
      carryRef.current =
        art && video
          ? {
              src,
              format,
              position: art.currentTime || restore?.position || 0,
              // Not yet started counts as playing: autoplay was still to come.
              paused: video.paused && art.currentTime > 0,
              volume: video.volume,
              muted: video.muted,
              rate: video.playbackRate,
              live: isLive(hlsRef.current),
            }
          : restore
      const hlsToDestroy = hlsRef.current ?? hls
      hlsRef.current = null
      hls = null
      const artToDestroy = artRef.current ?? art
      artRef.current = null
      art = null
      setHost(null)
      if (artToDestroy && !artToDestroy.isDestroy) {
        artToDestroy.destroy(true)
      }
      // Also explicitly destroy hls if ArtPlayer's destroy event did not run it.
      if (hlsToDestroy) {
        try {
          hlsToDestroy.destroy()
        } catch {
          // Already destroyed by ArtPlayer's destroy hook.
        }
      }
    }
  }, [src, format, language, applyAudioTrack, session])

  // Sync ArtPlayer Settings menu for Quality (`Kalite`).
  useEffect(() => {
    const art = artRef.current
    if (!art || art.isDestroy) return
    if (levels.length <= 1) {
      removeArtSetting(art, 'hls-quality')
      return
    }
    const active = levels.find((l) => l.index === currentLevel)
    upsertArtSetting(art, {
      name: 'hls-quality',
      html: tr('player.controls.quality'),
      tooltip: currentLevel !== -1 && active ? levelLabel(active) : tr('player.controls.auto'),
      selector: [
        { html: tr('player.controls.auto'), default: currentLevel === -1, levelIndex: -1 },
        ...levels.map((lvl) => ({
          html: levelLabel(lvl),
          default: lvl.index === currentLevel,
          levelIndex: lvl.index,
        })),
      ],
      onSelect(item: { levelIndex?: number; html: string }) {
        if (typeof item.levelIndex === 'number') {
          applyQualityLevel(item.levelIndex, item.html)
        }
        return item.html
      },
    })
  }, [artReady, levels, currentLevel, applyQualityLevel, tr])

  // Our controls in ArtPlayer's bar. Audio and subtitles share one panel instead
  // of ArtPlayer's settings list: forty subtitle rows need grouping by language.
  useEffect(() => {
    const art = artRef.current
    upsertArtControl(art, {
      name: 'seek-back',
      position: 'left',
      index: 12,
      tooltip: tr('player.controls.seekBack'),
      html: controlButton(tr('player.controls.seekBack'), PLAYER_ICONS.back),
      click() {
        if (art) art.currentTime = Math.max(0, art.currentTime - 10)
      },
    })
    upsertArtControl(art, {
      name: 'seek-forward',
      position: 'left',
      index: 14,
      tooltip: tr('player.controls.seekForward'),
      html: controlButton(tr('player.controls.seekForward'), PLAYER_ICONS.forward),
      click() {
        if (art) art.currentTime = Math.min(art.duration || Infinity, art.currentTime + 10)
      },
    })
    upsertArtControl(art, {
      name: 'tracks',
      position: 'right',
      index: 20,
      tooltip: tr('player.controls.tracks'),
      html: controlButton(tr('player.controls.tracks'), PLAYER_ICONS.tracks),
      click() {
        if (art?.setting) art.setting.show = false
        // A phone's inline player is ~220px tall: the panel would not fit inside
        // it, so there it opens as a sheet over the page. Fullscreen has room and
        // also hides everything outside ArtPlayer's root.
        const root = art?.template?.$player
        setSheet(Boolean(root && root.clientWidth < 640 && !art?.fullscreen && !art?.fullscreenWeb))
        setPanelOpen((open) => !open)
      },
    })
  }, [artReady, tr])

  const hasPrevious = Boolean(onPrevious)
  const hasNext = Boolean(onNext)
  useEffect(() => {
    const art = artRef.current
    if (hasPrevious) {
      upsertArtControl(art, {
        name: 'episode-previous',
        position: 'right',
        index: 8,
        tooltip: tr('player.controls.previousEpisode'),
        html: controlButton(tr('player.controls.previousEpisode'), PLAYER_ICONS.previous),
        click: () => onPreviousRef.current?.(),
      })
    } else removeArtControl(art, 'episode-previous')
    if (hasNext) {
      upsertArtControl(art, {
        name: 'episode-next',
        position: 'right',
        index: 10,
        tooltip: tr('player.controls.nextEpisode'),
        html: controlButton(tr('player.controls.nextEpisode'), PLAYER_ICONS.next),
        click: () => onNextRef.current?.(),
      })
    } else removeArtControl(art, 'episode-next')
  }, [artReady, hasNext, hasPrevious, tr])

  // Mirrors the panel and the subtitle look onto ArtPlayer's own root.
  useEffect(() => {
    const root = host?.parentElement
    if (!root) return
    root.dataset.subSize = look.size
    root.dataset.subBg = look.background
    root.dataset.ended = String(ended)
    root.querySelector('.art-control-tracks .gmv-btn')?.setAttribute('aria-expanded', String(panelOpen))
  }, [host, look, panelOpen, ended])

  useEffect(() => {
    const root = host?.parentElement
    if (!root || !panelOpen) return
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Element
      if (!target.closest('.gmv-tracks, .art-control-tracks')) setPanelOpen(false)
    }
    root.addEventListener('pointerdown', onPointerDown)
    return () => root.removeEventListener('pointerdown', onPointerDown)
  }, [host, panelOpen])

  const closePanel = useCallback(() => {
    setPanelOpen(false)
    host?.parentElement?.querySelector<HTMLElement>('.art-control-tracks .gmv-btn')?.focus({ preventScroll: true })
  }, [host])

  useTouchGestures(surfaceRef, artRef, activeError)

  if (activeError) {
    return (
      <div className="flex h-full min-h-48 items-center justify-center bg-black p-6 text-center text-destructive" role="alert">
        {activeError}
      </div>
    )
  }

  const trackPanel = (
    <TrackPanel
    audioTracks={audioTracks}
    currentAudioTrack={currentAudioTrack}
    onAudio={pickAudio}
    embedded={hlsSubtitles}
    external={subtitles}
    selectedSubtitle={selectedSubtitleKey}
    onSubtitle={pickSubtitle}
    canShift={!selectedSubtitleKey.startsWith('hls:')}
    offset={subtitleOffset}
    onOffset={applySubtitleOffset}
    look={look}
    onLook={applyLook}
    onClose={closePanel}
  />
  )

  return (
    <div className="h-full w-full overflow-hidden bg-black" data-player-src={src}>
      <div ref={surfaceRef} data-testid="video-player-surface" className="relative h-full w-full bg-black">
        <div ref={containerRef} className="h-full w-full" />
      </div>

      {host &&
        createPortal(
          <>
            <div className="gmv-topbar">
              {onClose && (
                <button type="button" onClick={onClose} aria-label={tr('player.controls.closePlayer')}>
                  <ChevronLeft size={24} style={{ fill: 'none' }} aria-hidden="true" />
                </button>
              )}
              <div className="min-w-0">
                <div className="gmv-topbar-title">{title}</div>
                {subtitle && <div className="gmv-topbar-sub">{subtitle}</div>}
              </div>
            </div>

            {panelOpen && !sheet && trackPanel}

            {skipAction && !panelOpen && !ended && (
              <button type="button" className="gmv-skip" onClick={handleSkip}>
                {skipAction.label}
              </button>
            )}

            {ended && onNext && !panelOpen && (
              <div className="gmv-next" role="status">
                <p>
                  {tr('player.ended.upNext')}
                  {nextLabel && <strong>{nextLabel}</strong>}
                </p>
                <div>
                  <button type="button" onClick={onNext}>
                    {tr('player.ended.openNext')}
                  </button>
                  <button type="button" onClick={() => setEnded(false)}>
                    {tr('player.ended.close')}
                  </button>
                </div>
              </div>
            )}
          </>,
          host,
        )}

      {panelOpen &&
        sheet &&
        createPortal(
          <div className="gmv-sheet" onClick={(event) => event.target === event.currentTarget && closePanel()}>
            {trackPanel}
          </div>,
          document.body,
        )}
    </div>
  )
}
