import { t } from '../i18n/core'

/**
 * Canonical quality parsing for provider stream labels.
 *
 * Provider bundles emit free-text quality values ranging from bare tiers
 * ("1080p", "4K", "2160p") to compound labels ("1080p · 1918×802",
 * "1080p · Otomatik") and raw pixel dimensions ("1918×802", "1280×536").
 *
 * Separating the canonical resolution tier from optional secondary tags keeps
 * the left quality column narrow and non-wrapping, prevents duplicate filter
 * chips ("4K" vs "2160p", "1080p" vs "1080p · 1918×802"), and preserves useful
 * hints like "Otomatik" as compact metadata pills.
 */

export interface ParsedSourceQuality {
  /** Canonical tier for display & filtering (e.g. '4K', '1440p', '1080p', '720p', '480p', 'HD'), or '' when unknown/auto. */
  tier: string
  /** Numeric resolution height used for sorting chips and visual emphasis. */
  rank: number
  /** Compact non-redundant extra tags (e.g. ['Otomatik']), never containing raw WxH dimensions. */
  extras: string[]
}

interface TierMatch {
  tier: string
  rank: number
}

const UNKNOWN_TOKENS = new Set(['unknown', 'unk', 'und', 'none', 'null', 'na', 'n/a', 'bilinmeyen'])
const AUTO_TOKENS = new Set(['auto', 'oto', 'otomatik', 'adaptive', 'default'])
const DIMENSION_RE = /\b(\d{3,4})\s*[×xX]\s*(\d{3,4})\b/

const EXPLICIT_TIER_PATTERNS: ReadonlyArray<{
  re: RegExp
  toTier: (match: RegExpExecArray) => TierMatch
}> = [
  { re: /\b(?:8k(?:\s*uhd)?|4320p?)\b/i, toTier: () => ({ tier: '8K', rank: 4320 }) },
  {
    re: /\b(?:4k(?:\s*uhd)?|uhd(?:\s*4k)?|2160p)\b/i,
    toTier: () => ({ tier: '4K', rank: 2160 }),
  },
  {
    re: /\b(?:1440p|2k(?:\s*qhd)?|qhd(?:\s*2k)?)\b/i,
    toTier: () => ({ tier: '1440p', rank: 1440 }),
  },
  {
    re: /\b(?:1080[pi](?:60|50|30|24)?|full\s*hd|fhd)\b/i,
    toTier: () => ({ tier: '1080p', rank: 1080 }),
  },
  { re: /\b720[pi](?:60|50|30)?\b/i, toTier: () => ({ tier: '720p', rank: 720 }) },
  { re: /\b576[pi]\b/i, toTier: () => ({ tier: '576p', rank: 576 }) },
  { re: /\b540[pi]\b/i, toTier: () => ({ tier: '540p', rank: 540 }) },
  { re: /\b480[pi]\b/i, toTier: () => ({ tier: '480p', rank: 480 }) },
  { re: /\b360[pi]\b/i, toTier: () => ({ tier: '360p', rank: 360 }) },
  { re: /\b240[pi]\b/i, toTier: () => ({ tier: '240p', rank: 240 }) },
  {
    re: /\b(\d{3,4})p\b/i,
    toTier: (m) => {
      const n = Number(m[1])
      if (n >= 4320) return { tier: '8K', rank: 4320 }
      if (n >= 2160) return { tier: '4K', rank: 2160 }
      return { tier: `${n}p`, rank: n }
    },
  },
  { re: /\bhd\b/i, toTier: () => ({ tier: 'HD', rank: 720 }) },
  { re: /\bsd\b/i, toTier: () => ({ tier: 'SD', rank: 480 }) },
  { re: /\b(?:hd)?cam\b/i, toTier: () => ({ tier: 'CAM', rank: 240 }) },
]

const BARE_NUMBER_TIERS: Record<string, TierMatch> = {
  '4320': { tier: '8K', rank: 4320 },
  '2160': { tier: '4K', rank: 2160 },
  '1440': { tier: '1440p', rank: 1440 },
  '1080': { tier: '1080p', rank: 1080 },
  '720': { tier: '720p', rank: 720 },
  '576': { tier: '576p', rank: 576 },
  '540': { tier: '540p', rank: 540 },
  '480': { tier: '480p', rank: 480 },
  '360': { tier: '360p', rank: 360 },
  '240': { tier: '240p', rank: 240 },
}

export function dimensionToTier(width: number, height: number): TierMatch {
  if (width >= 3600 || height >= 2000) return { tier: '4K', rank: 2160 }
  if (width >= 2400 || height >= 1400) return { tier: '1440p', rank: 1440 }
  if (width >= 1700 || height >= 1000) return { tier: '1080p', rank: 1080 }
  if (width >= 1150 || height >= 680) return { tier: '720p', rank: 720 }
  if (width >= 700 || height >= 460) return { tier: '480p', rank: 480 }
  return { tier: '360p', rank: 360 }
}

function cleanResidual(text: string): string {
  return text.replace(/^[\s·•|/\-–—,]+|[\s·•|/\-–—,]+$/g, '').replace(/\s{2,}/g, ' ').trim()
}

function extractTierFromSegment(segment: string): {
  explicit?: TierMatch
  dimension?: TierMatch
  residual: string
} {
  let working = segment
  let dimension: TierMatch | undefined

  const dimMatch = DIMENSION_RE.exec(working)
  if (dimMatch) {
    const w = Number(dimMatch[1])
    const h = Number(dimMatch[2])
    if (w >= 200 && h >= 140) {
      dimension = dimensionToTier(w, h)
      working = cleanResidual(working.replace(dimMatch[0], ' '))
    }
  }

  let explicit: TierMatch | undefined
  if (/^\d{3,4}$/.test(working) && BARE_NUMBER_TIERS[working]) {
    explicit = BARE_NUMBER_TIERS[working]
    working = ''
  } else {
    for (const { re, toTier } of EXPLICIT_TIER_PATTERNS) {
      const m = re.exec(working)
      if (!m) continue
      explicit = toTier(m)
      working = cleanResidual(working.replace(m[0], ' '))
      break
    }
  }

  return { explicit, dimension, residual: working }
}

export function parseSourceQuality(raw?: string | null): ParsedSourceQuality {
  const trimmed = (raw ?? '').trim()
  if (!trimmed) return { tier: '', rank: 0, extras: [] }

  const segments = trimmed
    .split(/\s*(?:[·•|/\r\n]+|\s[-–—]\s)\s*/)
    .map((part) => part.trim())
    .filter(Boolean)

  let explicitTier: TierMatch | undefined
  let dimTier: TierMatch | undefined
  let sawAuto = false
  const rawExtras: string[] = []

  for (const segment of segments) {
    const lower = segment.toLocaleLowerCase('tr-TR')
    if (UNKNOWN_TOKENS.has(lower)) continue
    if (AUTO_TOKENS.has(lower)) {
      sawAuto = true
      continue
    }

    const { explicit, dimension, residual } = extractTierFromSegment(segment)
    if (explicit && !explicitTier) explicitTier = explicit
    if (dimension && !dimTier) dimTier = dimension

    if (residual) {
      const resLower = residual.toLocaleLowerCase('tr-TR')
      if (UNKNOWN_TOKENS.has(resLower)) continue
      if (AUTO_TOKENS.has(resLower)) {
        sawAuto = true
        continue
      }
      rawExtras.push(residual)
    }
  }

  const chosen = explicitTier ?? dimTier

  if (!chosen) {
    if (sawAuto && rawExtras.length === 0) {
      return { tier: '', rank: 0, extras: [] }
    }
    if (rawExtras.length === 1 && rawExtras[0].length <= 6 && !/\s/.test(rawExtras[0])) {
      return { tier: rawExtras[0], rank: 0, extras: [] }
    }
    const deduped = dedupeExtras(rawExtras)
    return { tier: '', rank: 0, extras: deduped.slice(0, 2) }
  }

  if (sawAuto) {
    rawExtras.push(t('sources.auto'))
  }

  return {
    tier: chosen.tier,
    rank: chosen.rank,
    extras: dedupeExtras(rawExtras).slice(0, 2),
  }
}

function dedupeExtras(values: string[]): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const value of values) {
    const key = value.toLocaleLowerCase('tr-TR')
    if (!key || seen.has(key)) continue
    seen.add(key)
    out.push(value)
  }
  return out
}
