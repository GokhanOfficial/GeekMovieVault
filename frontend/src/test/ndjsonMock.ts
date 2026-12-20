import { vi } from 'vitest'

/**
 * A stand-in for `fetch` that answers the NDJSON source stream.
 *
 * The stream route cannot go through `test/apiMock`'s axios mock: a streaming
 * response has no `data` to resolve, and the whole property under test is that
 * lines arrive one at a time. So this helper serves a real `Response` whose body
 * is a `ReadableStream` the test pushes lines into.
 *
 * `push(event)` writes one NDJSON line and flushes it; `end()` closes the body.
 * Nothing is delivered until the test says so, which is what makes "the row
 * appeared before the stream ended" an observable fact rather than a race.
 */

export interface NdjsonHarness {
  /** The URL fetch was called with. */
  url: URL
  /** Every request's abort signal, in order. */
  signals: AbortSignal[]
  /** Writes one event as a line. */
  push: (event: unknown) => void
  /** Writes several events, one line each. */
  pushAll: (events: unknown[]) => void
  /** Closes the body, as the server does after `done`. */
  end: () => void
  /** Answers with a non-stream error instead (429, 401, 500). */
  failWith: (status: number, body?: unknown, contentType?: string) => void
  /** Returns the stub installed on `globalThis.fetch`. */
  install: () => void
  /** The number of requests made to the stream. */
  calls: () => number
}

export function installNdjsonStream(path: string): NdjsonHarness {
  const signals: AbortSignal[] = []
  let controller: ReadableStreamDefaultController<Uint8Array> | null = null
  let resolved = false
  let failure: { status: number; body: unknown; contentType: string } | null = null
  let calls = 0
  let url = new URL(`http://localhost${path}`)

  const encoder = new TextEncoder()

  const body = new ReadableStream<Uint8Array>({
    start(c) {
      controller = c
    },
  })

  const harness: NdjsonHarness = {
    get url() {
      return url
    },
    signals,
    push(event) {
      if (!controller) throw new Error('the stream has not started')
      controller.enqueue(encoder.encode(`${JSON.stringify(event)}\n`))
    },
    pushAll(events) {
      for (const event of events) harness.push(event)
    },
    end() {
      if (controller) controller.close()
      controller = null
    },
    failWith(status, responseBody = { error: 'nope' }, contentType = 'application/json') {
      failure = { status, body: responseBody, contentType }
    },
    install() {
      vi.stubGlobal(
        'fetch',
        vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
          calls += 1
          url = new URL(String(input), 'http://localhost')
          if (init?.signal) signals.push(init.signal)

          if (!url.pathname.endsWith(path)) {
            // Anything else in these tests is not expected; answering 404 makes a
            // wrong URL an obvious failure instead of a hang.
            return new Response('not found', { status: 404 })
          }
          if (failure) {
            return new Response(
              failure.contentType === 'application/json' ? JSON.stringify(failure.body) : String(failure.body),
              { status: failure.status, headers: { 'Content-Type': failure.contentType } },
            )
          }
          if (resolved) {
            throw new Error('installNdjsonStream was already answered; reset it between tests')
          }
          resolved = true
          return new Response(body, {
            status: 200,
            headers: { 'Content-Type': 'application/x-ndjson; charset=utf-8' },
          })
        }),
      )
    },
    calls() {
      return calls
    },
  }
  return harness
}

/** A `ready` event for the given provider keys. */
export function readyEvent(providers: { key: string; display: string }[]): unknown {
  return {
    t: 'ready',
    request_id: 'req-test',
    providers,
    total: providers.length,
    budget_ms: 120000,
    cached: false,
  }
}

/** A `source` event. The wire shape is `source` nested under `source`. */
export function sourceEvent(source: {
  id: string
  provider: string
  display?: string
  quality?: string
  format?: 'hls' | 'mp4'
  lang?: string
}): unknown {
  return {
    t: 'source',
    provider: source.provider,
    source: {
      display: source.display ?? '',
      format: source.format ?? 'hls',
      id: source.id,
      lang: source.lang ?? '',
      provider: source.provider,
      quality: source.quality ?? '1080p',
    },
  }
}

/** A terminal `done` event. */
export function doneEvent(overrides: Record<string, unknown> = {}): unknown {
  return {
    t: 'done',
    count: 0,
    providers_with_sources: 0,
    partial: false,
    cut_off: '',
    cached: false,
    elapsed_ms: 42,
    ...overrides,
  }
}
