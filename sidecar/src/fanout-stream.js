// The streaming variant of the fan-out: answer each provider as it resolves.
//
// This is a second implementation beside `fanOutStreams`, not a rewrite of it.
// `POST /streams` must keep its exact behaviour — `/api/stream/play` uses it and
// it is the rollback path if the stream turns out to be wrong in production — so
// the two share the normaliser and the deadline helper and nothing else.
//
// Three differences from the JSON fan-out, each deliberate:
//
//  1. **No early stop.** `EARLY_STOP_RESULTS` exists to cut a 25 s budget short;
//     this path promises "the others are still searching" for up to 120 s, and
//     stopping at eight would make that promise a lie while also writing an
//     incomplete list to the cache. The cost is more provider load per title,
//     bounded by the concurrency cap.
//  2. **Events, not a final array.** Order of arrival is the contract; the client
//     appends rows as they come and never re-sorts.
//  3. **A client that leaves stops the START of new work**, not the work in
//     flight. The bundles take no AbortSignal, so there is nothing to cancel
//     through — see the note in fanout.js.

import {
  CUT_OFF_BUDGET,
  ProviderTimeout,
  WIRE_FAILED,
  describeError,
  invokeProvider,
  withDeadline,
} from './fanout.js'

const SKIP_BUDGET = 'budget'
const SKIP_UNAVAILABLE = 'unavailable'

/**
 * fanOutStreaming runs the pool and calls `onEvent` for each thing that happens.
 *
 * @param {object} opts
 * @param {{id:string, name?:string}[]} opts.pool
 * @param {(provider:object)=>Promise<unknown>} opts.call
 * @param {number} opts.perProviderMs
 * @param {number} opts.totalMs
 * @param {number} [opts.concurrency]
 * @param {(event:object)=>boolean} opts.onEvent  returns false when the sink is
 *        gone; the fan-out then stops starting new providers.
 * @param {()=>boolean} [opts.isStopped]  checked before each provider is started,
 *        so a client that closed the socket stops the queue immediately rather
 *        than after the current wave.
 * @param {(providerId:string, message:string)=>void} [opts.log]
 * @returns {Promise<{sources:object[], failed:object[], cutOff:string|null, providerCount:number}>}
 */
export async function fanOutStreaming({
  pool,
  call,
  perProviderMs,
  totalMs,
  concurrency = 6,
  onEvent,
  signal,
  isStopped = () => false,
  log = () => {},
}) {
  const started = Date.now()
  const at = () => Date.now() - started

  const sources = []
  const failed = []
  let cutOff = null
  let stopReason = null
  let resolveStop
  const stopSignal = new Promise((resolve) => {
    resolveStop = resolve
  })
  const stop = (reason) => {
    if (stopReason !== null) return
    stopReason = reason
    resolveStop(reason)
  }

  if (pool.length === 0) {
    return { sources, failed, cutOff: null, providerCount: 0 }
  }

  const disconnect = () => stop('client gone')
  if (signal?.aborted) disconnect()
  else signal?.addEventListener('abort', disconnect, { once: true })

  const budgetTimer = setTimeout(() => stop('budget'), totalMs)
  if (typeof budgetTimer.unref === 'function') budgetTimer.unref()

  let next = 0
  const inFlight = new Set()

  async function worker() {
    while (next < pool.length) {
      if (stopReason !== null) break
      // The client's departure is checked here, before a provider is claimed, so
      // a closed socket costs zero further provider requests.
      if (isStopped()) {
        stop('client gone')
        return
      }

      const provider = pool[next++]
      const id = provider.id
      const name = typeof provider.name === 'string' ? provider.name : ''

      if (!onEvent({ t: 'started', provider: id, at_ms: at() })) {
        stop('client gone')
        return
      }

      inFlight.add(provider)
      const work = invokeProvider(call, provider, name)

      const result = await withDeadline(work, perProviderMs, id, stopSignal).then(
        (value) => value,
        (error) => {
          log(id, describeError(error))
          return { ok: false, error: error instanceof ProviderTimeout ? 'timeout' : WIRE_FAILED }
        }
      )

      // The cutoff path has already reported unfinished work. Late resolutions
      // must not mutate the returned arrays or emit after the terminal event.
      if (stopReason !== null) return
      inFlight.delete(provider)

      if (!result.ok) {
        failed.push({ provider: id, at_ms: at(), error: result.error || 'failed' })
        onEvent({ t: 'failed', provider: id, error: result.error || 'failed', at_ms: at() })
        continue
      }

      let emitted = 0
      for (const candidate of result.streams) {
        sources.push(candidate)
        emitted++
        // `url` and `headers` ARE in this event, and that is not a leak: this
        // route's only client is the Go server, which turns the candidate into a
        // Source (no URL by construction) and proxies the bytes itself. Nothing
        // here is forwarded to a browser. Do not "clean this up" by removing the
        // fields — the Go side cannot build a playable candidate without them.
        onEvent({
          t: 'source',
          at_ms: at(),
          provider: id,
          provider_name: name,
          quality: candidate.quality,
          format: candidate.format,
          lang: candidate.lang,
          // The actual map, not a boolean: the brief lists `headers:bool` AND
          // `headers`, and Go needs the VALUES — several CDNs answer 403 without
          // the provider's Referer. An empty object is falsy-equivalent to the
          // client (`Object.keys(...).length === 0`), so one field serves both
          // readings and there is no second field to keep in sync.
          headers: candidate.headers || {},
          url: candidate.url,
        })
      }
      if (emitted === 0) {
        onEvent({ t: 'empty', provider: id, at_ms: at() })
      }
    }
  }

  const all = Promise.all(Array.from({ length: Math.min(concurrency, pool.length) }, () => worker()))
  try {
    await Promise.race([all, stopSignal])
  } finally {
    signal?.removeEventListener('abort', disconnect)
    clearTimeout(budgetTimer)
  }

  if (stopReason === 'budget') {
    for (const { id } of inFlight) {
      const failure = { provider: id, error: CUT_OFF_BUDGET, at_ms: at() }
      failed.push(failure)
      onEvent({ t: 'failed', ...failure })
    }
  }

  // Every provider not yet claimed never started. Reporting them keeps the
  // client's provider map honest: a row that never resolves is worse than a row
  // that says why it did not.
  if (stopReason === 'budget' || stopReason === 'client gone') {
    for (; next < pool.length; next++) {
      const provider = pool[next]
      failed.push({ provider: provider.id, at_ms: at(), error: CUT_OFF_BUDGET })
      if (stopReason === 'budget') {
        onEvent({ t: 'skipped', provider: provider.id, reason: SKIP_BUDGET })
      }
    }
  }
  cutOff = stopReason === 'budget' ? 'budget' : null

  return { sources, failed, cutOff, providerCount: pool.length }
}

export { SKIP_BUDGET, SKIP_UNAVAILABLE }
