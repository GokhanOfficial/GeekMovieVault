import { useCallback, useEffect, useRef, useState } from 'react'
import { ChevronDown, Loader2 } from 'lucide-react'
import {
  getIntegrationUnmatched,
  type IntegrationProvider,
  type IntegrationStatus,
  type UnmatchedItem,
} from '../../api/tracking'
import { cn, formatDateTime, formatRelative } from '../../lib/utils'
import { serverText, useT } from '../../i18n'
import { withNode } from './withNode'
import { Button } from '../ui/button'
import { formatSyncResult, quotaLines, resultWarnings } from './syncStatus'

export interface SyncStatusCardProps {
  provider: IntegrationProvider
  status: IntegrationStatus
  /** A sync is under way, started here or reported by the server. */
  syncing: boolean
  retrying: boolean
  onRetryDead: () => void
}

function Moment({ kind, value }: { kind: 'lastChecked' | 'lastFullSync'; value: string | null | undefined }) {
  const t = useT()
  return (
    <span>
      {value
        ? withNode(
            (time) => t(`integrations.sync.${kind}`, { time }),
            <span title={formatDateTime(value)}>{formatRelative(value)}</span>,
          )
        : t(`integrations.sync.${kind}Never`)}
    </span>
  )
}

export function SyncStatusCard({ provider, status, syncing, retrying, onRetryDead }: SyncStatusCardProps) {
  const t = useT()
  const sync = status.sync ?? null
  const result = formatSyncResult(sync?.last_result)
  const warnings = resultWarnings(sync?.last_result)
  const quota = quotaLines(provider, sync)
  const pending = sync?.pending_outbox ?? 0
  const dead = sync?.dead_outbox ?? 0
  const failed = sync?.last_error ? sync : status
  const lastError = failed.last_error

  return (
    <section
      aria-label={t('integrations.sync.cardLabel')}
      data-testid={`sync-status-${provider}`}
      className="mt-3 max-w-[60ch] space-y-1.5 text-sm text-muted-foreground"
    >
      {/* Mounted before it has anything to say, so assistive tech announces the change. */}
      <p role="status" aria-live="polite" className={cn(!syncing && 'sr-only')}>
        {syncing && (
          <span className="inline-flex items-center gap-2 font-medium text-foreground">
            <Loader2 className="h-4 w-4 animate-spin" aria-hidden="true" />
            {t('integrations.sync.running')}
          </span>
        )}
      </p>

      <p className="flex flex-wrap gap-x-3">
        <Moment kind="lastChecked" value={sync?.last_checked_at} />
        <Moment kind="lastFullSync" value={sync?.last_full_sync_at} />
      </p>

      {result && <p data-testid={`sync-result-${provider}`}>{t('integrations.sync.lastResult', { result })}</p>}
      {warnings.length > 0 && (
        <ul aria-label={t('integrations.sync.warningsLabel')} className="list-disc space-y-0.5 pl-5 text-primary">
          {warnings.map((warning, index) => (
            <li key={`${index}-${warning}`}>{warning}</li>
          ))}
        </ul>
      )}

      {lastError && (
        <p role="note" className="break-words text-destructive [overflow-wrap:anywhere]">
          {t('integrations.row.lastError', {
            error: serverText(lastError, failed.last_error_code, failed.last_error_params),
          })}
        </p>
      )}

      {quota.length > 0 && (
        <ul aria-label={t('integrations.sync.quotaLabel')}>
          {quota.map((line) => (
            <li key={line.key} className={cn(line.warn && 'font-semibold text-primary')}>
              {line.text}
            </li>
          ))}
        </ul>
      )}

      {(pending > 0 || dead > 0) && (
        <div className="space-y-1">
          {pending > 0 && <p>{t('integrations.sync.pending', { count: pending })}</p>}
          {dead > 0 && (
            <p className="flex flex-wrap items-center gap-x-3">
              <span className="text-destructive">{t('integrations.sync.dead', { count: dead })}</span>
              {/* aria-disabled, not disabled: the click that starts the retry must not drop keyboard focus. */}
              <Button
                variant="secondary"
                size="sm"
                aria-disabled={retrying || undefined}
                className="aria-disabled:cursor-wait aria-disabled:opacity-50"
                onClick={() => {
                  if (!retrying) onRetryDead()
                }}
              >
                {retrying && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                {t('integrations.sync.retry')}
              </Button>
            </p>
          )}
        </div>
      )}

      {(sync?.unmatched_count ?? 0) > 0 && (
        <UnmatchedList provider={provider} count={sync?.unmatched_count ?? 0} />
      )}
    </section>
  )
}

function isSimklHistoryBlock({ reason, reason_code }: UnmatchedItem): boolean {
  // Servers that predate `reason_code` only send the sentence.
  return reason_code
    ? reason_code === 'simkl_history_removal_blocked'
    : Boolean(reason?.startsWith('SIMKL: izleme geçmişi olan başlık'))
}

type Loaded =
  | { state: 'idle' }
  | { state: 'loading' }
  | { state: 'error' }
  | { state: 'ready'; items: UnmatchedItem[]; forCount: number }

function UnmatchedList({ provider, count }: { provider: IntegrationProvider; count: number }) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const [loaded, setLoaded] = useState<Loaded>({ state: 'idle' })
  const controllerRef = useRef<AbortController | null>(null)
  const listId = `${provider}-unmatched`

  const load = useCallback(
    (forCount: number) => {
      controllerRef.current?.abort()
      const controller = new AbortController()
      controllerRef.current = controller
      setLoaded({ state: 'loading' })
      getIntegrationUnmatched(provider, controller.signal)
        .then((items) => {
          if (!controller.signal.aborted) setLoaded({ state: 'ready', items, forCount })
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted) return
          console.error('Eşlenemeyen öğeler yüklenemedi', err)
          setLoaded({ state: 'error' })
        })
    },
    [provider],
  )

  useEffect(
    () => () => {
      controllerRef.current?.abort()
    },
    [],
  )

  // A new sync changes what is on the list; fetch again if it is on screen.
  const stale = loaded.state === 'ready' && loaded.forCount !== count
  useEffect(() => {
    if (open && stale) load(count)
  }, [open, stale, count, load])

  const toggle = () => {
    const next = !open
    setOpen(next)
    if (next && (loaded.state === 'idle' || loaded.state === 'error')) load(count)
  }

  return (
    <div>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={listId}
        onClick={toggle}
        className="inline-flex min-h-11 items-center gap-1.5 rounded-md font-medium text-foreground underline-offset-4 hover:underline"
      >
        {t('integrations.unmatchedList.toggle', { count })}
        <ChevronDown
          className={cn('h-4 w-4 transition-transform', open && 'rotate-180')}
          aria-hidden="true"
        />
      </button>
      <div id={listId} hidden={!open}>
        {open && loaded.state === 'loading' && <p role="status">{t('common.loadingEllipsis')}</p>}
        {open && loaded.state === 'error' && (
          <p role="alert" className="text-destructive">
            {t('integrations.unmatchedList.loadFailed')}{' '}
            <button
              type="button"
              className="inline-flex min-h-11 items-center px-2 font-semibold underline underline-offset-4"
              onClick={() => load(count)}
            >
              {t('common.retry')}
            </button>
          </p>
        )}
        {open &&
          loaded.state === 'ready' &&
          (loaded.items.length === 0 ? (
            <p>{t('integrations.unmatchedList.empty')}</p>
          ) : (
            <ul aria-label={t('integrations.unmatchedList.label')} className="mt-1 max-h-72 space-y-2 overflow-y-auto pr-1">
              {loaded.items.map((item) => (
                <li key={item.remote_key}>
                  <span className="block break-words font-medium text-foreground [overflow-wrap:anywhere]">
                    {item.title || item.remote_key}
                  </span>
                  <span className="block break-words [overflow-wrap:anywhere]">
                    {item.reason ? `${serverText(item.reason, item.reason_code)} · ` : ''}
                    <time dateTime={item.seen_at}>{formatDateTime(item.seen_at)}</time>
                  </span>
                </li>
              ))}
            </ul>
          ))}
        {open &&
          loaded.state === 'ready' &&
          loaded.items.some(isSimklHistoryBlock) && (
            <p className="mt-2 text-sm">
              {t('integrations.unmatchedList.simklNote')}
            </p>
          )}
      </div>
    </div>
  )
}
