import { beforeEach, describe, expect, it } from 'vitest'
import type { SkipSegment } from '../../../api/media'
import {
  DEFAULT_SKIP_PREFS,
  SKIP_PREFS_KEY,
  findActiveSegment,
  readSkipPrefs,
  resolveSkipAction,
  shouldAutoSkip,
  writeSkipPrefs,
} from './skipSegments'

const seg = (type: SkipSegment['type'], start: number, end: number | null): SkipSegment => ({
  type,
  start,
  end,
  source: 'introdb',
})

describe('findActiveSegment', () => {
  const list = [seg('intro', 10, 90), seg('outro', 1300, null)]
  it('is inclusive of start and exclusive of end', () => {
    expect(findActiveSegment(list, 10, 1400)).toBe(list[0])
    expect(findActiveSegment(list, 89.9, 1400)).toBe(list[0])
    expect(findActiveSegment(list, 90, 1400)).toBeNull()
    expect(findActiveSegment(list, 9.9, 1400)).toBeNull()
  })
  it('treats a null end as the end of the video', () => {
    expect(findActiveSegment(list, 1399, 1400)).toBe(list[1])
    expect(findActiveSegment(list, 1400, 1400)).toBeNull()
    expect(findActiveSegment(list, 99999, 0)).toBe(list[1])
  })
  it('ignores a non-finite time', () => {
    expect(findActiveSegment(list, Number.NaN, 1400)).toBeNull()
  })
})

describe('resolveSkipAction', () => {
  it('seeks past intro, recap and preview', () => {
    expect(resolveSkipAction(seg('intro', 0, 60), [], 1400, false)).toEqual({ label: 'İntroyu atla', action: 'seek', target: 60 })
    expect(resolveSkipAction(seg('recap', 0, 30), [], 1400, false)).toEqual({ label: 'Özeti atla', action: 'seek', target: 30 })
    expect(resolveSkipAction(seg('preview', 0, 20), [], 1400, false)).toEqual({ label: 'Önizlemeyi atla', action: 'seek', target: 20 })
  })
  it('uses the duration for an open-ended intro', () => {
    expect(resolveSkipAction(seg('intro', 0, null), [], 500, false).target).toBe(500)
  })
  it('jumps an outro to a later post_credits start', () => {
    const outro = seg('outro', 1200, 1300)
    const post = seg('post_credits', 1350, null)
    expect(resolveSkipAction(outro, [outro, post], 1400, true)).toEqual({
      label: 'Jenerik sonrasına geç',
      action: 'seek',
      target: 1350,
    })
  })
  it('seeks to outro end when a scene follows the credits', () => {
    const outro = seg('outro', 1200, 1300)
    expect(resolveSkipAction(outro, [outro], 1400, true)).toEqual({ label: 'Jeneriği atla', action: 'seek', target: 1300 })
  })
  it('offers the next episode at an outro that ends with the video', () => {
    const outro = seg('outro', 1200, 1395)
    expect(resolveSkipAction(outro, [outro], 1400, true)).toEqual({ label: 'Sonraki bölüm', action: 'next' })
  })
  it('falls back to seeking to the end without a next episode', () => {
    const outro = seg('outro', 1200, null)
    expect(resolveSkipAction(outro, [outro], 1400, false)).toEqual({ label: 'Jeneriği atla', action: 'seek', target: 1400 })
  })
  it('handles post_credits', () => {
    const post = seg('post_credits', 1350, 1390)
    expect(resolveSkipAction(post, [post], 1400, true)).toEqual({ label: 'Sonraki bölüm', action: 'next' })
    expect(resolveSkipAction(post, [post], 1400, false)).toEqual({ label: 'Jenerik sonrasını atla', action: 'seek', target: 1390 })
  })
})

describe('skip preferences', () => {
  beforeEach(() => localStorage.clear())
  it('defaults to button mode', () => {
    expect(readSkipPrefs()).toEqual(DEFAULT_SKIP_PREFS)
    expect(shouldAutoSkip(seg('intro', 0, 10), readSkipPrefs())).toBe(false)
  })
  it('round-trips and maps types to flags', () => {
    writeSkipPrefs({ autoSkipIntro: true, autoSkipRecap: false, autoSkipOutro: true })
    const prefs = readSkipPrefs()
    expect(shouldAutoSkip(seg('intro', 0, 10), prefs)).toBe(true)
    expect(shouldAutoSkip(seg('recap', 0, 10), prefs)).toBe(false)
    expect(shouldAutoSkip(seg('outro', 0, 10), prefs)).toBe(true)
    expect(shouldAutoSkip(seg('post_credits', 0, 10), prefs)).toBe(false)
    expect(shouldAutoSkip(seg('preview', 0, 10), prefs)).toBe(false)
  })
  it('survives corrupt storage', () => {
    localStorage.setItem(SKIP_PREFS_KEY, '{nope')
    expect(readSkipPrefs()).toEqual(DEFAULT_SKIP_PREFS)
  })
})
