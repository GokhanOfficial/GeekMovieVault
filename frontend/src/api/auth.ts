import api from './client'

export interface User {
  id: number
  username: string
  display_name: string | null
  is_admin: boolean
  pending_approval?: boolean
  telegram_chat_id: string | null
  /** Absent from a server that predates per-user preferences. */
  ui_language?: string | null
  created_at: string
}

export interface Session {
  user: User | null
  pending_approval?: boolean
  /** Signed in with a password, but the account's second step is still open. */
  second_factor_required?: boolean
}

/** Who is signed in, if anyone. Unlike `getMe`, nobody is a 200 and not a 401. */
export const getSession = (signal?: AbortSignal) => api.get<Session>('/auth/session', { signal })

export const getMe = (signal?: AbortSignal) => api.get<User>('/auth/me', { signal })

/**
 * The stream token is requested when the user asks for a shareable link, not at
 * mount: a page that is only browsed never needs one, and a token fetched on
 * mount can expire before the button is ever pressed.
 */
export const getStreamToken = (signal?: AbortSignal) => api.get<{token: string}>('/auth/stream-token', { signal })
