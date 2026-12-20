const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const

const whole = new Intl.NumberFormat('tr-TR', { maximumFractionDigits: 0 })
const tenths = new Intl.NumberFormat('tr-TR', { maximumFractionDigits: 1 })
const hundredths = new Intl.NumberFormat('tr-TR', { maximumFractionDigits: 2 })
const fixedHundredths = new Intl.NumberFormat('tr-TR', {
  minimumFractionDigits: 2,
  maximumFractionDigits: 2,
})

export const formatCount = (value: number) => whole.format(value)

export const formatGigabytes = (value: number) => `${hundredths.format(value)} GB`

export function formatScore(value: number): string {
  if (!Number.isFinite(value) || value < 0) return fixedHundredths.format(0)
  return fixedHundredths.format(value)
}

export function formatPercent(ratio: number): string {
  if (!Number.isFinite(ratio) || ratio <= 0) return '%0'
  const clamped = Math.min(1, ratio)
  return `%${whole.format(clamped * 100)}`
}

export function formatLatencyMs(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '—'
  if (ms >= 1000) return `${tenths.format(ms / 1000)} sn`
  return `${whole.format(ms)} ms`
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
  return `${unit >= 2 ? tenths.format(value) : whole.format(value)} ${UNITS[unit]}`
}

/** The part of a manifest address worth reading; the rest is often a config token. */
export function hostOf(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}
