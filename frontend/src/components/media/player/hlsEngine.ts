import type Artplayer from 'artplayer'
import type Hls from 'hls.js'
import type { Dispatch, RefObject, SetStateAction } from 'react'
import { t } from '../../../i18n/core'
import { pauseUnfinishedImages } from '../../../lib/cancelImage'
import { hasNativeHLS } from './helpers'
import { HLS_CONFIG } from './hlsConfig'
import {
  audioFacts,
  isLive,
  type Carry,
  type PlaybackError,
  type QualityLevelItem,
  type RawAudioTrack,
  type RawSubtitleTrack,
} from './streamTypes'
import type { TrackSession } from './trackSession'

/** What one run of the player's lifecycle effect shares with the engine. */
export interface HlsEngineContext {
  /** True once that run was cleaned up; checked after every await and event. */
  isCancelled: () => boolean
  /** Set when the player is rebuilt for the same stream. */
  restore: Carry | null
  startAt: () => number | undefined
  reportError: (key: PlaybackError) => void
  /** The stream's track lists as last reported; `announceTracks` reads them. */
  stream: { audio: RawAudioTrack[]; subtitles: RawSubtitleTrack[] }
  announceTracks: (playing: () => number) => void
  restorePlayer: () => void
  /** Hands the new instance to the effect, whose cleanup destroys it. */
  onEngine: (hls: Hls) => void
  hlsRef: RefObject<Hls | null>
  chosenRef: RefObject<{ audio: number; level: number; subtitle: string }>
  applySubtitleRef: RefObject<(key: string, quiet?: boolean) => void>
  session: TrackSession
  setAudioTracks: Dispatch<SetStateAction<RawAudioTrack[]>>
  setCurrentAudioTrack: Dispatch<SetStateAction<number>>
  setLevels: Dispatch<SetStateAction<QualityLevelItem[]>>
  setCurrentLevel: Dispatch<SetStateAction<number>>
  setHlsSubtitles: Dispatch<SetStateAction<RawSubtitleTrack[]>>
}

/** ArtPlayer's `m3u8` loader: native HLS where it must be, hls.js otherwise. */
export async function attachHlsEngine(
  context: HlsEngineContext,
  video: HTMLVideoElement,
  url: string,
  artInstance: Artplayer,
): Promise<void> {
  const {
    isCancelled,
    restore,
    startAt,
    reportError,
    stream,
    announceTracks,
    restorePlayer,
    onEngine,
    hlsRef,
    chosenRef,
    applySubtitleRef,
    session,
    setAudioTracks,
    setCurrentAudioTrack,
    setLevels,
    setCurrentLevel,
    setHlsSubtitles,
  } = context
  const attachNativeHls = () => {
    video.src = url
    const syncNativeTracks = () => {
      if (isCancelled()) return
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
        stream.audio = list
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
        stream.subtitles = list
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
    if (isCancelled() || artInstance.isDestroy) return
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
    onEngine(hlsInstance)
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
    let recoveryHold: (() => void) | null = null
    const holdForRecovery = () => {
      if (isCancelled() || recoveryHold) return
      let expired = false
      let hold: (() => void) | null = null
      hold = pauseUnfinishedImages(10_000, {
        onExpire: () => {
          expired = true
          if (recoveryHold === hold) recoveryHold = null
        },
      })
      recoveryHold = expired ? null : hold
    }
    const releaseRecoveryHold = () => {
      recoveryHold?.()
      recoveryHold = null
    }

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
      holdForRecovery()
      hlsInstance.stopLoad()

      const reloadAtCurrentTime = () => {
        refreshPending = false
        if (isCancelled() || artInstance.isDestroy || hlsRef.current !== hlsInstance) return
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
      if (isCancelled() || !tracks) return
      const list = tracks.map((track, idx) => ({ id: idx, name: track.name, lang: track.lang }))
      stream.audio = list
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
      if (isCancelled() || !tracks) return
      const list = tracks.map((track, idx) => ({
        id: idx,
        lang: track.lang,
        label: track.name,
        forced: track.forced,
      }))
      stream.subtitles = list
      setHlsSubtitles(list)
    }

    hlsInstance.on(HlsCtor.Events.ERROR, (_event, data) => {
      if (isCancelled()) return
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
        holdForRecovery()
        window.setTimeout(() => {
          if (!isCancelled() && !artInstance.isDestroy) hlsInstance.startLoad()
        }, 1500 * throttledRetries)
        return
      }
      if (errorTypes?.NETWORK_ERROR && data.type === errorTypes.NETWORK_ERROR && networkRetries < 3) {
        networkRetries += 1
        holdForRecovery()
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
      releaseRecoveryHold()
      reportError('player.error.playbackFailed')
    })

    if (HlsCtor.Events.FRAG_LOADED) {
      hlsInstance.on(HlsCtor.Events.FRAG_LOADED, () => {
        networkRetries = 0
        mediaRetries = 0
        throttledRetries = 0
        releaseRecoveryHold()
      })
    }

    if (HlsCtor.Events.INIT_PTS_FOUND) {
      hlsInstance.on(HlsCtor.Events.INIT_PTS_FOUND, () => {
        const run = onClockSet
        onClockSet = null
        if (!isCancelled()) run?.()
      })
    }

    if (HlsCtor.Events.MANIFEST_PARSED) {
      hlsInstance.on(HlsCtor.Events.MANIFEST_PARSED, (_event, data) => {
        if (isCancelled()) return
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
            if (isCancelled() || artInstance.isDestroy) return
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
            window.setTimeout(() => !isCancelled() && applySubtitleRef.current(key), 0)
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
        if (isCancelled()) return
        // hls.js picks its own default only after this event, and only
        // when none is set: choosing now loads a single audio track.
        session.setAudio(stream.audio.map(audioFacts))
        announceTracks(() => hlsInstance.audioTrack)
      })
    }

    if (HlsCtor.Events.AUDIO_TRACK_SWITCHED) {
      hlsInstance.on(HlsCtor.Events.AUDIO_TRACK_SWITCHED, (_event, data) => {
        if (!isCancelled() && typeof data?.id === 'number' && data.id >= 0) {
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
      releaseRecoveryHold()
      refreshAbort?.abort()
      refreshAbort = null
      if (hlsRef.current === hlsInstance) hlsRef.current = null
      hlsInstance.destroy()
    })
  } catch (err) {
    if (isCancelled()) return
    console.error('hls.js yüklenemedi', err)
    reportError('player.error.loadFailed')
  }
}
