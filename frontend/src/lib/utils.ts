import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'
import { t } from '../i18n/core'
import { formatDate, formatDuration, formatRelativeTime } from '../i18n/format'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

/**
 * SQLite DATETIME columns are serialised as "2026-09-26 12:00:00": no timezone
 * designator and a space instead of the ISO "T". `new Date()` on that string is
 * implementation-defined — V8 accepts it, Safari yields Invalid Date. The
 * backend stores UTC, so normalising to an explicit "…Z" keeps the value
 * parseable in every browser instead of silently printing "Invalid Date".
 */
export function parseDateTime(value?: string | null): Date | null {
  if (!value) return null
  const normalized = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(value)
    ? `${value.replace(' ', 'T')}Z`
    : value
  const date = new Date(normalized)
  return Number.isNaN(date.getTime()) ? null : date
}

export function formatDateTime(value?: string | null, fallback = '—'): string {
  const date = parseDateTime(value)
  if (!date) return fallback

  return formatDate(date, {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

/** Runtime in minutes → "2s 14dk" / "48dk". 0 minutes means "unknown". */
export function formatRuntime(minutes?: number | null): string {
  if (!minutes || minutes <= 0) return ''
  return formatDuration(minutes)
}

/**
 * Turns a backend timestamp into "3 dakika önce" / "1 saat sonra".
 *
 * The panel shows sync bookkeeping (`last_checked_at`, `next_check_at`) whose
 * whole point is the distance from now: an operator looking at a broken
 * manifest needs "ne zaman denendi / ne zaman denenecek", not a wall-clock
 * reading they have to subtract in their head. Values in the future are
 * expected — `next_check_at` is one.
 *
 * `now` is a parameter so a test can pin it; production never passes one.
 */
export function formatRelative(value?: string | null, now: Date = new Date()): string {
  const date = parseDateTime(value)
  if (!date) return t('common.neverTried')

  const seconds = Math.round((date.getTime() - now.getTime()) / 1000)
  const abs = Math.abs(seconds)

  if (abs < 60) return formatRelativeTime(Math.round(seconds), 'second')
  if (abs < 3600) return formatRelativeTime(Math.round(seconds / 60), 'minute')
  if (abs < 86_400) return formatRelativeTime(Math.round(seconds / 3600), 'hour')
  return formatRelativeTime(Math.round(seconds / 86_400), 'day')
}
