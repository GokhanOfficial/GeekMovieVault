// The stream fan-out: ask every provider in a pool, answer with what arrived.
//
// The measured reality this is designed around (2026-10-26): resolving one
// movie took 4–18 s per provider and one series episode 8–43 s. Providers fail
// independently — a site is behind Cloudflare, a scrape layout changed, a
// request simply hangs. So:
//
//   - every provider gets its own deadline, so one silent socket cannot hold the
//     whole answer;
//   - the request has an absolute budget, so the viewer's spinner always ends;
//   - a provider that throws, times out or returns junk contributes one `failed`
//     entry and never fails the request — "no source found" is a normal answer
//     here, not an error;
//   - the answer is released early once enough usable candidates exist, because
//     a viewer does not care about the ninth provider when the second one gave a
//     1080p stream.
//
// What is deliberately NOT done: aborting the losing providers' sockets. The
// bundles take no AbortSignal, so there is nothing to abort through — racing a
// promise is the only boundary available. Rejecting the race after the fact is
// safe (the underlying promise keeps running, its own fetches are bounded by
// their own timeouts, and its rejection is pre-handled below so Node does not
// report an unhandled rejection), but reaching into Node's sockets to kill them
// would be a different, more fragile mechanism than the rest of this service
// uses.

import { normaliseStreams } from './normalize.js'

/** A provider that missed its own deadline. Distinguished so the failure text says "timeout". */
export class ProviderTimeout extends Error {
  constructor(label, ms) {
    super(`${label} exceeded ${ms}ms`)
    this.name = 'ProviderTimeout'
  }
}

const CUT_OFF_ENOUGH = 'cut off: enough results'
export const CUT_OFF_BUDGET = 'cut off: budget'

/**
 * withDeadline resolves with `promise`, or rejects with ProviderTimeout after ms.
 * An optional `stopSignal` promise can race alongside the deadline so streaming
 * callers release immediately when the client disconnects or the budget expires.
 *
 * `promise.catch(noop)` is attached first and is load-bearing: once the deadline
 * wins the race, the original promise has no handler of its own any more, and a
 * later rejection from it would surface as an unhandled rejection — which in
 * Node's default mode terminates the process. One slow provider would then take
 * the whole sidecar down minutes after the request that gave up on it.
 */
export function withDeadline(promise, ms, label, stopSignal) {
  promise.catch(() => {})
  let timer
  const deadline = new Promise((_, reject) => {
    timer = setTimeout(() => reject(new ProviderTimeout(label, ms)), ms)
    // A pending timer keeps the event loop alive. After an early stop the losers
    // may still be waiting out their deadline, and the process must still be
    // able to exit (and the shutdown path must not wait for them).
    if (typeof timer.unref === 'function') timer.unref()
  })
  const racers = stopSignal ? [promise, deadline, stopSignal] : [promise, deadline]
  return Promise.race(racers).finally(() => clearTimeout(timer))
}

// WIRE_FAILED is the fixed reason a caller sees for a provider that threw.
//
// The full message is logged instead (see `describeError` below and the `log`
// option), because bundle errors embed provider URLs with query tokens —
// measured 2026-10-27: `failed[0].error` came back as "scrape failed: GET
// https://secret.example/x.m3u8?token=abc123 returned 503". That string is
// destined for the Go API's logs and an operator's screen, so the credential
// would leave this process and travel. The caller gains nothing from the text:
// `provider` already says which one failed, and the reason's job is only to
// distinguish "broke" from "timed out".
export const WIRE_FAILED = 'provider failed'

export function describeError(e) {
  if (e instanceof ProviderTimeout) return 'timeout'
  if (e && typeof e.message === 'string' && e.message) {
    // For the log only. Bundle errors can be long stack-bearing strings.
    return e.message.slice(0, 200)
  }
  return 'failed'
}

export async function invokeProvider(call, provider, displayName) {
  const raw = await call(provider)
  if (!Array.isArray(raw)) {
    return { ok: false, error: 'returned no stream list' }
  }
  return { ok: true, streams: normaliseStreams(raw, provider.id, displayName) }
}

/**
 * fanOutStreams runs one provider pool concurrently and returns the merged view.
 *
 * Concurrency is capped rather than unbounded, and that is a measured decision,
 * not a cautious one. Firing all eleven movie providers at once was slower than
 * running a handful at a time: measured for TMDB movie 603 on the same host,
 * every bundle at once took 85.7 s for the pool to drain while four at a time
 * drained in 22–28 s. The bundles open many sockets each; past a few of them the
 * sites start rate-limiting and adding parallel providers mostly adds queueing. A
 * cap turns "more providers" back into "more chances of a fast answer" instead
 * of "more contention".
 *
 * The default is deliberately low (4). The honest warning for whoever tunes it:
 * the same three-provider request measured 14 s on one run and 20 s on the next,
 * and a full-pool run that answered in 19 s with six candidates was followed by
 * one that answered in 25 s with zero. That variance is the provider sites, not
 * this code, so any number chosen here is a starting point. What the cap does
 * guarantee is that the fan-out cannot be the thing that makes it worse.
 *
 * @param {object} opts
 * @param {{id:string}[]} opts.pool              providers to call, in output order
 * @param {(provider:object)=>Promise<unknown>} opts.call   invokes one bundle
 * @param {(provider:object)=>string} [opts.nameOf]  the manifest's display name for
 *        a provider. Separate from the pool entry's `id` because the id is the
 *        namespaced working key and the name is what a viewer reads.
 * @param {number} opts.perProviderMs           per-provider deadline
 * @param {number} opts.totalMs                 absolute budget for the request
 * @param {number} opts.earlyStop               usable-candidate count that ends the wait
 * @param {number} [opts.concurrency]           providers in flight at once
 * @param {(providerId:string, message:string)=>void} [opts.log]  receives the
 *        full failure text, which is deliberately NOT what the caller gets
 * @returns {Promise<{streams:object[], failed:{provider:string,error:string}[], cutOff:string|null}>}
 */
export async function fanOutStreams({
  pool,
  call,
  nameOf = () => '',
  perProviderMs,
  totalMs,
  earlyStop,
  concurrency = 4,
  log = () => {},
}) {
  /** @type {Map<string, {ok:boolean, streams?:object[], error?:string}>} */
  const settled = new Map()
  const collected = []
  const seenURLs = new Set()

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
    return { streams: [], failed: [], cutOff: null }
  }

  const budgetTimer = setTimeout(() => stop('budget'), totalMs)
  // unref: the request path always clears this, but a shutdown racing a fan-out
  // must not be held open by it.
  if (typeof budgetTimer.unref === 'function') budgetTimer.unref()

  let next = 0
  const workers = []

  async function worker() {
    while (next < pool.length) {
      // Checked before claiming work as well as after finishing it: once the
      // budget is gone or there are enough candidates, the remaining providers
      // are reported as cut off rather than started, which is what keeps the
      // answer inside the viewer's patience.
      if (stopReason !== null) return
      const provider = pool[next++]
      const id = provider.id
      const work = invokeProvider(call, provider, nameOf(provider))

      await withDeadline(work, perProviderMs, id).then(
        (result) => {
          settled.set(id, result)
          // A resolved-but-unusable answer takes the failure path here rather
          // than in the rejection handler, because it is not an exception: the
          // bundle returned cleanly, it just returned nothing we can use.
          if (!result.ok) return
          // Count only candidates that will actually appear in the answer: a
          // provider that returns the same URL as an earlier one adds nothing,
          // and letting duplicates reach the threshold would end the fan-out
          // early while the list stays short.
          for (const candidate of result.streams) {
            if (seenURLs.has(candidate.url)) continue
            seenURLs.add(candidate.url)
            collected.push(candidate)
          }
          if (collected.length >= earlyStop) stop('enough')
        },
        (error) => {
          // The evidence stays here; the caller gets the fixed reason. See
          // WIRE_FAILED above for the measurement behind the split.
          log(id, describeError(error))
          settled.set(id, { ok: false, error: error instanceof ProviderTimeout ? 'timeout' : WIRE_FAILED })
        }
      )
    }
  }

  const all = Promise.all(
    Array.from({ length: Math.min(concurrency, pool.length) }, () => worker())
  )
  await Promise.race([all, stopSignal])
  clearTimeout(budgetTimer)

  // Build the answer in pool order rather than completion order, so two requests
  // for the same title produce the same list. `settled` is keyed, so a provider
  // that finished after the stop still contributes its streams if it was among
  // the ones counted.
  const streams = []
  const failed = []
  for (const provider of pool) {
    const result = settled.get(provider.id)
    if (!result) {
      // Never answered within the window — either still queued behind the
      // concurrency cap, or in flight when the budget expired. The reason is part
      // of the answer because "we stopped early" and "we ran out of time" call for
      // different reactions on the caller's side: the first is normal, the second
      // says the pool is too slow to be useful.
      failed.push({
        provider: provider.id,
        error: stopReason === 'enough' ? CUT_OFF_ENOUGH : CUT_OFF_BUDGET,
      })
      continue
    }
    if (!result.ok) {
      failed.push({ provider: provider.id, error: result.error || 'failed' })
      continue
    }
    for (const candidate of result.streams) {
      streams.push(candidate)
    }
  }

  return { streams, failed, cutOff: stopReason }
}
