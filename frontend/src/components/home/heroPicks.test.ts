import { describe, expect, it } from 'vitest'
import { makeHomeData, makeMediaItem, makeShelf } from '../../test/factories'
import { pickHeroes } from './heroPicks'
import { resetI18n, setLanguage } from '../../i18n/core'

const item = (id: number, title: string, vote: number, extra = {}) =>
  makeMediaItem({ id: `tmdb:movie:${id}`, title, vote_average: vote, ...extra })

describe('pickHeroes', () => {
  it('takes the best title of each shelf, deduplicated', () => {
    const picks = pickHeroes(
      makeHomeData({
        hero: null,
        shelves: [
          makeShelf({ key: 'a', items: [item(1, 'Biri', 7.283), item(2, 'İkisi', 8.137)] }),
          makeShelf({ key: 'b', items: [item(2, 'İkisi', 8.137), item(3, 'Üçü', 7.911)] }),
        ],
      }),
      2026,
    )
    expect(picks.map((pick) => pick.item.title)).toEqual(['İkisi', 'Üçü'])
  })

  it('skips titles it cannot set: no backdrop, no overview, not Latin, low vote', () => {
    const picks = pickHeroes(
      makeHomeData({
        hero: null,
        shelves: [
          makeShelf({
            items: [
              item(1, 'Görselsiz', 8.137, { backdrop: '' }),
              item(2, 'Özetsiz', 8.137, { overview: '' }),
              item(3, '斗破苍穹', 8.137),
              item(4, 'Zayıf', 5.213),
            ],
          }),
        ],
      }),
    )
    expect(picks).toEqual([])
  })

  it('prefers a well-voted title over one scored by a handful of people', () => {
    const picks = pickHeroes(
      makeHomeData({ hero: null, shelves: [makeShelf({ items: [item(1, 'Üç oy', 9), item(2, 'Binlerce oy', 8.137)] })] }),
    )
    expect(picks[0].item.title).toBe('Binlerce oy')
  })

  it('never returns more than five', () => {
    const shelves = Array.from({ length: 9 }, (_, i) => makeShelf({ key: `s${i}`, items: [item(i + 1, `Film ${i}`, 8.137)] }))
    expect(pickHeroes(makeHomeData({ hero: null, shelves }))).toHaveLength(5)
  })
})

it('reads Cyrillic titles in Russian only', async () => {
  const data = makeHomeData({ hero: null, shelves: [makeShelf({ items: [item(1, 'Брат', 8.137)] })] })
  await setLanguage('en')
  expect(pickHeroes(data, 2026)).toEqual([])
  await setLanguage('ru')
  expect(pickHeroes(data, 2026).map((pick) => pick.item.title)).toEqual(['Брат'])
  resetI18n()
})
