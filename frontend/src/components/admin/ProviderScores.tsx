import { useMemo, useState } from 'react'
import type { ProviderScore } from '../../api/admin'
import { formatDateTime, formatRelative } from '../../lib/utils'
import { compare, t, useLanguage, useT } from '../../i18n'
import { Badge, type BadgeProps } from '../ui/badge'
import { Button } from '../ui/button'
import { formatLatencyMs, formatPercent, formatScore } from './format'

const TOP = 10

type MediaFilter = 'all' | 'movie' | 'series' | 'anime'

const MEDIA_FILTERS: readonly MediaFilter[] = ['all', 'movie', 'series', 'anime']

function normalizeMediaType(mediaType: string): string {
  return mediaType === 'serie' ? 'series' : mediaType
}

function mediaTypeLabel(mediaType: string): string {
  const type = normalizeMediaType(mediaType)
  return type === 'movie' || type === 'series' || type === 'anime' ? t(`admin.mediaType.${type}`) : mediaType
}

function statusMeta(status: string): {
  label: string
  variant: NonNullable<BadgeProps['variant']>
  barClass: string
} {
  switch (status) {
    case 'active':
      return { label: t('admin.scores.active'), variant: 'default', barClass: 'bg-primary' }
    case 'explore':
      return { label: t('admin.scores.explore'), variant: 'secondary', barClass: 'bg-foreground/45' }
    case 'dead':
      return { label: t('admin.scores.dead'), variant: 'destructive', barClass: 'bg-destructive/75' }
    default:
      return { label: status || t('admin.scores.unknown'), variant: 'outline', barClass: 'bg-muted-foreground/50' }
  }
}

function share(value: number, max: number): string {
  if (!Number.isFinite(value) || value <= 0 || !Number.isFinite(max) || max <= 0) return '0%'
  return `${Math.min(100, (value / max) * 100)}%`
}

function attemptsOf(row: ProviderScore): string {
  if (row.attempts <= 0) return t('admin.scores.notTried')
  const parts = [
    t('admin.scores.attempts', { count: row.attempts }),
    t('admin.scores.successes', { count: row.successes }),
    t('admin.scores.empties', { count: row.empties }),
    t('admin.scores.timeouts', { count: row.timeouts }),
  ]
  if (row.failures > 0) {
    parts.push(t('admin.scores.failures', { count: row.failures }))
  }
  return parts.join(' · ')
}

export function ProviderScores({ scores }: { scores: ProviderScore[] }) {
  const [mediaFilter, setMediaFilter] = useState<MediaFilter>('all')
  const [showAll, setShowAll] = useState(false)
  useT()
  // The tie-break by name collates by language.
  const language = useLanguage()

  const ranked = useMemo(() => {
    const filtered =
      mediaFilter === 'all'
        ? scores
        : scores.filter((row) => normalizeMediaType(row.media_type) === mediaFilter)

    return [...filtered].sort((a, b) => {
      if (b.score !== a.score) return b.score - a.score
      if (b.ewma_hit !== a.ewma_hit) return b.ewma_hit - a.ewma_hit
      if (a.ewma_latency_ms !== b.ewma_latency_ms) return a.ewma_latency_ms - b.ewma_latency_ms
      return compare(a.provider_name || a.provider_key, b.provider_name || b.provider_key)
    })
    // `language` is what the case folding and collation above follow.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [scores, mediaFilter, language])

  const visible = showAll ? ranked : ranked.slice(0, TOP)
  const maxScore = ranked[0]?.score ?? 0

  return (
    <section aria-labelledby="provider-scores">
      <div className="flex flex-wrap items-end justify-between gap-x-8 gap-y-3">
        <h2 id="provider-scores" className="section-title">
          {t('admin.scores.title')}
        </h2>
        <div role="group" aria-label={t('admin.scores.filterLabel')} className="flex flex-wrap items-center gap-2">
          {MEDIA_FILTERS.map((option) => (
            <button
              key={option}
              type="button"
              className="chip min-h-11"
              aria-pressed={mediaFilter === option}
              onClick={() => {
                setMediaFilter(option)
                setShowAll(false)
              }}
            >
              {t(`admin.mediaType.${option}`)}
            </button>
          ))}
        </div>
      </div>

      {ranked.length === 0 ? (
        <p className="py-8 text-sm text-muted-foreground">{t('admin.scores.empty')}</p>
      ) : (
        <>
          <ol className="mt-6 divide-y divide-border/60">
            {visible.map((row) => {
              const status = statusMeta(row.status)
              return (
                <li
                  key={`${row.provider_key}:${row.media_type}`}
                  className="grid grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-6 gap-y-2 py-4 lg:grid-cols-[14rem_minmax(0,1fr)_6.5rem_22rem] lg:items-center"
                >
                  <div className="min-w-0 space-y-1.5">
                    <p className="truncate text-base font-semibold" title={row.provider_key}>
                      {row.provider_name || row.provider_key}
                    </p>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge variant={status.variant}>{status.label}</Badge>
                      {mediaFilter === 'all' && (
                        <Badge variant="outline">{mediaTypeLabel(row.media_type)}</Badge>
                      )}
                    </div>
                  </div>

                  <div
                    aria-hidden="true"
                    className="order-3 col-span-2 flex h-2.5 gap-0.5 lg:order-none lg:col-span-1"
                  >
                    {row.score > 0 && (
                      <span
                        className={`h-full min-w-[3px] rounded-sm ${status.barClass}`}
                        style={{ width: share(row.score, maxScore) }}
                      />
                    )}
                  </div>

                  <p
                    className="text-right font-display text-3xl font-bold leading-none tabular-nums"
                    title={t('admin.scores.score', { score: formatScore(row.score) })}
                  >
                    {formatScore(row.score)}
                  </p>

                  <p className="order-4 col-span-2 text-sm text-muted-foreground lg:order-none lg:col-span-1">
                    <span className="block text-foreground/90">
                      {t('admin.scores.hitAndLatency', {
                        rate: formatPercent(row.ewma_hit),
                        latency: formatLatencyMs(row.ewma_latency_ms),
                      })}
                    </span>
                    <span className="block">{attemptsOf(row)}</span>
                    {row.last_attempt_at && (
                      <span className="block" title={formatDateTime(row.last_attempt_at)}>
                        {t('admin.scores.lastAttempt', { time: formatRelative(row.last_attempt_at) })}
                      </span>
                    )}
                  </p>
                </li>
              )
            })}
          </ol>

          {ranked.length > TOP && (
            <Button
              variant="secondary"
              className="mt-4"
              aria-expanded={showAll}
              onClick={() => setShowAll(!showAll)}
            >
              {showAll
                ? t('admin.scores.showTop', { count: TOP })
                : t('admin.scores.showAll', { count: ranked.length })}
            </Button>
          )}
        </>
      )}
    </section>
  )
}
