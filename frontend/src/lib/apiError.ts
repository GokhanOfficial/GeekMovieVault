/**
 * Extracts a human-readable server error message (`{detail}` or `{error}`)
 * from an API rejection, falling back to `fallback` when absent.
 */
export function describeError(err: unknown, fallback: string): string {
  const data = (err as { response?: { data?: { detail?: unknown; error?: unknown } } })?.response?.data
  if (typeof data?.detail === 'string' && data.detail) return data.detail
  if (typeof data?.error === 'string' && data.error) return data.error
  return fallback
}
