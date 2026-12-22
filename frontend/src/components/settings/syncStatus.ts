import type { IntegrationProvider, IntegrationSyncState, SyncResult } from '../../api/tracking'
import { parseDateTime } from '../../lib/utils'
import { serverText } from '../../i18n/errors'

/** A server count that is a real number, not null/undefined/NaN. */
function num(value: number | null | undefined): number | null {
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

export function formatCount(value: number): string {
  return new Intl.NumberFormat('tr-TR').format(value)
}

/**
 * "412 bölüm, 3 film içe aktarıldı · 37 gönderildi · 2 eşlenemedi".
 * Every key may be missing; an empty string means there is nothing to say.
 */
export function formatSyncResult(result: SyncResult | null | undefined): string {
  if (!result || typeof result !== 'object') return ''
  const groups: string[] = []

  const imported: string[] = []
  const episodes = num(result.pulled_episodes)
  const movies = num(result.pulled_movies)
  if (episodes !== null) imported.push(`${formatCount(episodes)} bölüm`)
  if (movies !== null) imported.push(`${formatCount(movies)} film`)
  if (imported.length > 0) groups.push(`${imported.join(', ')} içe aktarıldı`)

  const added = num(result.watchlist_added)
  const removed = num(result.watchlist_removed)
  const watchlist: string[] = []
  if (added) watchlist.push(`${formatCount(added)} eklendi`)
  if (removed) watchlist.push(`${formatCount(removed)} çıkarıldı`)
  if (watchlist.length > 0) groups.push(`izleme listesi: ${watchlist.join(', ')}`)

  const pushed = num(result.pushed)
  if (pushed !== null) groups.push(`${formatCount(pushed)} gönderildi`)

  const unmatched = num(result.unmatched)
  if (unmatched !== null) groups.push(`${formatCount(unmatched)} eşlenemedi`)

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

const TIER_LABELS: Record<string, string> = { free: 'Ücretsiz', pro: 'Pro', vip: 'VIP' }

export function formatTier(tier: string): string {
  return TIER_LABELS[tier.toLowerCase()] ?? tier.toUpperCase()
}

/** "08:00" in the viewer's own time zone; the date joins it when it is not today. */
export function formatResetTime(value: string | null | undefined, now: Date = new Date()): string | null {
  const date = parseDateTime(value)
  if (!date) return null
  const time = new Intl.DateTimeFormat('tr-TR', { hour: '2-digit', minute: '2-digit' }).format(date)
  if (date.toDateString() === now.toDateString()) return time
  const day = new Intl.DateTimeFormat('tr-TR', { day: 'numeric', month: 'short' }).format(date)
  return `${day} ${time}`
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
  const reset = formatResetTime(quota.reset_at, now)
  const lines: QuotaLine[] = []

  if (provider === 'simkl') {
    const left =
      remaining !== null && limit !== null
        ? `Bugün kalan: ${formatCount(remaining)} / ${formatCount(limit)}`
        : remaining !== null
          ? `Bugün kalan: ${formatCount(remaining)}`
          : limit !== null
            ? `Günlük limit: ${formatCount(limit)}`
            : null
    const parts = [left, tier && formatTier(tier), reset && `sıfırlanma ${reset}`].filter(
      (part): part is string => Boolean(part),
    )
    if (parts.length > 0) lines.push({ key: 'quota', text: parts.join(' · ') })
  }

  if (provider === 'trakt') {
    if (tier) lines.push({ key: 'vip', text: `VIP: ${tier.toLowerCase() === 'vip' ? 'Evet' : 'Hayır'}` })
    const used = num(sync.limits?.watchlist_used)
    const max = num(sync.limits?.watchlist_max)
    if (used !== null && max !== null && max > 0) {
      const warn = used / max > WATCHLIST_WARN_RATIO
      lines.push({
        key: 'watchlist',
        text: `İzleme listesi ${formatCount(used)} / ${formatCount(max)}${warn ? ' · limite yaklaşıyor' : ''}`,
        warn,
      })
    }
  }

  if (provider === 'mdblist') {
    const left =
      remaining !== null && limit !== null
        ? `Kalan istek: ${formatCount(remaining)} / ${formatCount(limit)}`
        : remaining !== null
          ? `Kalan istek: ${formatCount(remaining)}`
          : limit !== null
            ? `İstek limiti: ${formatCount(limit)}`
            : null
    const parts = [left, reset && `sıfırlanma ${reset}`].filter((part): part is string => Boolean(part))
    if (parts.length > 0) lines.push({ key: 'quota', text: parts.join(' · ') })
  }

  return lines
}
