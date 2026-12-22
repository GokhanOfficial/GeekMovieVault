import { describe, expect, it } from 'vitest'
import { makeHomeData } from '../../test/factories'
import type { AddonCatalogMeta } from '../../api/media'
import { groupCatalogs } from './catalogGroups'
import { episodeLabel, isReadableTitle, plainMeta, stripEmoji } from './text'

describe('stripEmoji', () => {
  it.each([
    ['💥 Aksiyon', 'Aksiyon'],
    ['🇹🇷 Yerli Filmler', 'Yerli Filmler'],
    ['👨‍👩‍👧 Aile', 'Aile'],
    ['🏴‍☠️ Korsanlar', 'Korsanlar'],
    ['🗺️ Macera', 'Macera'],
    ['🪖 2. Dünya Savaşı', '2. Dünya Savaşı'],
    ['Top 100', 'Top 100'],
    ['🔥', '🔥'],
  ])('%s', (raw, shown) => {
    expect(stripEmoji(raw)).toBe(shown)
  })
})

it('plainMeta drops the middle dots', () => {
  expect(plainMeta('Film · İzlemeli.com Katalog')).toBe('Film, İzlemeli.com Katalog')
})

it('isReadableTitle', () => {
  expect(isReadableTitle('Örümcek-Adam: Yepyeni Bir Gün')).toBe(true)
  expect(isReadableTitle('1917')).toBe(true)
  expect(isReadableTitle('FX戦士くるみちゃん')).toBe(false)
})

it('episodeLabel', () => {
  expect(episodeLabel(1, 5)).toBe('S1 B5')
})

it('groupCatalogs separates lists, genres and themes', () => {
  const cats = ['🔥 Şu An Popüler', '🗺️ Macera', '💥 Aksiyon', '🌑 Kıyamet Sonrası ve Distopya', '🚀 Bilim Kurgu', '🎬 Yeni Çıkan Filmler']
    .map((name, i): AddonCatalogMeta => ({
      key: `k${i}`, manifest_id: '1', manifest_label: 'M', catalog_id: `c${i}`, type: 'movie', name, via: 'http',
    }))
  const groups = groupCatalogs(cats, makeHomeData().genres)
  expect(groups.map((g) => [g.label, g.items.map((c) => stripEmoji(c.name))])).toEqual([
    ['Listeler', ['Şu An Popüler', 'Yeni Çıkan Filmler']],
    ['Türler', ['Aksiyon', 'Bilim Kurgu', 'Macera']],
    ['Temalar', ['Kıyamet Sonrası ve Distopya']],
  ])
})
