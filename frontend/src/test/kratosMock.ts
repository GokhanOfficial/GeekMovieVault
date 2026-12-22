import { vi } from 'vitest'
import type { KratosFlow, KratosNode } from '../api/kratos'

/** One request the page sent to Kratos. */
export interface KratosCall {
  method: string
  path: string
  body?: Record<string, unknown>
}

type Answer = { status: number; body?: unknown }

const calls: KratosCall[] = []
let answers: Record<string, Array<Answer | Error>> = {}

/**
 * Replaces `fetch` with a scripted Kratos. Each route answers its list in order and
 * then repeats the last entry; an unscripted route fails the request.
 */
export function mockKratos(script: Record<string, Array<Answer | Error>>) {
  calls.length = 0
  answers = Object.fromEntries(Object.entries(script).map(([route, list]) => [route, [...list]]))
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init: RequestInit = {}) => {
      const url = new URL(input, 'http://localhost')
      const method = init.method ?? 'GET'
      calls.push({ method, path: input, body: init.body ? JSON.parse(String(init.body)) : undefined })
      const list = answers[`${method} ${url.pathname}`]
      const answer = list && (list.length > 1 ? list.shift() : list[0])
      if (!answer || answer instanceof Error) return Promise.reject(answer ?? new Error(`unscripted ${method} ${url.pathname}`))
      return Promise.resolve(new Response(JSON.stringify(answer.body ?? {}), { status: answer.status }))
    }),
  )
}

export const kratosCalls = (path?: string) => calls.filter((call) => !path || call.path.startsWith(path))

export const node = (group: string, name: string, value: unknown = '', extra: Partial<KratosNode['attributes']> = {}): KratosNode => ({
  group,
  attributes: { name, value, ...extra },
  messages: [],
})

export const flow = (nodes: KratosNode[], extra: Partial<KratosFlow> = {}): KratosFlow => ({
  id: 'flow-1',
  ui: { nodes: [node('default', 'csrf_token', 'csrf-1'), ...nodes] },
  ...extra,
})

/** The refusal Kratos sends with a flow. */
export const refused = (id: number, base: KratosFlow): Answer => ({
  status: 400,
  body: { ...base, ui: { ...base.ui, messages: [{ id, type: 'error', text: 'english text' }] } },
})

export const kratosError = (status: number, id: string): Answer => ({ status, body: { error: { id } } })

const bytes = (...values: number[]) => new Uint8Array(values).buffer

/** Gives jsdom a passkey authenticator; pass a rejection to simulate the prompt being closed. */
export function mockAuthenticator(outcome?: Error) {
  vi.stubGlobal('PublicKeyCredential', function PublicKeyCredential() {})
  const answer = (response: object) =>
    vi.fn(() => (outcome ? Promise.reject(outcome) : Promise.resolve({ id: 'cred', rawId: bytes(1, 2), type: 'public-key', response })))
  const credentials = {
    get: answer({ authenticatorData: bytes(3), clientDataJSON: bytes(4), signature: bytes(251, 255), userHandle: bytes(6) }),
    create: answer({ attestationObject: bytes(7), clientDataJSON: bytes(8) }),
  }
  Object.defineProperty(navigator, 'credentials', { configurable: true, value: credentials })
  return credentials
}
