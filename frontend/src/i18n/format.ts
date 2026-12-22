/** Locale-aware formatting that follows the current UI language. */
import { getLocale, t } from './core'

export function formatNumber(value: number, options?: Intl.NumberFormatOptions): string {
  return new Intl.NumberFormat(getLocale(), options).format(value)
}

export function formatDate(date: Date, options?: Intl.DateTimeFormatOptions): string {
  return new Intl.DateTimeFormat(getLocale(), options).format(date)
}

export function formatRelativeTime(value: number, unit: Intl.RelativeTimeFormatUnit): string {
  return new Intl.RelativeTimeFormat(getLocale(), { numeric: 'auto' }).format(value, unit)
}

/** Whole minutes as "2s 14dk" / "48dk". */
export function formatDuration(totalMinutes: number): string {
  const hours = Math.floor(totalMinutes / 60)
  const minutes = totalMinutes % 60
  return hours > 0 ? t('common.duration.hoursMinutes', { hours, minutes }) : t('common.duration.minutes', { minutes })
}

export function compare(a: string, b: string, options?: Intl.CollatorOptions): number {
  return new Intl.Collator(getLocale(), options).compare(a, b)
}

export const upper = (value: string) => value.toLocaleUpperCase(getLocale())
export const lower = (value: string) => value.toLocaleLowerCase(getLocale())

/** A language id ("de", "ja") as the current language names it; undefined if Intl cannot. */
export function languageDisplayName(code: string): string | undefined {
  try {
    const name = new Intl.DisplayNames([getLocale()], { type: 'language', fallback: 'none' }).of(code)
    return name ? upper(name.charAt(0)) + name.slice(1) : undefined
  } catch {
    // A malformed tag from a stream throws RangeError.
    return undefined
  }
}
