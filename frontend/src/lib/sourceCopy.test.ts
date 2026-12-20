import { describe, expect, it } from 'vitest'
import { sourceLabel } from './sourceCopy'
import { makeSource } from '../test/factories'

describe('sourceLabel', () => {
  it.each([
    [
      'display + quality + lang',
      makeSource({ provider: 'provider-a', display: 'Provider A', quality: '1080p', lang: 'tr' }),
      'Provider A · 1080p · tr',
    ],
    [
      'drops empty language',
      makeSource({ display: 'Provider A', quality: '1080p', lang: '' }),
      'Provider A · 1080p',
    ],
    [
      'falls back to provider key when display is blank',
      makeSource({ provider: 'provider-a', display: '', quality: '1080p', lang: '' }),
      'provider-a · 1080p',
    ],
  ])('%s', (_, source, want) => {
    expect(sourceLabel(source)).toBe(want)
  })
})
