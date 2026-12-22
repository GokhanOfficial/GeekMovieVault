import { describe, expect, it } from 'vitest'
import type { HomeData } from '../../api/media'
import { makeMediaItem } from '../../test/factories'
import { groupCatalogs } from './catalogGroups'
import { buildRows } from './homeRows'

describe('home rows and catalogue groups use stable ids', () => {
  it('renames the raw shelves by shelf key, not by their Turkish title', () => {
    const items = [makeMediaItem()]
    const shelf = (key: string, title: string, genre_key?: string) => ({ key, title, genre_key, subtitle: '', variant: 'poster', items })
    const rows = buildRows({ shelves: [shelf('korean', 'whatever'), shelf('crime', 'Crime', 'crime'), shelf('other', 'Suc')] } as unknown as HomeData)
    expect(rows.map((row) => row.title)).toEqual(['Kore dizileri', 'Suç', 'Suc'])
  })

  it('gives each catalogue group an id beside its label', () => {
    const cat = (name: string) => ({ key: name, manifest_id: 'm', manifest_label: '', catalog_id: name, type: 'movie', name })
    const groups = groupCatalogs([cat('Popular'), cat('Korku'), cat('Uzay')] as never)
    expect(groups.map((group) => [group.id, group.label])).toEqual([
      ['lists', 'Listeler'],
      ['genres', 'Türler'],
      ['themes', 'Temalar'],
    ])
  })
})
