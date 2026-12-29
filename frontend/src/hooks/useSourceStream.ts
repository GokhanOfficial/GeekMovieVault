import { useCallback, useEffect, useRef, useState } from 'react'
import { bodyText, t, useT } from '../i18n'
import { probeSources, type MediaType, type SourceInfo, type StreamSource } from '../api/media'
import { languageHeader } from '../api/languageHeader'
import { pauseUnfinishedImages } from '../lib/cancelImage'

/**
 * The progressive source stream: GET /api/media/media/{id}/sources/stream.
 *
 * Why this exists beside `useSources`: that hook waits for one JSON body, which
 * means the viewer sees nothing for up to the whole fan-out budget. This one
 * reads NDJSON and appends each row as its provider answers, so a provider that
 * replies in two seconds is clickable in two seconds.
 *
 * Three rules that are easy to get wrong and were each a bug in the design
 * before it was written down:
 *
 *  1. **Status and Content-Type are checked BEFORE parsing.** A 401 or a 429 from
 *     this route is JSON, and reading it as NDJSON yields zero events — which is
 *     indistinguishable from "this title has no sources". That misdiagnosis is
 *     the reason this phase exists, so it gets its own branch.
 *  2. **Rows are never re-sorted.** They append in arrival order, and only a
 *     provider's own batch keeps its internal order. Re-sorting on every event
 *     moves rows under the reader's cursor mid-click.
 *  3. **A provider that answered with nothing DISAPPEARS.** `empty` and `failed`
 *     remove it from the map. Leaving a "searching" row spinning forever is worse
 *     than not showing it, and it is the state a viewer reads as "still loading".
 *
 * Abort is explicit: `reset()` aborts the reader rather than dropping the
 * reference (a dropped reader keeps the connection, and HTTP/1.1 allows six per
 * origin — one of them held for 120 s is a sixth of the tab's budget).
 */

/** What the UI knows about one provider in the pool. */
export type ProviderState = 'waiting' | 'fetching' | 'ready'

export interface StreamProvider {
  /** The namespaced working key a row's `provider` matches. */
  key: string
  /** The manifest's human name for it. */
  display: string
  state: ProviderState
}

export type StreamStatus = 'idle' | 'waiting' | 'streaming' | 'done' | 'error'

export interface SourceStreamState {
  status: StreamStatus
  /** The pool, in the order `ready` announced it. Empty until `ready` arrives. */
  providers: StreamProvider[]
  /** Rows, in arrival order. Never re-sorted. */
  sources: StreamSource[]
  /** Providers that answered with nothing or failed, for the quiet "some missing" line. */
  missing: string[]
  /** True when `done` reported a cut-off or any failure. */
  partial: boolean
  /** True when the answer came from the cache; the proof a second visit was free. */
  cached: boolean
  /** A pre-stream or transport failure. Empty when the stream itself answered. */
  error: string
}

export interface UseSourceStream extends SourceStreamState {
  /** Starts the stream for one title (and one episode, if given). Idempotent per target. */
  start: (mediaId: string, type: MediaType, episode?: { season: number; episode: number }) => void
  /** Aborts the reader and returns to idle. */
  reset: () => void
  /** The target currently being streamed, so a caller can tell whether a retry is needed. */
  target: { mediaId: string; type: MediaType; season?: number; episode?: number } | null
}

const IDLE: SourceStreamState = {
  status: 'idle',
  providers: [],
  sources: [],
  missing: [],
  partial: false,
  cached: false,
  error: '',
}

/** One line as the relay sends it. Only the fields this hook reads. */
interface WireEvent {
  t?: string
  providers?: { key?: string; display?: string }[]
  total?: number
  provider?: string
  /** A provider's fixed failure string. Not shown to the viewer (the row is removed). */
  error?: string
  source?: StreamSource
  count?: number
  partial?: boolean
  cut_off?: string
  cached?: boolean
}

export function useSourceStream(): UseSourceStream {
  const [state, setState] = useState<SourceStreamState>(IDLE)
  const [target, setTarget] = useState<UseSourceStream['target']>(null)
  const controllerRef = useRef<AbortController | null>(null)
  const artworkHoldRef = useRef<(() => void) | null>(null)
  // The message of a failure, produced on each render so it follows the language.
  const [failure, setFailure] = useState<{ message: () => string } | null>(null)
  useT()

  const releaseArtwork = useCallback(() => {
    artworkHoldRef.current?.()
    artworkHoldRef.current = null
  }, [])

  // One cleanup for every path out. An unmount during the stream must not leave a
  // connection held for the rest of its 120 s budget.
  useEffect(
    () => () => {
      controllerRef.current?.abort()
      releaseArtwork()
    },
    [releaseArtwork],
  )

  const reset = useCallback(() => {
    controllerRef.current?.abort()
    controllerRef.current = null
    releaseArtwork()
    setTarget(null)
    setFailure(null)
    setState(IDLE)
  }, [releaseArtwork])

  const start = useCallback((mediaId: string, type: MediaType, episode?: { season: number; episode: number }) => {
    controllerRef.current?.abort()
    releaseArtwork()
    const controller = new AbortController()
    controllerRef.current = controller
    let expired = false
    let hold: (() => void) | null = null
    hold = pauseUnfinishedImages(10_000, {
      onExpire: () => {
        expired = true
        if (artworkHoldRef.current === hold) artworkHoldRef.current = null
      },
    })
    artworkHoldRef.current = expired ? null : hold
    const releaseHold = () => {
      hold?.()
      if (artworkHoldRef.current === hold) artworkHoldRef.current = null
    }

    const nextTarget = { mediaId, type, season: episode?.season, episode: episode?.episode }
    setTarget(nextTarget)
    setFailure(null)
    setState({ ...IDLE, status: 'waiting' })

    const url = new URL(`/api/media/media/${mediaId}/sources/stream`, window.location.origin)
    url.searchParams.set('type', type)
    if (episode?.season != null) url.searchParams.set('season', String(episode.season))
    if (episode?.episode != null) url.searchParams.set('episode', String(episode.episode))

    const discovered = new Set<string>()
    const enrich = async () => {
      const ids = [...discovered]
      // One batch for ordinary scans. Large scans stay within the server cap.
      for (let offset = 0; offset < ids.length && !controller.signal.aborted; offset += 20) {
        const { data } = await probeSources(nextTarget, ids.slice(offset, offset + 20), controller.signal)
        await readLines<SourceInfo>(data, controller.signal, (info) => {
          if (controller.signal.aborted) return
          setState((prev) => ({
            ...prev,
            sources: prev.sources.map((row) => row.id === info.id ? { ...row, info } : row),
          }))
        })
      }
    }

    void readStream(url.pathname + url.search, controller.signal, (event) => {
      if (controller.signal.aborted) return
      setState((prev) => applyEvent(prev, event))
      if (event.t === 'source' && event.source) {
        releaseHold()
        discovered.add(event.source.id)
      }
      if (event.t === 'done') {
        releaseHold()
        if (discovered.size) {
          // Metadata is optional. Its failure must never turn a playable scan into an error.
          void enrich().catch(() => undefined)
        }
      }
    })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        // AbortError is the normal end of a cancelled read, not a failure to report.
        if (err instanceof DOMException && err.name === 'AbortError') return
        console.error('Kaynak akışı okunamadı', err)
        setFailure({ message: err instanceof StreamReadError ? err.describe : () => t('sources.stream.failed') })
        setState((prev) => ({ ...prev, status: 'error' }))
      })
      .finally(releaseHold)
  }, [releaseArtwork])

  return { ...state, error: failure ? failure.message() : state.error, start, reset, target }
}

/**
 * StreamReadError is a failure the SERVER stated, as opposed to one this hook
 * concluded. `describe` words it for the viewer in the current language.
 */
class StreamReadError extends Error {
  constructor(readonly describe: () => string) {
    super(describe())
  }
}

/**
 * readStream consumes an NDJSON response, calling `onEvent` per line.
 *
 * Resolves when the body ends. Rejects with StreamReadError for a non-2xx status or
 * a non-NDJSON content type, and with the reader's own error otherwise.
 */
async function readStream(path: string, signal: AbortSignal, onEvent: (event: WireEvent) => void): Promise<void> {
  const res = await fetch(path, {
    signal,
    headers: { Accept: 'application/x-ndjson', ...languageHeader() },
    // The session cookie is what authorises this route; a cross-origin fetch would
    // need the credential flag, and omitting it here would be a 401 on deployment.
    credentials: 'same-origin',
  })

  // BEFORE parsing. See rule 1 at the top of this file: a 429 read as NDJSON is an
  // empty list, which reads as "no sources".
  const contentType = res.headers.get('Content-Type') ?? ''
  if (!res.ok) {
    let body: unknown
    if (contentType.includes('application/json')) {
      try {
        body = await res.json()
      } catch {
        // A non-JSON error body is normal for a proxy failure; the status carries it.
      }
    }
    if (res.status === 401) {
      throw new StreamReadError(() => t('sources.stream.signIn'))
    }
    if (res.status === 429) {
      throw new StreamReadError(() => t('sources.stream.rateLimited'))
    }
    throw new StreamReadError(() => bodyText(body, t('sources.stream.failedLater')))
  }
  if (!contentType.includes('application/x-ndjson')) {
    // A 200 that is not our stream is a proxy page or an SPA fallback. Saying so is
    // better than parsing its HTML into zero events.
    throw new StreamReadError(() => t('sources.stream.unexpected'))
  }
  if (!res.body) {
    throw new StreamReadError(() => t('sources.stream.unexpected'))
  }

  return readLines(res.body, signal, onEvent)
}

async function readLines<T>(body: ReadableStream<Uint8Array>, signal: AbortSignal, onEvent: (event: T) => void) {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  try {
    while (!signal.aborted) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      let index: number
      while ((index = buffer.indexOf('\n')) >= 0) {
        const line = buffer.slice(0, index).trim()
        buffer = buffer.slice(index + 1)
        if (line === '') continue
        let event: T
        try {
          event = JSON.parse(line) as T
        } catch {
          // A half-written line cannot survive the newline split, so a parse failure
          // here is a line this hook does not understand. Skipping it keeps a newer
          // server from breaking an older client.
          continue
        }
        onEvent(event)
      }
    }
    // A final line with no trailing newline: legal NDJSON, and dropping it would
    // lose the `done` event the whole state machine depends on.
    const tail = buffer.trim()
    if (tail !== '') {
      try {
        onEvent(JSON.parse(tail) as T)
      } catch {
        // Ignored for the same reason as above.
      }
    }
  } finally {
    // Cancels the body even when the loop ended because the caller aborted
    // mid-read, so the connection is released rather than left to time out.
    reader.cancel().catch(() => {})
  }
}

/**
 * applyEvent is the state machine, pure so the tests can drive it directly.
 *
 * `hb` is deliberately ignored: it exists for proxies, not for the UI.
 */
export function applyEvent(prev: SourceStreamState, event: WireEvent): SourceStreamState {
  switch (event.t) {
    case 'ready': {
      const providers: StreamProvider[] = (event.providers ?? []).map((p) => ({
        key: p.key ?? '',
        // Fall back to the key: a manifest that gave no name must still produce a
        // label, and the key is the only other identifier available.
        display: p.display && p.display !== '' ? p.display : (p.key ?? ''),
        state: 'waiting' as const,
      }))
      return { ...prev, status: 'streaming', providers, error: '' }
    }

    case 'started':
      return {
        ...prev,
        status: 'streaming',
        providers: prev.providers.map((p) => (p.key === event.provider ? { ...p, state: 'fetching' } : p)),
      }

    case 'source': {
      if (!event.source) return prev
      const row = event.source
      return {
        ...prev,
        status: 'streaming',
        sources: [...prev.sources, row],
        providers: prev.providers.map((p) => (p.key === row.provider ? { ...p, state: 'ready' } : p)),
      }
    }

    case 'empty':
      // Requirement 5: a provider that answered with nothing disappears entirely.
      //
      // It is NOT `missing`: the provider answered, it simply has the title on no
      // usable link. `missing` is what the "zamanında yanıt vermedi" line renders,
      // and telling a viewer their provider timed out when it replied "not here"
      // sends them to retry a question that was already answered. `failed` is the
      // only kind that belongs in that list.
      return { ...prev, providers: prev.providers.filter((p) => p.key !== (event.provider ?? '')) }

    case 'failed': {
      const key = event.provider ?? ''
      return {
        ...prev,
        providers: prev.providers.filter((p) => p.key !== key),
        missing: key !== '' && !prev.missing.includes(key) ? [...prev.missing, key] : prev.missing,
        partial: true,
      }
    }

    case 'skipped':
      // Not asked (budget, or it never started). Same treatment as empty: its row
      // must not stay "searching" for a question nobody asked.
      return {
        ...prev,
        providers: prev.providers.filter((p) => p.key !== event.provider),
        partial: true,
      }

    case 'done': {
      const cutOff = typeof event.cut_off === 'string' && event.cut_off !== ''
      return {
        ...prev,
        status: 'done',
        // Any row still "waiting" or "fetching" when done arrives never resolved.
        // Leaving it visible would show a spinner over a finished stream.
        providers: prev.providers.filter((p) => p.state === 'ready'),
        partial: prev.partial || event.partial === true || cutOff,
        cached: event.cached === true,
      }
    }

    default:
      // `hb`, and any event kind a newer server sends.
      return prev
  }
}
