import { useCallback, useEffect, useRef, useState } from 'react'
import type { IntegrationProvider, IntegrationStatus } from '../../api/tracking'

export const SYNC_POLL_MS = 3_000
export const SYNC_POLL_MAX_MS = 3 * 60 * 1000
/** After the fast window the server may still say `running`; keep looking, slowly, until it stops. */
export const SYNC_SLOW_POLL_MS = 30_000

function isCancel(err: unknown): boolean {
  const { name, code } = (err ?? {}) as { name?: string; code?: string }
  return name === 'AbortError' || name === 'CanceledError' || code === 'ERR_CANCELED'
}

export type SyncOutcome = 'done' | 'timeout'
type PerProvider<T> = Partial<Record<IntegrationProvider, T>>

interface Options {
  /** Loads the current statuses without disturbing the page; rejects on failure. */
  refresh: () => Promise<Record<IntegrationProvider, IntegrationStatus>>
  onFinished: (provider: IntegrationProvider, outcome: SyncOutcome) => void
}

/**
 * Follows background syncs. The server starts them and answers at once, so the
 * outcome only shows in `sync.running` of the list: poll it every 3 s, for at
 * most 3 minutes, then every 30 s while the server still reports it running, so
 * the spinner cannot outlive the sync. Also owns the "try again in N s" countdown after a 429.
 * Every timer is cleared on unmount.
 */
export function useSyncRunner({ refresh, onFinished }: Options) {
  const [syncing, setSyncing] = useState<PerProvider<boolean>>({})
  const [cooldowns, setCooldowns] = useState<PerProvider<number>>({})
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const polling = useRef(false)
  const watched = useRef(new Map<IntegrationProvider, { deadline: number; slow: boolean }>())
  const alive = useRef(true)
  const latest = useRef({ refresh, onFinished })

  useEffect(() => {
    latest.current = { refresh, onFinished }
  })

  useEffect(() => {
    alive.current = true
    const pending = watched.current
    return () => {
      alive.current = false
      if (timer.current !== null) clearTimeout(timer.current)
      timer.current = null
      pending.clear()
    }
  }, [])

  const schedule = useCallback(function schedulePoll() {
    if (polling.current || !alive.current || !watched.current.size) return
    if (timer.current !== null) clearTimeout(timer.current)
    const fast = Array.from(watched.current.values()).some((state) => !state.slow)
    timer.current = setTimeout(async () => {
      timer.current = null
      polling.current = true
      // An action may start a new sync while this snapshot is in flight.
      const snapshot = new Map(watched.current)
      let statuses: Awaited<ReturnType<Options['refresh']>> | undefined
      let cancelled = false
      try {
        statuses = await latest.current.refresh()
      } catch (err) {
        cancelled = isCancel(err)
      } finally {
        polling.current = false
      }
      if (!alive.current) return
      for (const [provider, state] of snapshot) {
        if (watched.current.get(provider) !== state) continue
        const done = statuses && statuses[provider]?.sync?.running !== true
        if (done) watched.current.delete(provider)
        else if (!cancelled && !state.slow && Date.now() >= state.deadline) state.slow = true
        else continue
        setSyncing((prev) => ({ ...prev, [provider]: false }))
        latest.current.onFinished(provider, done ? 'done' : 'timeout')
      }
      schedulePoll()
    }, fast ? SYNC_POLL_MS : SYNC_SLOW_POLL_MS)
  }, [])

  const watch = useCallback(
    (provider: IntegrationProvider) => {
      if (watched.current.get(provider)?.slow === false) return
      watched.current.set(provider, { deadline: Date.now() + SYNC_POLL_MAX_MS, slow: false })
      setSyncing((prev) => ({ ...prev, [provider]: true }))
      schedule()
    },
    [schedule],
  )

  const startCooldown = useCallback((provider: IntegrationProvider, seconds: number) => {
    setCooldowns((prev) => ({ ...prev, [provider]: Math.max(0, Math.ceil(seconds)) }))
  }, [])

  const cooling = Object.values(cooldowns).some((seconds) => (seconds ?? 0) > 0)
  useEffect(() => {
    if (!cooling) return
    const id = setInterval(() => {
      setCooldowns((prev) => {
        const next: PerProvider<number> = {}
        for (const [provider, seconds] of Object.entries(prev) as [IntegrationProvider, number][]) {
          if (seconds > 1) next[provider] = seconds - 1
        }
        return next
      })
    }, 1000)
    return () => clearInterval(id)
  }, [cooling])

  return { syncing, cooldowns, watch, startCooldown }
}
