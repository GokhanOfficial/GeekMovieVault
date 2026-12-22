import { describe, expect, it } from 'vitest'
import { genreGroupLabel, genreLabel } from './genres'
import { resetI18n, setLanguage } from '../i18n/core'

describe('genreGroupLabel', () => {
  it('falls back to a Turkish-capitalised heading for unknown groups and catch-all for blank', () => {
    expect(genreGroupLabel('bilim kurgu')).toBe('Bilim kurgu')
    expect(genreGroupLabel('kore')).toBe('Kore')
    expect(genreGroupLabel('izleme')).toBe('İzleme')
    expect(genreGroupLabel('')).toBe('Diğer')
    expect(genreGroupLabel('   ')).toBe('Diğer')
  })
})

describe('genreLabel', () => {
  it('repairs seeded spellings, preserves unknown server labels, and formats key-only fallbacks', () => {
    expect(genreLabel('crime', 'Suc')).toBe('Suç')
    expect(genreLabel('drama', 'Drama')).toBe('Dram')
    expect(genreLabel('noir', 'Kara film')).toBe('Kara film')
    expect(genreLabel('kara_film')).toBe('Kara film')
    expect(genreLabel('izlence')).toBe('İzlence')
  })
})

it('words a genre by its key in the current language, whatever the server called it', async () => {
  await setLanguage('en')
  expect(genreLabel('crime', 'Suç')).toBe('Crime')
  expect(genreLabel('noir', 'Kara film')).toBe('Kara film')
  resetI18n()
})
