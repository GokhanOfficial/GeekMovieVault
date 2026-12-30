import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { ChevronLeft } from 'lucide-react'
import type Artplayer from 'artplayer'
import type Hls from 'hls.js'
import type { SkipSegment, SubtitleTrack } from '../../api/media'
import type { DownloadSubtitle } from '../../lib/stream'
import { t } from '../../i18n/core'
import { formatNumber } from '../../i18n/format'
import { useLanguage, useT } from '../../i18n/react'
import { pauseUnfinishedImages } from '../../lib/cancelImage'
import TrackPanel from './player/TrackPanel'
import { artOptions } from './player/artOptions'
import { BUILT_IN_CONTROLS, INFO_LABELS } from './player/artText'
import { removeArtControl, removeArtSetting, upsertArtControl, upsertArtSetting } from './player/artUpsert'
import { formatClock, hasNativeHLS, sanitizeCueText } from './player/helpers'
import { attachHlsEngine, type HlsEngineContext } from './player/hlsEngine'
import {
  audioFacts,
  isLive,
  subtitleFacts,
  type Carry,
  type PlaybackError,
  type QualityLevelItem,
  type RawAudioTrack,
  type RawSubtitleTrack,
} from './player/streamTypes'
import { findActiveSegment, readSkipPrefs, resolveSkipAction, shouldAutoSkip } from './player/skipSegments'
import { PLAYER_ICONS, controlButton } from './player/icons'
import { useTouchGestures } from './player/useTouchGestures'
import { TrackSession, type TrackSetup } from './player/trackSession'
import {
  formatTrackLabel,
  readSubtitleLook,
  trackLanguage,
  writeSubtitleLook,
  type SubtitleLook,
} from './player/tracks'

// Callers and tests import these from here.
export { HLS_CONFIG } from './player/hlsConfig'
export { sanitizeVttText } from './player/helpers'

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
  /** Includes automatic selections. Embedded tracks and subtitles off both report null. */
  onExternalSubtitle?: (subtitle: DownloadSubtitle | null) => void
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

const levelLabel = (level: QualityLevelItem) =>
  level.height ? `${level.height}p` : level.name || t('player.levelNumber', { number: level.index + 1 })

/** Stable default, so an omitted prop does not re-run the subtitle effects every render. */
const NO_SUBTITLES: SubtitleTrack[] = []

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
  onExternalSubtitle,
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
  const externalId = subtitles.find((track) => track.id === selectedSubtitleKey)?.id
  useEffect(() => {
    onExternalSubtitle?.(externalId ? { id: externalId, offset: subtitleOffset } : null)
  }, [externalId, subtitleOffset, onExternalSubtitle])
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

    // Yield slow-link bandwidth to playback startup and buffering so stills and cast
    // photos on the page behind the player do not delay the first video frame.
    let playbackHold: (() => void) | null = null
    const releasePlaybackHold = () => {
      playbackHold?.()
      playbackHold = null
    }
    const acquirePlaybackHold = (maxMs = 10_000) => {
      if (cancelled || playbackHold) return
      let expired = false
      let hold: (() => void) | null = null
      hold = pauseUnfinishedImages(maxMs, {
        onExpire: () => {
          expired = true
          if (playbackHold === hold) playbackHold = null
        },
      })
      playbackHold = expired ? null : hold
    }
    acquirePlaybackHold(20_000)

    const reportError = (key: PlaybackError) => {
      releasePlaybackHold()
      if (cancelled) return
      setFailed({ src, format, key })
      onErrorRef.current?.(t(key))
    }

    const stream: HlsEngineContext['stream'] = { audio: [], subtitles: [] }
    /** Tells the session what the stream has, once this round of track events is over. */
    const announceTracks = (playing: () => number) => {
      window.setTimeout(() => {
        if (cancelled) return
        session.setStream(stream.audio.map(audioFacts), stream.subtitles.map(subtitleFacts), playing())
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

    const engine: HlsEngineContext = {
      isCancelled: () => cancelled,
      restore,
      startAt,
      reportError,
      stream,
      announceTracks,
      restorePlayer,
      onEngine: (instance) => {
        hls = instance
      },
      hlsRef,
      chosenRef,
      applySubtitleRef,
      session,
      setAudioTracks,
      setCurrentAudioTrack,
      setLevels,
      setCurrentLevel,
      setHlsSubtitles,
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

      const instance = new ArtplayerCtor(
        artOptions({
          container: containerEl,
          src,
          format,
          poster: metadataRef.current.poster,
          paused: restore?.paused,
          language,
          m3u8: (video: HTMLVideoElement, url: string, artInstance: Artplayer) =>
            attachHlsEngine(engine, video, url, artInstance),
        }),
      )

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
      instance.on('video:canplay', releasePlaybackHold)
      instance.on('video:loadeddata', releasePlaybackHold)
      instance.on('video:playing', () => {
        releasePlaybackHold()
        setEnded(false)
      })
      instance.on('video:waiting', () => acquirePlaybackHold())
      instance.on('video:seeking', () => acquirePlaybackHold())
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
      instance.on('video:seeked', () => {
        releasePlaybackHold()
        syncSegment()
      })
      instance.on('video:pause', () => {
        releasePlaybackHold()
        emitProgress(true)
      })
      instance.on('video:ended', () => {
        releasePlaybackHold()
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
      releasePlaybackHold()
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
