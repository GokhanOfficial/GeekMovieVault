import { describe, expect, it } from 'vitest'
import type { NextUp, ProgressItem } from '../../api/tracking'
import { primaryAction } from './primaryAction'

const episodes = [1, 2, 3].map((episodeNumber) => ({ seasonNumber: 1, episodeNumber, name: `B${episodeNumber}`, still: '' }))

function progress(patch: Partial<ProgressItem>): ProgressItem {
  return {
    media_id: 'tmdb:serie:1',
    media_type: 'serie',
    season: 1,
    episode: 2,
    position_seconds: 600,
    duration_seconds: 2400,
    progress_percent: 25,
    completed: false,
    title: '',
    poster: '',
    backdrop: '',
    updated_at: '',
    ...patch,
  }
}

function act(latest: ProgressItem | null) {
  const progressMap = new Map(latest ? [[`${latest.season}:${latest.episode}`, latest]] : [])
  return primaryAction({ type: 'serie', episodes, latest, progressMap })
}

describe('primaryAction', () => {
  it('TestPrimaryActionResumesTheHalfWatchedEpisode', () => {
    expect(act(progress({}))).toMatchObject({ season: 1, episode: 2, progress: { percent: 25 } })
  })

  it('TestPrimaryActionStaysOnAnEpisodeLeftInItsFirstSeconds', () => {
    // It used to fall through to the pilot.
    expect(act(progress({ position_seconds: 4 }))).toEqual({ label: "S1 B2'yi izle", season: 1, episode: 2 })
  })

  it('TestPrimaryActionMovesOnAfterACompletedEpisode', () => {
    expect(act(progress({ completed: true }))).toMatchObject({ season: 1, episode: 3 })
  })

  it('TestPrimaryActionStartsAtTheFirstEpisode', () => {
    expect(act(null)).toMatchObject({ season: 1, episode: 1 })
  })

  it('TestPrimaryActionFallsBackWhenTheEpisodeIsGone', () => {
    expect(act(progress({ episode: 99, position_seconds: 4 }))).toMatchObject({ season: 1, episode: 1 })
  })

  describe('with a verdict from the backend', () => {
    const aired = [
      { seasonNumber: 0, episodeNumber: 1, name: 'Özel', still: '', airDate: '2020-01-01' },
      ...[1, 2, 3].map((episodeNumber) => ({
        seasonNumber: 1,
        episodeNumber,
        name: `B${episodeNumber}`,
        still: '',
        airDate: '2020-01-01',
      })),
    ]
    const act2 = (nextUp: NextUp | null, latest: ProgressItem | null = null, extra = {}) =>
      primaryAction({
        type: 'serie',
        episodes: aired,
        latest,
        progressMap: new Map(latest ? [[`${latest.season}:${latest.episode}`, latest]] : []),
        nextUp,
        ...extra,
      })

    it('TestPrimaryActionNextUpResumeKeepsThePosition', () => {
      expect(act2({ season: 1, episode: 2, reason: 'resume' }, progress({}))).toMatchObject({
        label: 'Devam et (S1 B2, 10:00)',
        season: 1,
        episode: 2,
        progress: { percent: 25 },
      })
    })

    it('TestPrimaryActionNextUpResumeWithoutALocalPositionStillSaysResume', () => {
      expect(act2({ season: 1, episode: 2, reason: 'resume' })).toEqual({
        label: 'Devam et · S1 B2',
        season: 1,
        episode: 2,
      })
    })

    it('TestPrimaryActionNextUpNextNamesTheEpisode', () => {
      // The backend wins over what the local progress record suggests (E01 done -> E02).
      const done = progress({ episode: 1, completed: true })
      expect(act2({ season: 1, episode: 3, reason: 'next' }, done)).toEqual({
        label: "S1 B3'ü izle",
        season: 1,
        episode: 3,
      })
    })

    it('TestPrimaryActionNextUpStartNamesThePilot', () => {
      expect(act2({ season: 1, episode: 1, reason: 'start' })).toEqual({
        label: "S1 B1'i izle",
        season: 1,
        episode: 1,
      })
    })

    it('TestPrimaryActionNextUpUpcomingIsInformationOnly', () => {
      const action = act2({ season: 1, episode: 4, reason: 'upcoming', air_date: '2027-03-08' })
      expect(action).toEqual({ label: 'Yeni bölüm: 8 Mart 2027', disabled: true })
    })

    it('TestPrimaryActionNextUpUpcomingWithoutADate', () => {
      expect(act2({ season: 0, episode: 0, reason: 'upcoming' })).toEqual({ label: 'Yeni bölüm yakında', disabled: true })
    })

    it('TestPrimaryActionNextUpCompletedRestartsAtTheFirstAiredEpisode', () => {
      const withFuture = [
        { seasonNumber: 1, episodeNumber: 1, name: 'B1', still: '', airDate: '2999-01-01' },
        { seasonNumber: 1, episodeNumber: 2, name: 'B2', still: '', airDate: '2020-01-01' },
      ]
      expect(act2({ season: 0, episode: 0, reason: 'completed' })).toEqual({
        label: 'Tamamlandı · Baştan izle',
        season: 1,
        episode: 1,
      })
      expect(act2({ season: 0, episode: 0, reason: 'completed' }, null, { episodes: withFuture })).toMatchObject({
        season: 1,
        episode: 2,
      })
    })

    it('TestPrimaryActionIgnoresAVerdictForAnEpisodeThePageDoesNotList', () => {
      // A stale catalogue: S4 B9 would open an empty sources sheet.
      for (const reason of ['next', 'start', 'resume'] as const) {
        expect(act2({ season: 4, episode: 9, reason }, progress({ completed: true }))).toMatchObject({
          season: 1,
          episode: 3,
        })
      }
      expect(act2({ season: 4, episode: 9, reason: 'next' })).toMatchObject({ season: 1, episode: 1 })
    })

    it('TestPrimaryActionALinkedEpisodeOutranksTheBackend', () => {
      expect(
        act2({ season: 1, episode: 3, reason: 'next' }, null, { wanted: { season: 1, episode: 2 } }),
      ).toMatchObject({ season: 1, episode: 2 })
    })

    it('TestPrimaryActionWithoutNextUpKeepsTheLocalRule', () => {
      expect(act2(null, progress({ completed: true }))).toMatchObject({ season: 1, episode: 3 })
      expect(act2(null)).toMatchObject({ season: 1, episode: 1 })
    })
  })
})
