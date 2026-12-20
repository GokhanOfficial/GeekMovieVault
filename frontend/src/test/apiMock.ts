import { vi } from 'vitest'
import type { AxiosRequestConfig, AxiosResponse, GenericAbortSignal } from 'axios'

/**
 * Stand-in for `src/api/client.ts` (the axios instance every `api/*` module
 * talks through).
 *
 * Mocking the instance rather than each `api/*` function means the tests also
 * cover the request building itself — the URL and params a page produces are
 * what the assertions look at, which is exactly where the N+1 regression lived
 * (one `/media/media/{id}` request per favourite instead of none).
 *
 * Unmocked routes throw. A page that then renders its error state makes the
 * missing stub obvious, instead of a test quietly passing against a 404-shaped
 * response.
 */
export interface RecordedCall {
  method: 'get' | 'post' | 'put' | 'delete'
  url: string
  params?: Record<string, unknown>
  body?: unknown
  /** axios types the signal as its own minimal interface, not DOM's. */
  signal?: GenericAbortSignal | null
}

export type RouteHandler = (call: RecordedCall) => unknown

const calls: RecordedCall[] = []
const routes = new Map<string, RouteHandler>()

function key(method: string, url: string): string {
  return `${method.toUpperCase()} ${url}`
}

function respond(call: RecordedCall): Promise<AxiosResponse> {
  const handler = routes.get(key(call.method, call.url))
  if (!handler) {
    return Promise.reject(new Error(`unmocked ${key(call.method, call.url)}`))
  }
  try {
    return Promise.resolve(handler(call) as AxiosResponse)
  } catch (error) {
    return Promise.reject(error)
  }
}

export const apiMockClient = {
  get: vi.fn((url: string, config?: AxiosRequestConfig) => {
    const call: RecordedCall = {
      method: 'get',
      url,
      params: config?.params as Record<string, unknown>,
      signal: config?.signal ?? null,
    }
    calls.push(call)
    return respond(call)
  }),
  post: vi.fn((url: string, body?: unknown, config?: AxiosRequestConfig) => {
    const call: RecordedCall = {
      method: 'post',
      url,
      body,
      params: config?.params as Record<string, unknown>,
      signal: config?.signal ?? null,
    }
    calls.push(call)
    return respond(call)
  }),
  put: vi.fn((url: string, body?: unknown) => {
    const call: RecordedCall = { method: 'put', url, body }
    calls.push(call)
    return respond(call)
  }),
  delete: vi.fn((url: string) => {
    const call: RecordedCall = { method: 'delete', url }
    calls.push(call)
    return respond(call)
  }),
}

/** Registers the response (or the rejection) for one endpoint. */
export function onRoute(method: RecordedCall['method'], url: string, handler: RouteHandler): void {
  routes.set(key(method, url), handler)
}

/** Convenience: answer with `{ data }`. */
export function replyWith<T>(method: RecordedCall['method'], url: string, data: T): void {
  onRoute(method, url, () => ({ data }))
}

/** Convenience: answer with a rejected promise, like a 5xx would. */
export function replyWithError(method: RecordedCall['method'], url: string, message = 'network down'): void {
  onRoute(method, url, () => {
    throw new Error(message)
  })
}

export function callsTo(url: string): RecordedCall[] {
  return calls.filter((call) => call.url === url)
}

export function recordedCalls(): RecordedCall[] {
  return [...calls]
}

export function resetApiMock(): void {
  calls.length = 0
  routes.clear()
  vi.clearAllMocks()
}

export interface DeferredResponse {
  promise: Promise<AxiosResponse>
  resolve: (response: unknown) => void
  reject: (reason?: unknown) => void
}

/**
 * A response the test resolves by hand — the only reliable way to observe a
 * page's *pending* state, since a mock that resolves in a microtask is already
 * gone by the time the first assertion runs.
 */
export function deferredResponse(): DeferredResponse {
  let resolve!: (response: unknown) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<AxiosResponse>((res, rej) => {
    resolve = res as (response: unknown) => void
    reject = rej
  })
  // Nothing may await this before the test does; an unhandled rejection would
  // fail the run.
  promise.catch(() => undefined)
  return { promise, resolve, reject }
}
