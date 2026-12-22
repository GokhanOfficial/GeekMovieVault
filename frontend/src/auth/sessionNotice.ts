import axios from 'axios'

/**
 * What went wrong with the session while a page is open. It only drives a notice:
 * a film that is playing must not be interrupted by a trip to the login page.
 */
export type SessionNotice = 'expired' | 'unreachable' | 'logoutFailed'

let notice: SessionNotice | null = null
const listeners = new Set<() => void>()

export const getSessionNotice = () => notice

export function subscribeSessionNotice(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function setSessionNotice(next: SessionNotice | null) {
  if (next === notice) return
  notice = next
  listeners.forEach((listener) => listener())
}

/** An answer arrived, so the connection and the session are fine again. */
export function reportApiSuccess() {
  if (notice !== 'logoutFailed') setSessionNotice(null)
}

const SIGNED_OUT = ['authentication_required', 'second_factor_required']

export function reportApiFailure(err: unknown) {
  if (!axios.isAxiosError(err)) return
  const code: unknown = err.response?.data?.code
  if (err.response?.status === 401 && SIGNED_OUT.includes(String(code))) setSessionNotice('expired')
  else if ((!err.response && err.code === 'ERR_NETWORK') || code === 'session_check_failed') setSessionNotice('unreachable')
}
