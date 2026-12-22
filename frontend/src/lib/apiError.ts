import { bodyText } from '../i18n/errors'

/**
 * A readable message for an API rejection: the translation of its `code`, else
 * what the server said (see i18n/errors.ts), else `fallback`.
 */
export function describeError(err: unknown, fallback: string): string {
  return bodyText((err as { response?: { data?: unknown } })?.response?.data, fallback)
}
