import { describe, expect, it } from 'vitest'
import { tmdbSize } from './image'

describe('tmdbSize', () => {
  it('TestTmdbSizeSwapsTheRendition', () => {
    expect(tmdbSize('https://image.tmdb.org/t/p/w1280/a.jpg', 'w300')).toBe('https://image.tmdb.org/t/p/w300/a.jpg')
  })

  it('TestTmdbSizeUpgradesAnInsecureUrl', () => {
    expect(tmdbSize('http://image.tmdb.org/t/p/w500/a.jpg', 'w92')).toBe('https://image.tmdb.org/t/p/w92/a.jpg')
  })

  it('TestTmdbSizeLeavesOtherHostsAndEmptyValuesAlone', () => {
    expect(tmdbSize('https://cdn.example/w500/a.jpg', 'w92')).toBe('https://cdn.example/w500/a.jpg')
    expect(tmdbSize('', 'w92')).toBe('')
    expect(tmdbSize(null, 'w92')).toBe('')
  })
})
