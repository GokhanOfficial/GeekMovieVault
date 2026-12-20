import { describe, expect, it } from 'vitest'
import type { StreamSource } from '../../api/media'
import type { ProgressItem } from '../../api/tracking'
import { makeSource } from '../../test/factories'
import {
  RESUME_WINDOW_MS,
  isWithinResumeWindow,
  pickPreferredSource,
  resolveResumeSource,
} from './playbackContinuity'

/**
 * Unit tests for the playback-continuity helpers: picking the saved provider's
 * source out of a targeted answer, deciding whether a saved choice is still
 * fresh enough to auto-resume from (14 days), and resolving which progress row
 * carries the provider a resume should reuse.
 *
 * `NOW` is pinned and every helper takes `nowMs` explicitly, so no test can
 * start failing because the wall clock moved past a fixture date.
 */

const NOW = Date.parse('2026-06-15T12:00:00Z')
const DAY = 86_400_000

/** An ISO timestamp `offsetMs` from the pinned now (negative = the past). */
const iso = (offsetMs: number): string => new Date(NOW + offsetMs).toISOString()

function makeProgress(overrides: Partial<ProgressItem> = {}): ProgressItem {
  return {
    media_id: 'tmdb:serie:8',
    media_type: 'serie',
    season: 1,
    episode: 2,
    position_seconds: 620,
    duration_seconds: 2400,
    progress_percent: 26,
    completed: false,
    title: 'Dizi',
    poster: '',
    backdrop: '',
    updated_at: iso(-DAY),
    ...overrides,
  } satisfies ProgressItem
}

function episodeList(overrides: Partial<{ season: number; from: number; to: number }> = {}) {
  const season = overrides.season ?? 1
  const from = overrides.from ?? 1
  const to = overrides.to ?? 3
  return Array.from({ length: to - from + 1 }, (_, i) => ({
    seasonNumber: season,
    episodeNumber: from + i,
    name: `Bölüm ${from + i}`,
    still: '',
  }))
}

describe('pickPreferredSource', () => {
  const sources: StreamSource[] = [
    makeSource({ id: 'alpha:1080p:1', provider: 'alpha', display: 'Alpha', quality: '1080p', lang: 'tr' }),
    makeSource({ id: 'alpha:720p:2', provider: 'alpha', display: 'Alpha', quality: '720p', lang: 'en' }),
    makeSource({ id: 'alpha:480p:3', provider: 'alpha', display: 'Alpha', quality: '480p', lang: 'tr' }),
    makeSource({ id: 'beta:1080p:4', provider: 'beta', display: 'Beta', quality: '1080p', lang: 'en' }),
  ]

  it('TestPickPreferredSourceMatchesProviderQualityAndLangExactly', () => {
    const picked = pickPreferredSource(sources, { provider: 'alpha', quality: '720p', lang: 'en' })
    expect(picked?.id).toBe('alpha:720p:2')
  })

  it('TestPickPreferredSourceComparesQualityAndLangCaseInsensitively', () => {
    const picked = pickPreferredSource(sources, { provider: 'alpha', quality: ' 1080P ', lang: 'TR' })
    expect(picked?.id).toBe('alpha:1080p:1')
  })

  it('TestPickPreferredSourceFallsBackToProviderPlusQuality', () => {
    // No language preference: the quality decides inside the provider.
    const picked = pickPreferredSource(sources, { provider: 'alpha', quality: '480p', lang: undefined })
    expect(picked?.id).toBe('alpha:480p:3')
  })

  it('TestPickPreferredSourceFallsBackToProviderPlusLang', () => {
    // No quality preference: the language decides inside the provider.
    const picked = pickPreferredSource(sources, { provider: 'alpha', quality: undefined, lang: 'en' })
    expect(picked?.id).toBe('alpha:720p:2')
  })

  it('TestPickPreferredSourceFallsBackToTheFirstSourceOfTheProvider', () => {
    // Neither the saved quality nor the language is on the provider any more:
    // the provider itself is still the choice, so its first row plays.
    const picked = pickPreferredSource(sources, { provider: 'alpha', quality: '2160p', lang: 'de' })
    expect(picked?.id).toBe('alpha:1080p:1')

    const providerOnly = pickPreferredSource(sources, { provider: 'beta' })
    expect(providerOnly?.id).toBe('beta:1080p:4')
  })

  it('TestPickPreferredSourceFallsBackToTheFirstRowOfAnAlreadyFilteredList', () => {
    // The targeted fetch is server-side filtered, so every row is already from
    // the provider that was asked for; the saved quality and language may be
    // gone (a re-encode), and the honest answer is the provider's first row.
    const filtered = [
      makeSource({ id: 'alpha:720p:5', provider: 'alpha', display: 'Alpha', quality: '720p', lang: 'en' }),
      makeSource({ id: 'alpha:480p:6', provider: 'alpha', display: 'Alpha', quality: '480p', lang: 'de' }),
    ]
    const picked = pickPreferredSource(filtered, { provider: 'alpha', quality: '2160p', lang: 'tr' })
    expect(picked?.id).toBe('alpha:720p:5')
  })

  it('TestPickPreferredSourceTakesTheFirstRowWhenTheProviderIsAbsent', () => {
    // A list the provider filter did not shape: nothing to prefer, so the
    // first returned row is the answer.
    const foreign = [
      makeSource({ id: 'gamma:720p:7', provider: 'gamma', display: 'Gamma', quality: '720p', lang: 'en' }),
      makeSource({ id: 'delta:480p:8', provider: 'delta', display: 'Delta', quality: '480p', lang: 'en' }),
    ]
    const picked = pickPreferredSource(foreign, { provider: 'alpha', quality: '2160p', lang: 'tr' })
    expect(picked?.id).toBe('gamma:720p:7')
  })

  it('TestPickPreferredSourceReturnsNullForAnEmptyList', () => {
    expect(pickPreferredSource([], { provider: 'alpha' })).toBeNull()
  })
})

describe('isWithinResumeWindow', () => {
  it('TestIsWithinResumeWindowAcceptsAFreshSavedSource', () => {
    const item = makeProgress({ source_provider: 'alpha', source_updated_at: iso(-5 * DAY) })
    expect(isWithinResumeWindow(item, NOW)).toBe(true)
  })

  it('TestIsWithinResumeWindowIncludesTheWindowEdgeExactly', () => {
    const item = makeProgress({ source_provider: 'alpha', source_updated_at: iso(-RESUME_WINDOW_MS) })
    expect(isWithinResumeWindow(item, NOW)).toBe(true)
  })

  it('TestIsWithinResumeWindowRejectsAnExpiredSavedSource', () => {
    const item = makeProgress({ source_provider: 'alpha', source_updated_at: iso(-15 * DAY) })
    expect(isWithinResumeWindow(item, NOW)).toBe(false)
  })

  it('TestIsWithinResumeWindowRejectsAnEmptyProvider', () => {
    expect(isWithinResumeWindow(makeProgress({ source_provider: '' }), NOW)).toBe(false)
    expect(isWithinResumeWindow(makeProgress({ source_provider: undefined }), NOW)).toBe(false)
  })

  it('TestIsWithinResumeWindowRejectsAnInvalidTimestamp', () => {
    expect(isWithinResumeWindow(makeProgress({ source_provider: 'alpha', updated_at: 'not-a-date' }), NOW)).toBe(false)
  })

  it('TestIsWithinResumeWindowRejectsAMissingTimestamp', () => {
    const item = makeProgress({ source_provider: 'alpha', updated_at: '' })
    expect(isWithinResumeWindow(item, NOW)).toBe(false)
  })

  it('TestIsWithinResumeWindowPrefersSourceUpdatedAtOverUpdatedAt', () => {
    // A fresh source pick must survive progress rows whose `updated_at` was
    // touched long ago (re-imported rows, migrated devices).
    const freshSource = makeProgress({
      source_provider: 'alpha',
      updated_at: iso(-20 * DAY),
      source_updated_at: iso(-5 * DAY),
    })
    expect(isWithinResumeWindow(freshSource, NOW)).toBe(true)

    // ...and an expired source pick is not revived by a recent progress write
    // (e.g. the row was re-saved by a device that has no source to name).
    const staleSource = makeProgress({
      source_provider: 'alpha',
      updated_at: iso(-DAY),
      source_updated_at: iso(-20 * DAY),
    })
    expect(isWithinResumeWindow(staleSource, NOW)).toBe(false)
  })
})

describe('resolveResumeSource', () => {
  it('TestResolveResumeSourceReturnsTheOpenMovieProgress', () => {
    const movieProgress = makeProgress({
      media_id: 'tmdb:movie:7',
      media_type: 'movie',
      season: 0,
      episode: 0,
      source_provider: 'alpha',
      source_quality: '1080p',
      source_lang: 'tr',
    })
    const resolved = resolveResumeSource(
      {},
      {
        type: 'movie',
        latest: movieProgress,
        progressMap: new Map([['0:0', movieProgress]]),
        episodes: [],
        nowMs: NOW,
      },
    )
    expect(resolved?.source_provider).toBe('alpha')
    expect(resolved?.source_quality).toBe('1080p')
  })

  it('TestResolveResumeSourceReturnsTheEpisodeInProgress', () => {
    const episodeProgress = makeProgress({
      season: 1,
      episode: 2,
      source_provider: 'alpha',
      source_quality: '1080p',
    })
    const resolved = resolveResumeSource(
      { season: 1, episode: 2 },
      {
        type: 'serie',
        latest: episodeProgress,
        progressMap: new Map([['1:2', episodeProgress]]),
        episodes: episodeList(),
        nowMs: NOW,
      },
    )
    expect(resolved?.source_provider).toBe('alpha')
  })

  it('TestResolveResumeSourceCarriesACompletedEpisodeProviderToTheNextOne', () => {
    // The viewer finished S1 B2 on `alpha`; the next episode should open on the
    // same provider without asking again.
    const completed = makeProgress({
      season: 1,
      episode: 2,
      completed: true,
      position_seconds: 2400,
      progress_percent: 100,
      next_season: 1,
      next_episode: 3,
      source_provider: 'alpha',
      source_quality: '1080p',
    })
    const viaPointer = resolveResumeSource(
      { season: 1, episode: 3 },
      {
        type: 'serie',
        latest: completed,
        progressMap: new Map([['1:2', completed]]),
        episodes: episodeList(),
        nowMs: NOW,
      },
    )
    expect(viaPointer?.source_provider).toBe('alpha')

    // Without the explicit next pointer, the flat episode order decides.
    const withoutPointer = completed
    withoutPointer.next_season = null
    withoutPointer.next_episode = null
    const viaOrder = resolveResumeSource(
      { season: 1, episode: 3 },
      {
        type: 'serie',
        latest: withoutPointer,
        progressMap: new Map([['1:2', withoutPointer]]),
        episodes: episodeList(),
        nowMs: NOW,
      },
    )
    expect(viaOrder?.source_provider).toBe('alpha')
  })

  it('TestResolveResumeSourceReturnsNullForAnExpiredEpisode', () => {
    const expired = makeProgress({
      season: 1,
      episode: 2,
      source_provider: 'alpha',
      updated_at: iso(-20 * DAY),
      source_updated_at: iso(-20 * DAY),
    })
    const resolved = resolveResumeSource(
      { season: 1, episode: 2 },
      {
        type: 'serie',
        latest: expired,
        progressMap: new Map([['1:2', expired]]),
        episodes: episodeList(),
        nowMs: NOW,
      },
    )
    expect(resolved).toBeNull()
  })

  it('TestResolveResumeSourceReturnsNullForAMovieWithoutFreshProgress', () => {
    // A completed movie has nothing to resume: the viewer is sent to the sheet.
    const completed = makeProgress({
      media_id: 'tmdb:movie:7',
      media_type: 'movie',
      season: 0,
      episode: 0,
      completed: true,
      position_seconds: 2400,
      progress_percent: 100,
      source_provider: 'alpha',
    })
    const resolved = resolveResumeSource(
      {},
      {
        type: 'movie',
        latest: completed,
        progressMap: new Map([['0:0', completed]]),
        episodes: [],
        nowMs: NOW,
      },
    )
    expect(resolved).toBeNull()
  })
})
