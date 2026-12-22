import api from './client'
import type { MessageKey } from '../i18n'

/**
 * Browser client for the Ory Kratos self-service flows: login, settings, logout.
 *
 * Every call goes to the address in /auth/config, never to the `ui.action` of a
 * flow, so an answer cannot point the credentials at another host.
 */
export interface AuthConfig {
  /** An absolute URL, or a path on this origin such as /_auth. */
  kratos_public_url: string
  portal_settings_url: string | null
}

export interface KratosText {
  id: number
  text: string
  type: string
  context?: Record<string, unknown>
}

export interface KratosNode {
  group: string
  attributes: { name?: string; id?: string; type?: string; value?: unknown; src?: string; text?: KratosText }
  messages?: KratosText[]
  meta?: { label?: KratosText }
}

export interface KratosFlow {
  id: string
  state?: string
  requested_aal?: string
  ui: { messages?: KratosText[]; nodes: KratosNode[] }
}

type FlowKind = 'login' | 'settings'

/** Kratos refused for a reason other than "this form has errors". Status 0: no answer. */
export class KratosError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
  ) {
    super(code)
    this.name = 'KratosError'
  }
}

export type SubmitResult =
  | { kind: 'ok'; flow: KratosFlow | null }
  /** The returned flow carries the messages. */
  | { kind: 'invalid'; flow: KratosFlow }
  | { kind: 'aal2' }

let config: Promise<AuthConfig> | null = null

export function authConfig(): Promise<AuthConfig> {
  config ??= api.get<AuthConfig>('/auth/config').then(
    ({ data }) => data,
    (err: unknown) => {
      config = null
      throw err
    },
  )
  return config
}

export function resetAuthConfig() {
  config = null
}

type Json = Record<string, unknown>

async function call(path: string, body?: Json): Promise<{ status: number; data: Json }> {
  const { kratos_public_url: base } = await authConfig().catch(() => {
    throw new KratosError(0, 'config')
  })
  let res: Response
  try {
    res = await fetch(base + path, {
      method: body ? 'POST' : 'GET',
      credentials: 'include',
      headers: { Accept: 'application/json', ...(body && { 'Content-Type': 'application/json' }) },
      body: body && JSON.stringify(body),
    })
  } catch {
    throw new KratosError(0, 'network')
  }
  return { status: res.status, data: (await res.json().catch(() => ({}))) as Json }
}

const errorId = (data: Json) => (data.error as { id?: string } | undefined)?.id ?? ''
const asFlow = (data: Json): KratosFlow | null =>
  typeof data.id === 'string' && Array.isArray((data.ui as KratosFlow['ui'] | undefined)?.nodes)
    ? (data as unknown as KratosFlow)
    : null

export async function createFlow(kind: FlowKind, params: Record<string, string> = {}): Promise<KratosFlow> {
  const query = new URLSearchParams(params).toString()
  const { status, data } = await call(`/self-service/${kind}/browser${query && `?${query}`}`)
  const flow = status === 200 ? asFlow(data) : null
  if (!flow) throw new KratosError(status, errorId(data) || 'unexpected')
  return flow
}

export async function submitFlow(kind: FlowKind, flow: KratosFlow, body: Json): Promise<SubmitResult> {
  const { status, data } = await call(`/self-service/${kind}?flow=${encodeURIComponent(flow.id)}`, {
    csrf_token: nodeValue(flow, 'csrf_token'),
    ...body,
  })
  const next = asFlow(data)
  if (status === 200) return { kind: 'ok', flow: next }
  if (status === 400 && next) return { kind: 'invalid', flow: next }
  if (status === 422 && String(data.redirect_browser_to ?? '').includes('aal=aal2')) return { kind: 'aal2' }
  // 404: the expired flow is already deleted.
  throw new KratosError(status, status === 404 || status === 410 ? 'self_service_flow_expired' : errorId(data) || 'unexpected')
}

/** Errors a fresh flow fixes: it expired, or its anti-CSRF cookie was replaced. */
export const isStaleFlow = (err: unknown): boolean =>
  err instanceof KratosError && ['self_service_flow_expired', 'security_csrf_violation'].includes(err.code)

/**
 * Ends the Kratos session. The backend has to forget its cached answer while the
 * browser still holds the cookie, so it is told before Kratos clears it. If only
 * that call fails, the sign-out still goes on: the cookie is gone either way.
 */
export async function logout(): Promise<void> {
  const { status, data } = await call('/self-service/logout/browser')
  await api.post('/auth/logout').catch(() => undefined)
  if (status === 401) return // no session any more
  if (status !== 200 || typeof data.logout_token !== 'string') throw new KratosError(status, 'logout_failed')
  const done = await call(`/self-service/logout?token=${encodeURIComponent(data.logout_token)}`)
  if (done.status >= 400 && done.status !== 401) throw new KratosError(done.status, 'logout_failed')
}

export const findNode = (flow: KratosFlow, name: string): KratosNode | undefined =>
  flow.ui.nodes.find(({ attributes }) => attributes.name === name || attributes.id === name)

export function nodeValue(flow: KratosFlow, name: string): string {
  const value = findNode(flow, name)?.attributes.value
  return typeof value === 'string' ? value : ''
}

export const hasGroup = (flow: KratosFlow, group: string): boolean => flow.ui.nodes.some((node) => node.group === group)

/** Kratos message ids; its own texts are English only. */
const MESSAGES: Record<number, MessageKey> = {
  4000002: 'auth.error.required',
  4000005: 'auth.error.passwordRefused',
  4000006: 'auth.error.credentials',
  4000008: 'auth.error.totp',
  4000010: 'auth.error.unverified',
  4000012: 'auth.error.lookupUsed',
  4000015: 'auth.error.passkeyUnknown',
  4000016: 'auth.error.lookup',
  4000031: 'auth.error.passwordSimilar',
  4000032: 'auth.error.passwordShort',
  4000034: 'auth.error.passwordLeaked',
  4000037: 'auth.error.noAccount',
}

/** The errors a refused flow carries, never empty. */
export function flowErrors(flow: KratosFlow): MessageKey[] {
  const all = [...(flow.ui.messages ?? []), ...flow.ui.nodes.flatMap((node) => node.messages ?? [])]
  const keys = all.filter(({ type }) => type === 'error').map(({ id }) => MESSAGES[id] ?? 'auth.error.generic')
  return keys.length ? [...new Set(keys)] : ['auth.error.generic']
}

export function kratosErrorKey(err: unknown): MessageKey {
  if (!(err instanceof KratosError)) return 'auth.error.generic'
  if (err.status === 429) return 'auth.error.tooMany'
  if (err.status === 401 || err.status === 403) return 'auth.error.locked'
  if (err.status === 0 || err.status >= 500) return 'auth.error.unreachable'
  return 'auth.error.generic'
}
