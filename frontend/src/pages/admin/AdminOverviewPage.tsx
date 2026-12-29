import { useCallback, useEffect, useRef, useState } from 'react'
import axios from 'axios'
import { getAdminOverview, type AdminOverview } from '../../api/admin'
import { ProviderScores } from '../../components/admin/ProviderScores'
import { ProviderTraffic } from '../../components/admin/ProviderTraffic'
import { formatCount, formatGigabytes } from '../../components/admin/format'
import { Button } from '../../components/ui/button'
import { EmptyState } from '../../components/ui/empty-state'
import { Skeleton } from '../../components/ui/skeleton'
import { useDocumentTitle } from '../../hooks/useDocumentTitle'
import { useRevalidateOnFocus } from '../../hooks/useRevalidateOnFocus'
import { useT } from '../../i18n'

/**
 * Why the numbers are missing. `forbidden` and `failed` were one boolean, so a
 * user who is not an admin was told the dashboard could not be loaded — a
 * server-side truth they cannot act on. User management is deliberately on
 * its own route: it is an independent endpoint, and hiding it behind a failing
 * overview took the whole admin surface away on a single 429 or 500.
 */
type OverviewError = 'forbidden' | 'failed' | null

function Stat({ label, value, detail }: { label: string; value: string; detail?: string }) {
  return (
    <div className="flex flex-col">
      <dt className="order-2 mt-2 text-base">{label}</dt>
      <dd className="order-1 whitespace-nowrap font-display text-[clamp(3rem,5vw,4.75rem)] font-extrabold leading-[0.85]">
        {value}
      </dd>
      {detail && <dd className="order-3 text-sm text-muted-foreground">{detail}</dd>}
    </div>
  )
}

export default function AdminOverviewPage() {
  const t = useT()
  useDocumentTitle(t('admin.layout.title'))
  const [data, setData] = useState<AdminOverview | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<OverviewError>(null)

  const [attempt, setAttempt] = useState(0)
  const controllerRef = useRef<AbortController | null>(null)

  const load = useCallback((silent: boolean) => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    if (!silent) {
      setLoading(true)
      setError(null)
    }
    getAdminOverview(controller.signal, silent ? { background: true } : undefined)
      .then((res) => {
        if (controller.signal.aborted || controllerRef.current !== controller) return
        setData(res.data)
        setError(null)
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted || controllerRef.current !== controller) return
        console.error('Admin özeti yüklenemedi', err)
        if (silent) return
        const status = axios.isAxiosError(err) ? (err.response?.status ?? null) : null
        setError(status === 401 || status === 403 ? 'forbidden' : 'failed')
      })
      .finally(() => {
        if (!controller.signal.aborted && controllerRef.current === controller) setLoading(false)
      })
  }, [])

  useEffect(() => {
    load(false)
    return () => controllerRef.current?.abort()
  }, [attempt, load])

  useRevalidateOnFocus(() => load(true), { enabled: !loading })

  if (error === 'forbidden') {
    return (
      <EmptyState
        role="alert"
        title={t('admin.overview.forbiddenTitle')}
        description={t('admin.overview.forbiddenDescription')}
      />
    )
  }

  if (error === 'failed') {
    return (
      <EmptyState
        role="alert"
        title={t('admin.overview.failedTitle')}
        description={t('admin.overview.failedDescription')}
        action={<Button onClick={() => setAttempt((n) => n + 1)}>{t('common.retry')}</Button>}
      />
    )
  }

  if (loading || !data) {
    return (
      <div aria-busy="true">
        <div className="grid grid-cols-2 gap-x-6 gap-y-10 md:grid-cols-3 xl:grid-cols-5">
          {Array.from({ length: 5 }, (_, index) => (
            <div key={index} className="space-y-3">
              <Skeleton className="h-16 w-28" />
              <Skeleton className="h-5 w-24" />
            </div>
          ))}
        </div>
        <Skeleton className="mt-16 h-72" />
      </div>
    )
  }

  const providerMetrics = Array.isArray(data.provider_metrics) ? data.provider_metrics : []
  const providerScores = Array.isArray(data.provider_scores) ? data.provider_scores : []

  return (
    <div className="space-y-16 lg:space-y-20">
      <dl className="grid grid-cols-2 gap-x-6 gap-y-10 md:grid-cols-3 xl:grid-cols-5">
        <Stat
          label={t('admin.overview.users', { count: data.user_count })}
          value={formatCount(data.user_count)}
          detail={t('admin.overview.admins', { count: data.admin_count })}
        />
        <Stat
          label={t('admin.overview.transfer')}
          value={formatGigabytes(data.total_downloaded_gb)}
          detail={t('admin.overview.allUsers')}
        />
        <Stat
          label={t('admin.overview.downloads', { count: data.total_downloads })}
          value={formatCount(data.total_downloads)}
          detail={t('admin.overview.completedSessions', { count: data.total_downloads })}
        />
        <Stat
          label={t('admin.overview.openStreams', { count: data.active_stream_sessions })}
          value={formatCount(data.active_stream_sessions)}
          detail={t('admin.overview.now')}
        />
        <Stat
          label={t('admin.overview.pageVisits', { count: data.total_page_visits })}
          value={formatCount(data.total_page_visits)}
          detail={t('admin.overview.detailViews', { count: data.total_page_visits })}
        />
      </dl>

      {providerMetrics.length > 0 && <ProviderTraffic metrics={providerMetrics} />}
      {providerScores.length > 0 && <ProviderScores scores={providerScores} />}
    </div>
  )
}
