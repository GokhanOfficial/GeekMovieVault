import { useState } from 'react'
import type { ProviderMetric } from '../../api/admin'
import { formatDateTime, formatRelative } from '../../lib/utils'
import { t, useT } from '../../i18n'
import { Button } from '../ui/button'
import { formatBytes } from './format'

const TOP = 10

/** Widths are shares of the busiest provider, so the list reads as one chart. */
function share(value: number, max: number): string {
  return max > 0 ? `${(value / max) * 100}%` : '0%'
}

function activityOf(row: ProviderMetric): string {
  const parts: string[] = []
  if (row.play_count > 0 || row.bytes_streamed > 0) {
    parts.push(t('admin.traffic.plays', { count: row.play_count, bytes: formatBytes(row.bytes_streamed) }))
  }
  if (row.download_count > 0 || row.bytes_downloaded > 0) {
    parts.push(t('admin.traffic.downloads', { count: row.download_count, bytes: formatBytes(row.bytes_downloaded) }))
  }
  return parts.join(', ') || t('admin.traffic.unused')
}

export function ProviderTraffic({ metrics }: { metrics: ProviderMetric[] }) {
  const [showAll, setShowAll] = useState(false)
  useT()
  const ranked = [...metrics].sort((a, b) => b.total_bytes - a.total_bytes)
  const visible = showAll ? ranked : ranked.slice(0, TOP)
  const max = ranked[0]?.total_bytes ?? 0

  return (
    <section aria-labelledby="provider-traffic">
      <div className="flex flex-wrap items-end justify-between gap-x-8 gap-y-3">
        <h2 id="provider-traffic" className="section-title">
          {t('admin.traffic.title')}
        </h2>
        <ul className="flex gap-5 text-sm text-muted-foreground">
          <li className="flex items-center gap-2">
            <span aria-hidden="true" className="h-2.5 w-2.5 rounded-full bg-primary" />
            {t('admin.traffic.watching')}
          </li>
          <li className="flex items-center gap-2">
            <span aria-hidden="true" className="h-2.5 w-2.5 rounded-full bg-[hsl(284_30%_58%)]" />
            {t('admin.traffic.downloading')}
          </li>
        </ul>
      </div>

      <ol className="mt-6 divide-y divide-border/60">
        {visible.map((row) => (
          <li
            key={row.provider_key}
            className="grid grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-6 gap-y-2 py-4 lg:grid-cols-[12rem_minmax(0,1fr)_7rem_19rem] lg:items-center"
          >
            <p className="truncate text-base font-semibold" title={row.provider_key}>
              {row.provider_name || row.provider_key}
            </p>

            <div
              aria-hidden="true"
              className="order-3 col-span-2 flex h-2.5 gap-0.5 lg:order-none lg:col-span-1"
            >
              {row.bytes_streamed > 0 && (
                <span
                  className="h-full min-w-[3px] rounded-sm bg-primary"
                  style={{ width: share(row.bytes_streamed, max) }}
                />
              )}
              {row.bytes_downloaded > 0 && (
                <span
                  className="h-full min-w-[3px] rounded-sm bg-[hsl(284_30%_58%)]"
                  style={{ width: share(row.bytes_downloaded, max) }}
                />
              )}
            </div>

            <p className="text-right font-display text-3xl font-bold leading-none">
              {formatBytes(row.total_bytes)}
            </p>

            <p className="order-4 col-span-2 text-sm text-muted-foreground lg:order-none lg:col-span-1">
              <span className="block">{activityOf(row)}</span>
              {row.last_used_at && (
                <span className="block" title={formatDateTime(row.last_used_at)}>
                  {t('admin.traffic.lastUsed', { time: formatRelative(row.last_used_at) })}
                </span>
              )}
            </p>
          </li>
        ))}
      </ol>

      {ranked.length > TOP && (
        <Button
          variant="secondary"
          className="mt-4"
          aria-expanded={showAll}
          onClick={() => setShowAll(!showAll)}
        >
          {showAll
            ? t('admin.traffic.showTop', { count: TOP })
            : t('admin.traffic.showAll', { count: ranked.length })}
        </Button>
      )}
    </section>
  )
}
