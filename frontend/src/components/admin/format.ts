import { formatNumber, t } from '../../i18n'

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const

const whole = (value: number) => formatNumber(value, { maximumFractionDigits: 0 })
const tenths = (value: number) => formatNumber(value, { maximumFractionDigits: 1 })
const hundredths = (value: number) => formatNumber(value, { maximumFractionDigits: 2 })
const fixedHundredths = (value: number) =>
  formatNumber(value, { minimumFractionDigits: 2, maximumFractionDigits: 2 })
const percent = (ratio: number) => formatNumber(ratio, { style: 'percent', maximumFractionDigits: 0 })

export const formatCount = (value: number) => whole(value)

export const formatGigabytes = (value: number) => `${hundredths(value)} GB`

export function formatScore(value: number): string {
  if (!Number.isFinite(value) || value < 0) return fixedHundredths(0)
  return fixedHundredths(value)
}

export function formatPercent(ratio: number): string {
  if (!Number.isFinite(ratio) || ratio <= 0) return percent(0)
  return percent(Math.min(1, ratio))
}

export function formatLatencyMs(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '—'
  if (ms >= 1000) return t('admin.units.seconds', { value: tenths(ms / 1000) })
  return t('admin.units.milliseconds', { value: whole(ms) })
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024
    unit += 1
  }
  // Tenths of a kilobyte are noise; tenths of a gigabyte are not.
  return `${unit >= 2 ? tenths(value) : whole(value)} ${UNITS[unit]}`
}

/** The part of a manifest address worth reading; the rest is often a config token. */
export function hostOf(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}
