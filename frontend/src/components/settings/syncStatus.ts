import type { IntegrationProvider, IntegrationSyncState, SyncResult } from '../../api/tracking'
import { parseDateTime } from '../../lib/utils'
import { formatDate, formatNumber, serverText, t } from '../../i18n'

/** A server count that is a real number, not null/undefined/NaN. */
function num(value: number | null | undefined): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

export function formatCount(value: number): string {
  return formatNumber(value)
}

/**
 * "412 bölüm, 3 film içe aktarıldı · 37 gönderildi · 2 eşlenemedi".
 * Every key may be missing; an empty string means there is nothing to say.
 */
export function formatSyncResult(result: SyncResult | null | undefined): string {
  if (!result || typeof result !== 'object') return ''
  const groups: string[] = []

  const episodes = num(result.pulled_episodes)
  const movies = num(result.pulled_movies)
  if (episodes !== null && movies !== null) {
    groups.push(
      t('integrations.sync.importedBoth', {
        episodes: t('integrations.sync.episodeCount', { count: episodes }),
        movies: t('integrations.sync.movieCount', { count: movies }),
      }),
    )
  } else if (episodes !== null) {
    groups.push(t('integrations.sync.importedEpisodes', { count: episodes }))
  } else if (movies !== null) {
    groups.push(t('integrations.sync.importedMovies', { count: movies }))
  }

  const added = num(result.watchlist_added)
  const removed = num(result.watchlist_removed)
  if (added && removed) {
    groups.push(
      t('integrations.sync.watchlistBoth', {
        added: t('integrations.sync.addedCount', { count: added }),
        removed: t('integrations.sync.removedCount', { count: removed }),
      }),
    )
  } else if (added) {
    groups.push(t('integrations.sync.watchlistAdded', { count: added }))
  } else if (removed) {
    groups.push(t('integrations.sync.watchlistRemoved', { count: removed }))
  }

  const pushed = num(result.pushed)
  if (pushed !== null) groups.push(t('integrations.sync.pushed', { count: pushed }))

  const unmatched = num(result.unmatched)
  if (unmatched !== null) groups.push(t('integrations.sync.unmatched', { count: unmatched }))

  return groups.join(' · ')
}

export function resultWarnings(result: SyncResult | null | undefined): string[] {
  const warnings = result?.warnings
  if (!Array.isArray(warnings)) return []
  return warnings.flatMap((warning, index) =>
    typeof warning === 'string' && warning !== ''
      ? [serverText(warning, result?.warning_codes?.[index], result?.warning_params?.[index])]
      : [],
  )
}

const TIER_NAMES: Record<string, string> = { pro: 'Pro', vip: 'VIP' }

export function formatTier(tier: string): string {
  const id = tier.toLowerCase()
  return id === 'free' ? t('integrations.quota.tierFree') : (TIER_NAMES[id] ?? tier.toUpperCase())
}

/** "08:00" in the viewer's own time zone; the date joins it when it is not today. */
export function formatResetTime(value: string | null | undefined, now: Date = new Date()): string | null {
  const date = parseDateTime(value)
  if (!date) return null
  const time = formatDate(date, { hour: '2-digit', minute: '2-digit' })
  if (date.toDateString() === now.toDateString()) return time
  const day = formatDate(date, { day: 'numeric', month: 'short' })
  return t('integrations.quota.resetDayTime', { day, time })
}

export interface QuotaLine {
  key: string
  text: string
  /** Close to the ceiling: shown with emphasis and a word, not colour alone. */
  warn?: boolean
}

/** Share of the watchlist limit at which the card starts to warn. */
export const WATCHLIST_WARN_RATIO = 0.9

/** The quota lines for one service. A part whose values are null is left out. */
export function quotaLines(
  provider: IntegrationProvider,
  sync: IntegrationSyncState | null | undefined,
  now: Date = new Date(),
): QuotaLine[] {
  if (!sync) return []
  const quota = sync.quota ?? {}
  const remaining = num(quota.remaining)
  const limit = num(quota.limit)
  const tier = typeof quota.tier === 'string' && quota.tier !== '' ? quota.tier : null
  const resetTime = formatResetTime(quota.reset_at, now)
  const reset = resetTime && t('integrations.quota.reset', { time: resetTime })
  const lines: QuotaLine[] = []

  if (provider === 'simkl') {
    const left =
      remaining !== null && limit !== null
        ? t('integrations.quota.todayOfLimit', { remaining: formatCount(remaining), limit: formatCount(limit) })
        : remaining !== null
          ? t('integrations.quota.today', { count: remaining })
          : limit !== null
            ? t('integrations.quota.dailyLimit', { count: limit })
            : null
    const parts = [left, tier && formatTier(tier), reset].filter((part): part is string => Boolean(part))
    if (parts.length > 0) lines.push({ key: 'quota', text: parts.join(' · ') })
  }

  if (provider === 'trakt') {
    if (tier) {
      const vip = tier.toLowerCase() === 'vip'
      lines.push({ key: 'vip', text: vip ? t('integrations.quota.vipYes') : t('integrations.quota.vipNo') })
    }
    const used = num(sync.limits?.watchlist_used)
    const max = num(sync.limits?.watchlist_max)
    if (used !== null && max !== null && max > 0) {
      const warn = used / max > WATCHLIST_WARN_RATIO
      const counts = { used: formatCount(used), max: formatCount(max) }
      lines.push({
        key: 'watchlist',
        text: warn ? t('integrations.quota.watchlistNearLimit', counts) : t('integrations.quota.watchlist', counts),
        warn,
      })
    }
  }

  if (provider === 'mdblist') {
    const left =
      remaining !== null && limit !== null
        ? t('integrations.quota.requestsOfLimit', { remaining: formatCount(remaining), limit: formatCount(limit) })
        : remaining !== null
          ? t('integrations.quota.requests', { count: remaining })
          : limit !== null
            ? t('integrations.quota.requestLimit', { count: limit })
            : null
    const parts = [left, reset].filter((part): part is string => Boolean(part))
    if (parts.length > 0) lines.push({ key: 'quota', text: parts.join(' · ') })
  }

  return lines
}
