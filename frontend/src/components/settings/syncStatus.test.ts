import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest'
import { makeIntegrationSync as makeSync } from '../../test/factories'
import { formatCount, formatResetTime, formatSyncResult, quotaLines, resultWarnings } from './syncStatus'

describe('formatSyncResult', () => {
  it('summarises a full result', () => {
    expect(
      formatSyncResult({
        pulled_episodes: 412,
        pulled_movies: 3,
        watchlist_added: 0,
        watchlist_removed: 0,
        unmatched: 2,
        pushed: 37,
        duration_ms: 3200,
      }),
    ).toBe('412 bölüm, 3 film içe aktarıldı · 37 gönderildi · 2 eşleştirilemedi')
  })

  it('names the watchlist changes only when there are some', () => {
    expect(formatSyncResult({ watchlist_added: 5, watchlist_removed: 1 })).toBe(
      'izleme listesi: 5 eklendi, 1 çıkarıldı',
    )
    expect(formatSyncResult({ watchlist_added: 0, watchlist_removed: 0 })).toBe('')
  })

  it('treats every key as optional', () => {
    expect(formatSyncResult({ pushed: 4 })).toBe('4 gönderildi')
    expect(formatSyncResult({ pulled_movies: 1000 })).toBe('1.000 film içe aktarıldı')
    expect(formatSyncResult({})).toBe('')
    expect(formatSyncResult(null)).toBe('')
    expect(formatSyncResult(undefined)).toBe('')
  })

  it('keeps only the warnings that are text', () => {
    expect(resultWarnings({ warnings: ['kota düşük', '', 'x'] })).toEqual(['kota düşük', 'x'])
    expect(resultWarnings({ warnings: null })).toEqual([])
    expect(resultWarnings(null)).toEqual([])
  })
})

describe('quota formatting', () => {
  beforeAll(() => {
    vi.stubEnv('TZ', 'Europe/Istanbul')
  })
  afterAll(() => {
    vi.unstubAllEnvs()
  })

  it('groups thousands the Turkish way', () => {
    expect(formatCount(9655)).toBe('9.655')
  })

  it('shows the reset in the viewer’s local time', () => {
    expect(formatResetTime('2026-12-19T05:00:00Z', new Date('2026-12-19T01:00:00Z'))).toBe('08:00')
    // Another calendar day adds the date.
    expect(formatResetTime('2026-12-20T05:00:00Z', new Date('2026-12-19T12:00:00Z'))).toMatch(/20 Ara.*08:00/)
    expect(formatResetTime(null)).toBeNull()
    expect(formatResetTime('not a date')).toBeNull()
  })

  it('formats the SIMKL daily quota with tier and reset', () => {
    const sync = makeSync({
      quota: { limit: 10000, remaining: 9655, reset_at: '2026-12-20T05:00:00Z', tier: 'vip' },
    })
    const [line] = quotaLines('simkl', sync, new Date('2026-12-20T01:00:00Z'))
    expect(line.text).toBe('Bugün kalan: 9.655 / 10.000 · VIP · sıfırlanma 08:00')
  })

  it('leaves out the SIMKL parts that are null', () => {
    expect(
      quotaLines('simkl', makeSync({ quota: { limit: 10000, remaining: null, reset_at: null, tier: 'free' } }))[0]
        .text,
    ).toBe('Günlük limit: 10.000 · Ücretsiz')
    expect(
      quotaLines('simkl', makeSync({ quota: { limit: null, remaining: 12, reset_at: null, tier: null } }))[0].text,
    ).toBe('Bugün kalan: 12')
    expect(quotaLines('simkl', makeSync())).toEqual([])
    expect(quotaLines('simkl', null)).toEqual([])
  })

  it('shows Trakt VIP and the watchlist use, warning past 90 %', () => {
    const ok = quotaLines('trakt', makeSync({ quota: { tier: 'free' }, limits: { watchlist_used: 120, watchlist_max: 250 } }))
    expect(ok).toEqual([
      { key: 'vip', text: 'VIP: Hayır' },
      { key: 'watchlist', text: 'İzleme listesi 120 / 250', warn: false },
    ])
    const vip = quotaLines('trakt', makeSync({ quota: { tier: 'vip' } }))
    expect(vip).toEqual([{ key: 'vip', text: 'VIP: Evet' }])

    const high = quotaLines('trakt', makeSync({ limits: { watchlist_used: 226, watchlist_max: 250 } }))
    expect(high[0]).toMatchObject({ warn: true })
    expect(high[0].text).toContain('limite yaklaşıyor')
    // Exactly 90 % is not past it.
    expect(quotaLines('trakt', makeSync({ limits: { watchlist_used: 225, watchlist_max: 250 } }))[0].warn).toBe(false)
  })

  it('hides the Trakt watchlist when its ceiling is unknown', () => {
    expect(quotaLines('trakt', makeSync({ limits: { watchlist_used: 40, watchlist_max: null } }))).toEqual([])
  })

  it('shows what MDBList reports', () => {
    expect(
      quotaLines('mdblist', makeSync({ quota: { limit: 1000, remaining: 640, reset_at: null, tier: null } }))[0].text,
    ).toBe('Kalan istek: 640 / 1.000')
    expect(quotaLines('mdblist', makeSync())).toEqual([])
  })
})
