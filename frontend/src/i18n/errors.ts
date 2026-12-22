/** Turning what the server said into something the viewer can read. */
import { getLanguage, t, translateDynamic } from './core'

/**
 * `errors.<code>` when there is one; otherwise Turkish shows the server's own
 * (Turkish) text and other languages a generic message.
 */
export function serverText(text: string, code?: unknown, params?: unknown): string {
  if (typeof code === 'string' && code) {
    const known = translateDynamic(`errors.${code}`, params as Record<string, unknown> | undefined)
    if (known) return known
  }
  return getLanguage() === 'tr' ? text : t('errors.generic')
}

/** An error response body (`{code, detail | error, params}`), or `fallback` when it says nothing. */
export function bodyText(body: unknown, fallback: string): string {
  const data = (body ?? {}) as { code?: unknown; detail?: unknown; error?: unknown; params?: unknown; retry_after?: unknown }
  // Rate limits keep `retry_after` beside `params`; a translation may still name it.
  const params = { retry_after: data.retry_after, ...(data.params as object | undefined) } as Record<string, unknown>
  const text = [data.detail, data.error].find((value): value is string => typeof value === 'string' && value !== '')
  if (text) return serverText(text, data.code, params)
  if (typeof data.code === 'string') {
    const known = translateDynamic(`errors.${data.code}`, params)
    if (known) return known
  }
  return fallback
}
