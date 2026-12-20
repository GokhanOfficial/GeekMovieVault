import { describe, expect, it } from 'vitest'
import { dimensionToTier, parseSourceQuality } from './sourceQuality'

describe('parseSourceQuality', () => {
  it('unifies 4K, 2160p, and UHD variants to a single 4K tier', () => {
    for (const input of ['4K', '4k', '2160p', '2160', '4K UHD', 'UHD', 'UHD 4K', '2160p · 3840×1600']) {
      expect(parseSourceQuality(input)).toEqual({ tier: '4K', rank: 2160, extras: [] })
    }
  })

  it('unifies 1440p, 2K, and QHD variants to 1440p', () => {
    for (const input of ['1440p', '1440', '2K', '2K QHD', 'QHD']) {
      expect(parseSourceQuality(input)).toEqual({ tier: '1440p', rank: 1440, extras: [] })
    }
  })

  it('recognizes standard tiers cleanly', () => {
    expect(parseSourceQuality('1080p')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('Full HD')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('FHD')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('720p')).toEqual({ tier: '720p', rank: 720, extras: [] })
    expect(parseSourceQuality('576p')).toEqual({ tier: '576p', rank: 576, extras: [] })
    expect(parseSourceQuality('480p')).toEqual({ tier: '480p', rank: 480, extras: [] })
    expect(parseSourceQuality('360p')).toEqual({ tier: '360p', rank: 360, extras: [] })
    expect(parseSourceQuality('HD')).toEqual({ tier: 'HD', rank: 720, extras: [] })
    expect(parseSourceQuality('SD')).toEqual({ tier: 'SD', rank: 480, extras: [] })
    expect(parseSourceQuality('CAM')).toEqual({ tier: 'CAM', rank: 240, extras: [] })
  })

  it('strips redundant WxH dimensions from compound strings and keeps Otomatik as an extra', () => {
    expect(parseSourceQuality('1080p · 1918×802')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('1080p · 1920×800')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('1080p - 1920x800')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('1080p · Otomatik')).toEqual({
      tier: '1080p',
      rank: 1080,
      extras: ['Otomatik'],
    })
    expect(parseSourceQuality('1080p | Auto')).toEqual({
      tier: '1080p',
      rank: 1080,
      extras: ['Otomatik'],
    })
    expect(parseSourceQuality('1080p / Otomatik')).toEqual({
      tier: '1080p',
      rank: 1080,
      extras: ['Otomatik'],
    })
    expect(parseSourceQuality('4K · HDR10 · 3840×1600')).toEqual({
      tier: '4K',
      rank: 2160,
      extras: ['HDR10'],
    })
  })

  it('maps raw WxH dimensions to their canonical resolution tier', () => {
    expect(parseSourceQuality('3840x1600')).toEqual({ tier: '4K', rank: 2160, extras: [] })
    expect(parseSourceQuality('2560×1080')).toEqual({ tier: '1440p', rank: 1440, extras: [] })
    expect(parseSourceQuality('1918×802')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('1920x800')).toEqual({ tier: '1080p', rank: 1080, extras: [] })
    expect(parseSourceQuality('1280×536')).toEqual({ tier: '720p', rank: 720, extras: [] })
    expect(parseSourceQuality('854x480')).toEqual({ tier: '480p', rank: 480, extras: [] })
    expect(parseSourceQuality('640x360')).toEqual({ tier: '360p', rank: 360, extras: [] })
    expect(parseSourceQuality('1918×802 · Otomatik')).toEqual({
      tier: '1080p',
      rank: 1080,
      extras: ['Otomatik'],
    })
  })

  it('handles empty, auto, unknown, and long unparseable strings without overflowing the tier', () => {
    expect(parseSourceQuality('')).toEqual({ tier: '', rank: 0, extras: [] })
    expect(parseSourceQuality('   ')).toEqual({ tier: '', rank: 0, extras: [] })
    expect(parseSourceQuality('Otomatik')).toEqual({ tier: '', rank: 0, extras: [] })
    expect(parseSourceQuality('Auto')).toEqual({ tier: '', rank: 0, extras: [] })
    expect(parseSourceQuality('unknown')).toEqual({ tier: '', rank: 0, extras: [] })
    expect(parseSourceQuality('Hızlı Sunucu Uzun Etiket')).toEqual({
      tier: '',
      rank: 0,
      extras: ['Hızlı Sunucu Uzun Etiket'],
    })
  })

  it('maps dimension thresholds consistently', () => {
    expect(dimensionToTier(3840, 1600)).toEqual({ tier: '4K', rank: 2160 })
    expect(dimensionToTier(2560, 1440)).toEqual({ tier: '1440p', rank: 1440 })
    expect(dimensionToTier(1918, 802)).toEqual({ tier: '1080p', rank: 1080 })
    expect(dimensionToTier(1280, 536)).toEqual({ tier: '720p', rank: 720 })
    expect(dimensionToTier(720, 480)).toEqual({ tier: '480p', rank: 480 })
    expect(dimensionToTier(640, 360)).toEqual({ tier: '360p', rank: 360 })
  })
})
