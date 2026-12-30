import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import {
  getSegments,
  getSources,
  getSubtitles,
  type MediaDetail,
  type MediaType,
  type SkipSegment,
  type StreamSource,
  type SubtitleTrack,
} from '../../api/media'
import { useAuth } from '../../auth/AuthContext'
import { useDocumentTitle } from '../../hooks/useDocumentTitle'
import { useSourceStream } from '../../hooks/useSourceStream'
import { useStreamToken } from '../../hooks/useStreamToken'
import { useTrackMemory } from '../../hooks/useTrackMemory'
import { playUrl, shareableUrl, type DownloadSubtitle } from '../../lib/stream'
import Ambient from '../layout/Ambient'
import SourcesPanel from '../media/SourcesPanel'
import VideoPlayer from '../media/VideoPlayer'
import { sourceAudioLanguage } from '../media/player/trackChoice'
import type { TrackSetup } from '../media/player/trackSession'
import CastRail from './CastRail'
import Credits from './Credits'
import DetailStage from './DetailStage'
import EpisodeBrowser from './EpisodeBrowser'
import LibraryActions from './LibraryActions'
import SimilarTitles from './SimilarTitles'
import SourcesHint from './SourcesHint'
import SourcesSheet from './SourcesSheet'
import StatusToast from './StatusToast'
import Theatre from './Theatre'
import Synopsis from './Synopsis'
import TitleMeta from './TitleMeta'
import { episodeCode, episodeTitle } from './detailCopy'
import { pickPreferredSource, resolveResumeSource, type PreferredSourceHint } from './playbackContinuity'
import { primaryAction, type FlatEpisode } from './primaryAction'
import { useTitleLibrary, type StatusNote } from './useTitleLibrary'
import { useT } from '../../i18n'

interface Target {
  season?: number
  episode?: number
}

interface MediaDetailViewProps {
  data: MediaDetail
  type: MediaType
  /** From the link; null when it names none, 0 for the specials. */
  wantedSeason: number | null
  /** From the link; 0 when it names none. */
  wantedEpisode: number
}

type Selection = Target & { source: StreamSource }

/** External subtitles and what they were loaded for, so one episode's never reach another's player. */
interface LoadedSubtitles {
  selection: Selection | null
  tracks: SubtitleTrack[]
}

const NO_SUBTITLES: SubtitleTrack[] = []

const sameTarget = (a: Target, b: Target) => a.season === b.season && a.episode === b.episode

/**
 * One title. The page mounts it under a key per title, so every piece of state
 * below starts clean and an open source stream dies with the title it was for.
 */
export default function MediaDetailView({ data, type, wantedSeason, wantedEpisode }: MediaDetailViewProps) {
  const t = useT()
  const navigate = useNavigate()
  const location = useLocation()
  const { user } = useAuth()
  const signedIn = user != null
  const isSeries = type !== 'movie'
  const { getToken: requestStreamToken, pending: linkPending, error: linkError } = useStreamToken()
  const sources = useSourceStream()
  const library = useTitleLibrary(data, type, signedIn)
  const { setStatus, saveProgress, progressMap, latest, trackingLoaded, watchedKeys, nextUp, markWatched } = library

  const theatreRef = useRef<HTMLElement>(null)
  const detailRef = useRef<HTMLDivElement>(null)
  const targetedFetchRef = useRef<AbortController | null>(null)
  const autoResumeKeyRef = useRef<string | null>(null)

  const wantAutoResume = useMemo(() => {
    const state = location.state as { autoResume?: boolean } | null
    if (state?.autoResume === true) return true
    return new URLSearchParams(location.search).get('resume') === '1'
  }, [location.search, location.state])

  const [pending, setPending] = useState<Target>({})
  const [selection, setSelection] = useState<Selection | null>(null)
  const [sheetOpen, setSheetOpen] = useState(false)
  const [loadedSubtitles, setLoadedSubtitles] = useState<LoadedSubtitles>({ selection: null, tracks: NO_SUBTITLES })
  const [pickedSubtitle, setPickedSubtitle] = useState<{ selection: Selection; track: DownloadSubtitle } | null>(null)
  const onExternalSubtitle = useCallback((track: DownloadSubtitle | null) => {
    setPickedSubtitle(selection && track ? { selection, track } : null)
  }, [selection])
  const downloadSubtitle = pickedSubtitle?.selection === selection ? pickedSubtitle.track : undefined
  const [segments, setSegments] = useState<SkipSegment[]>([])
  const [playerFailed, setPlayerFailed] = useState(false)

  const seasons = useMemo(() => data.seasons ?? [], [data.seasons])
  // The season the list shows. Kept per link, so a new link decides it afresh.
  const linkKey = `${wantedSeason}:${wantedEpisode}`
  const [pick, setPick] = useState<{ link: string; season: number } | null>(null)
  const pickedSeason = pick?.link === linkKey ? pick.season : null
  const pickSeason = useCallback((season: number) => setPick({ link: linkKey, season }), [linkKey])
  /** The episode this page wrote into the address itself: not a link to follow. */
  const [ownLink, setOwnLink] = useState('')

  const flatEpisodes = useMemo<FlatEpisode[]>(
    () =>
      seasons.flatMap((s) =>
        (s.episodes ?? []).map((ep) => ({
          seasonNumber: s.season_number,
          episodeNumber: ep.episode_number,
          name: ep.name,
          still: ep.still,
          airDate: ep.air_date,
        })),
      ),
    [seasons],
  )

  // Opening a film IS asking for its sources; a series waits for an episode.
  // When arriving via Continue Watching auto-resume, defer the general fan-out
  // so a targeted single-provider refresh can start playback directly.
  useEffect(() => {
    if (!signedIn || type !== 'movie' || wantAutoResume) return
    sources.start(data.id, type)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data.id, signedIn, type, wantAutoResume])

  const cancelTargetedFetch = useCallback(() => {
    targetedFetchRef.current?.abort()
    targetedFetchRef.current = null
  }, [])

  useEffect(() => cancelTargetedFetch, [cancelTargetedFetch])

  useEffect(() => {
    if (!signedIn || !selection) return
    const controller = new AbortController()
    getSubtitles(data.id, { type, season: selection.season, episode: selection.episode }, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        setLoadedSubtitles({
          selection,
          tracks: Array.isArray(res.data?.subtitles) ? res.data.subtitles : NO_SUBTITLES,
        })
      })
      .catch(() => {
        if (!controller.signal.aborted) setLoadedSubtitles({ selection, tracks: NO_SUBTITLES })
      })
    return () => controller.abort()
  }, [data.id, selection, signedIn, type])
  const subtitlesSettled = selection != null && loadedSubtitles.selection === selection
  const subtitles = subtitlesSettled ? loadedSubtitles.tracks : NO_SUBTITLES

  const trackMemory = useTrackMemory(
    user?.id,
    data.id,
    isSeries ? 'series' : 'movie',
    selection ? `${selection.season ?? 0}:${selection.episode ?? 0}` : '',
  )
  const trackSetup = useMemo<TrackSetup | undefined>(
    () =>
      signedIn && selection
        ? {
            ...trackMemory,
            playing: {
              name: `${selection.source.quality} ${selection.source.info?.videoCodec ?? ''}`,
              audioLang: sourceAudioLanguage(selection.source),
              season: selection.season,
              episode: selection.episode,
            },
          }
        : undefined,
    [selection, signedIn, trackMemory],
  )

  // Skip segments are a nicety: any failure just means no Atla button.
  useEffect(() => {
    // The previous episode's times are wrong for this one.
    setSegments([])
    if (!signedIn || !selection) return
    const controller = new AbortController()
    getSegments(data.id, { type, season: selection.season, episode: selection.episode }, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        setSegments(Array.isArray(res.data?.segments) ? res.data.segments : [])
      })
      .catch(() => {
        if (!controller.signal.aborted) setSegments([])
      })
    return () => controller.abort()
  }, [data.id, selection, signedIn, type])

  const activeIndex = useMemo(() => {
    if (!selection || selection.season == null || selection.episode == null) return -1
    return flatEpisodes.findIndex(
      (ep) => ep.seasonNumber === selection.season && ep.episodeNumber === selection.episode,
    )
  }, [flatEpisodes, selection])
  const activeEpisode = activeIndex >= 0 ? flatEpisodes[activeIndex] : null
  const prevEpisode = activeIndex > 0 ? flatEpisodes[activeIndex - 1] : null
  const nextEpisode = activeIndex >= 0 && activeIndex < flatEpisodes.length - 1 ? flatEpisodes[activeIndex + 1] : null

  const wanted = useMemo(() => {
    if (!isSeries || wantedEpisode <= 0) return undefined
    const season = wantedSeason ?? (seasons.find((s) => s.season_number > 0) ?? seasons[0])?.season_number
    if (season == null || ownLink === `${season}:${wantedEpisode}`) return undefined
    return { season, episode: wantedEpisode }
  }, [isSeries, ownLink, seasons, wantedEpisode, wantedSeason])

  // Not memoised: its label is in the current language.
  const action = primaryAction({ type, episodes: flatEpisodes, latest, progressMap, wanted, nextUp })
  const actionTarget = useMemo(
    () => (action.season != null && action.episode != null ? { season: action.season, episode: action.episode } : undefined),
    [action.episode, action.season],
  )

  // What the visitor chose, else what the link names, else where the button goes.
  const listed = (season: number | null | undefined) =>
    seasons.some((s) => s.season_number === season) ? (season as number) : undefined
  const openSeason =
    listed(pickedSeason) ??
    listed(wantedSeason) ??
    listed(action.season) ??
    // A verdict without an episode ("completed", "upcoming") names no season.
    listed(library.nextUp?.episode ? library.nextUp.season : undefined) ??
    (seasons.find((s) => s.season_number > 0) ?? seasons[0])?.season_number
  const selectedSeason = Math.max(0, seasons.findIndex((s) => s.season_number === openSeason))

  // Once watch data has decided, later progress and marks do not move the list.
  useEffect(() => {
    if (trackingLoaded && pickedSeason == null && openSeason != null) pickSeason(openSeason)
  }, [openSeason, pickSeason, pickedSeason, trackingLoaded])

  // The address follows the episode in the player, so a reload comes back to it.
  useEffect(() => {
    if (!isSeries || selection?.season == null || selection.episode == null) return
    const params = new URLSearchParams(location.search)
    params.delete('resume')
    params.set('season', String(selection.season))
    params.set('ep', String(selection.episode))
    if (`?${params}` === location.search) return
    setOwnLink(`${selection.season}:${selection.episode}`)
    navigate({ search: `?${params}` }, { replace: true })
    // Only a new selection writes the address; a link followed meanwhile stands.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selection])

  const resumeInitialTime = useMemo(() => {
    if (!selection) return undefined
    const match = progressMap.get(`${selection.season ?? 0}:${selection.episode ?? 0}`)
    if (!match || match.completed || match.position_seconds <= 5) return undefined
    return match.position_seconds
  }, [progressMap, selection])

  const startStream = useCallback(
    (target: Target) => {
      setPending(target)
      sources.start(
        data.id,
        type,
        target.season != null && target.episode != null ? { season: target.season, episode: target.episode } : undefined,
      )
    },
    [data.id, sources, type],
  )

  const openSources = useCallback(
    (target: Target) => {
      cancelTargetedFetch()
      if (target.season != null) pickSeason(target.season)
      // A list that is already here (or on its way) is reused: a second fan-out
      // over the same episode costs every provider and loses the rows on screen.
      const streaming = sources.target
      const reusable =
        streaming != null && sameTarget(streaming, target) && sources.status !== 'error' && sources.status !== 'idle'
      if (!reusable && signedIn) startStream(target)
      else setPending(target)
      // The sheet lives outside the fullscreen element and would open unseen.
      if (document.fullscreenElement) void document.exitFullscreen().catch(() => undefined)
      setSheetOpen(true)
    },
    [cancelTargetedFetch, pickSeason, signedIn, sources.status, sources.target, startStream],
  )

  const openEpisode = useCallback(
    (season: number, episode: number) => openSources({ season, episode }),
    [openSources],
  )

  const playFromPreferredSource = useCallback(
    (target: Target, preferred: PreferredSourceHint, notice: StatusNote) => {
      cancelTargetedFetch()
      if (target.season != null) pickSeason(target.season)
      const controller = new AbortController()
      targetedFetchRef.current = controller
      setStatus(notice)

      void getSources(
        data.id,
        {
          type,
          season: target.season,
          episode: target.episode,
          provider: preferred.provider,
        },
        controller.signal,
      )
        .then((res) => {
          if (controller.signal.aborted) return
          if (targetedFetchRef.current === controller) targetedFetchRef.current = null
          const list = Array.isArray(res.data?.sources) ? res.data.sources : []
          const matched = pickPreferredSource(list, preferred)
          if (matched) {
            setPending(target)
            setSelection({ source: matched, season: target.season, episode: target.episode })
            setPlayerFailed(false)
            setSheetOpen(false)
            setStatus('')
          } else {
            setStatus('')
            openSources(target)
          }
        })
        .catch(() => {
          if (controller.signal.aborted) return
          if (targetedFetchRef.current === controller) targetedFetchRef.current = null
          setStatus('')
          openSources(target)
        })
    },
    [cancelTargetedFetch, data.id, openSources, pickSeason, setStatus, type],
  )

  const switchEpisodeFromSameSource = useCallback(
    (season: number, episode: number) => {
      if (!selection || !signedIn || !selection.source.provider) {
        openEpisode(season, episode)
        return
      }
      playFromPreferredSource(
        { season, episode },
        {
          provider: selection.source.provider,
          quality: selection.source.quality,
          lang: selection.source.lang,
        },
        (tr) => tr('detail.notice.sameSource', { code: episodeCode(season, episode) }),
      )
    },
    [openEpisode, playFromPreferredSource, selection, signedIn],
  )

  const handlePrimaryPlay = useCallback(() => {
    const target = actionTarget ?? {}
    if (signedIn) {
      const resumeItem = resolveResumeSource(target, { type, latest, progressMap, episodes: flatEpisodes })
      if (resumeItem?.source_provider) {
        playFromPreferredSource(
          target,
          {
            provider: resumeItem.source_provider,
            quality: resumeItem.source_quality,
            lang: resumeItem.source_lang,
          },
          (tr) => tr('detail.notice.refreshingSource'),
        )
        return
      }
    }
    openSources(target)
  }, [actionTarget, flatEpisodes, latest, openSources, playFromPreferredSource, progressMap, signedIn, type])

  useEffect(() => {
    if (!wantAutoResume || !signedIn || !trackingLoaded) return
    if (autoResumeKeyRef.current === location.key) return
    autoResumeKeyRef.current = location.key
    if (selection != null) return

    const target = actionTarget ?? {}
    const resumeItem = resolveResumeSource(target, { type, latest, progressMap, episodes: flatEpisodes })
    if (resumeItem?.source_provider) {
      playFromPreferredSource(
        target,
        {
          provider: resumeItem.source_provider,
          quality: resumeItem.source_quality,
          lang: resumeItem.source_lang,
        },
        (tr) => tr('detail.notice.refreshingSource'),
      )
      return
    }
    if (type === 'movie' && sources.status === 'idle') {
      sources.start(data.id, type)
    }
  }, [
    actionTarget,
    data.id,
    flatEpisodes,
    latest,
    location.key,
    playFromPreferredSource,
    progressMap,
    selection,
    signedIn,
    sources,
    trackingLoaded,
    type,
    wantAutoResume,
  ])

  const closeSheet = useCallback(() => setSheetOpen(false), [])
  const clearStatus = useCallback(() => setStatus(''), [setStatus])

  const handleSelectSource = useCallback(
    (source: StreamSource) => {
      cancelTargetedFetch()
      setSelection({ source, season: pending.season, episode: pending.episode })
      setPlayerFailed(false)
      setSheetOpen(false)
    },
    [cancelTargetedFetch, pending.episode, pending.season],
  )

  // Declared after the sheet's own focus restore has run: the button that opened
  // it may be gone, and the picture is where the viewer is going.
  useEffect(() => {
    if (!selection) return
    theatreRef.current?.focus({ preventScroll: true })
    theatreRef.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
  }, [selection])

  const leaveTheatre = useCallback(() => {
    cancelTargetedFetch()
    setSelection(null)
    window.scrollTo({ top: 0, behavior: 'instant' })
    window.setTimeout(() => detailRef.current?.focus({ preventScroll: true }), 0)
  }, [cancelTargetedFetch])

  const handlePlayerProgress = useCallback(
    (position: number, duration: number) => {
      if (!selection) return
      saveProgress({
        season: selection.season ?? 0,
        episode: selection.episode ?? 0,
        position_seconds: Math.floor(position),
        duration_seconds: Math.floor(duration),
        completed: duration > 0 && position / duration >= 0.9,
        source_provider: selection.source.provider,
        source_quality: selection.source.quality,
        source_lang: selection.source.lang,
      })
    },
    [saveProgress, selection],
  )

  const handlePlayerEnded = useCallback(() => {
    if (!selection) return
    saveProgress({
      season: selection.season ?? 0,
      episode: selection.episode ?? 0,
      position_seconds: 1,
      duration_seconds: 1,
      completed: true,
      source_provider: selection.source.provider,
      source_quality: selection.source.quality,
      source_lang: selection.source.lang,
    })
  }, [saveProgress, selection])

  const activeTarget = selection
    ? { sourceId: selection.source.id, mediaId: data.id, type, season: selection.season, episode: selection.episode }
    : null

  const copyPlayerLink = useCallback(async () => {
    if (!selection) return
    const target = { mediaId: data.id, type, season: selection.season, episode: selection.episode }
    const path = playUrl({ sourceId: selection.source.id, ...target })
    let token: string
    try {
      token = await requestStreamToken(target)
    } catch {
      return
    }
    try {
      await navigator.clipboard.writeText(shareableUrl(path, token))
      setStatus((tr) => tr('detail.notice.linkCopied'))
    } catch (err) {
      console.error('Panoya kopyalanamadı', err)
      setStatus((tr) => tr('detail.notice.linkCopyFailed'))
    }
  }, [data.id, requestStreamToken, selection, setStatus, type])

  const goBack = useCallback(() => {
    // A title opened from a shared link has nothing behind it.
    const idx = (window.history.state as { idx?: number } | null)?.idx
    if (idx === 0) navigate('/home')
    else navigate(-1)
  }, [navigate])

  const playingEpisode =
    selection?.season != null && selection.episode != null
      ? { season: selection.season, episode: selection.episode }
      : undefined
  const pendingEpisode =
    pending.season != null && pending.episode != null ? { season: pending.season, episode: pending.episode } : undefined
  const findEpisode = (target: { season: number; episode: number }) =>
    flatEpisodes.find((ep) => ep.seasonNumber === target.season && ep.episodeNumber === target.episode)

  const pendingStill = pendingEpisode && findEpisode(pendingEpisode)?.still

  useDocumentTitle(playingEpisode ? `${data.title} ${episodeCode(playingEpisode.season, playingEpisode.episode)}` : data.title)

  // The selected row is a snapshot. A late probe must not restart playback.
  const direct = selection?.source.format === 'mp4' && selection.source.info?.directPlayable === true
  const playing =
    selection && activeTarget
      ? playUrl({ ...activeTarget, hls: selection.source.format === 'mp4' && !direct })
      : ''

  const listMatchesPlaying = selection != null && sources.target != null && sameTarget(sources.target, selection)
  const episodeLine = playingEpisode
    ? episodeTitle(playingEpisode.season, playingEpisode.episode, activeEpisode?.name)
    : undefined

  const libraryActions = signedIn ? <LibraryActions library={library} /> : null

  const episodeBrowser = isSeries && seasons.length > 0 && (
    <EpisodeBrowser
      seasons={seasons}
      selectedSeason={selectedSeason}
      onSelectSeason={(index) => pickSeason(seasons[index].season_number)}
      progressMap={progressMap}
      watchedKeys={watchedKeys}
      onMark={signedIn && trackingLoaded ? (request) => void markWatched(request) : undefined}
      playing={playingEpisode}
      wanted={wanted}
      current={actionTarget}
      onOpen={openEpisode}
    />
  )

  return (
    <div className="pb-20">
      <Ambient src={data.backdrop || data.poster} strength={selection ? 0.35 : 0.5} />
      <StatusToast message={library.status} onClear={clearStatus} />

      {selection && activeTarget ? (
        <Theatre
          ref={theatreRef}
          title={data.title}
          episode={episodeLine}
          source={selection.source}
          sourceCount={listMatchesPlaying ? sources.sources.length : 0}
          onChangeSource={() => openSources({ season: selection.season, episode: selection.episode })}
          target={activeTarget}
          downloadSubtitle={downloadSubtitle}
          onCopyLink={() => void copyPlayerLink()}
          copyPending={linkPending}
          linkError={linkError}
          onLeave={playerFailed ? leaveTheatre : undefined}
          episodes={
            isSeries
              ? {
                  onPrevious: prevEpisode
                    ? () => switchEpisodeFromSameSource(prevEpisode.seasonNumber, prevEpisode.episodeNumber)
                    : undefined,
                  onNext: nextEpisode
                    ? () => switchEpisodeFromSameSource(nextEpisode.seasonNumber, nextEpisode.episodeNumber)
                    : undefined,
                }
              : undefined
          }
        >
          <VideoPlayer
            key={playing}
            src={playing}
            format={direct ? 'mp4' : 'hls'}
            title={data.title}
            subtitle={episodeLine}
            poster={data.backdrop || data.poster || undefined}
            subtitles={subtitles}
            subtitlesSettled={subtitlesSettled}
            onExternalSubtitle={onExternalSubtitle}
            tracks={trackSetup}
            segments={segments}
            initialTime={resumeInitialTime}
            onProgress={handlePlayerProgress}
            onEnded={handlePlayerEnded}
            onError={() => setPlayerFailed(true)}
            onClose={leaveTheatre}
            onNext={
              nextEpisode ? () => switchEpisodeFromSameSource(nextEpisode.seasonNumber, nextEpisode.episodeNumber) : undefined
            }
            nextLabel={
              nextEpisode ? episodeTitle(nextEpisode.seasonNumber, nextEpisode.episodeNumber, nextEpisode.name) : undefined
            }
            onPrevious={
              prevEpisode ? () => switchEpisodeFromSameSource(prevEpisode.seasonNumber, prevEpisode.episodeNumber) : undefined
            }
          />
        </Theatre>
      ) : (
        <div ref={detailRef} tabIndex={-1} className="outline-none">
          <DetailStage
            data={data}
            type={type}
            action={action}
            onPlay={handlePrimaryPlay}
            onBack={goBack}
            hint={
              !isSeries ? (
                <SourcesHint state={sources} signedIn={signedIn} announce={!sheetOpen} onRetry={() => startStream({})} />
              ) : undefined
            }
            libraryActions={libraryActions}
          />
        </div>
      )}

      <div className="space-y-16 pt-6 md:space-y-20">
        {episodeBrowser}

        {selection && (
          <section className="gutter" aria-label={t('detail.stage.about')}>
            <div className="grid gap-x-16 gap-y-6 xl:grid-cols-[max-content_minmax(0,40rem)] xl:items-center xl:justify-between">
              <div className="min-w-0">
                <TitleMeta data={data} type={type} className="mb-5 xl:w-0 xl:min-w-full" />
                {libraryActions}
              </div>
              <Synopsis text={data.overview} className="max-w-[40rem]" />
            </div>
          </section>
        )}

        <CastRail cast={data.cast} />
        <Credits data={data} type={type} />
        <SimilarTitles mediaId={data.id} type={type} />
      </div>

      {sheetOpen && (
        <SourcesSheet labelledBy="sources-panel-title" onClose={closeSheet} artwork={pendingStill || data.backdrop || data.poster}>
          <SourcesPanel
            key={`${pending.season ?? ''}:${pending.episode ?? ''}`}
            subtitle={pendingEpisode ? episodeTitle(pendingEpisode.season, pendingEpisode.episode, findEpisode(pendingEpisode)?.name) : ''}
            state={sources}
            signedIn={signedIn}
            activeSourceId={selection && sameTarget(selection, pending) ? selection.source.id : null}
            downloadSubtitle={selection && sameTarget(selection, pending) ? downloadSubtitle : undefined}
            target={{ mediaId: data.id, type, season: pending.season, episode: pending.episode }}
            onSelect={handleSelectSource}
            onRetry={() => startStream(pending)}
            onCollapse={closeSheet}
          />
        </SourcesSheet>
      )}
    </div>
  )
}
