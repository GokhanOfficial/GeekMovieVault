import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SubtitleTrack } from '../../../api/media'
import { groupSubtitles, readSubtitleLook, writeSubtitleLook } from './tracks'

function track(id: string, lang: string, label: string): SubtitleTrack {
  return { id, lang, srclang: lang.slice(0, 2), label, source: 'x', url: `/${id}` }
}

describe('groupSubtitles', () => {
  it('TestGroupsPutTheFilmsOwnTrackFirstInItsLanguage', () => {
    const groups = groupSubtitles(
      [
        { id: 0, name: 'English (İngilizce)', lang: 'en', label: 'English' },
        { id: 1, name: 'Sesotho (ST)', lang: 'st', label: 'Sesotho' },
        { id: 2, name: 'Türkçe', lang: 'tr', label: 'Türkçe' },
      ],
      [track('a', 'ger', 'Almanca · A'), track('b', 'eng', 'İngilizce · B'), track('c', 'tur', 'Türkçe · C')],
    )
    expect(groups.map((group) => group.name)).toEqual(['Türkçe', 'İngilizce', 'Almanca', 'Sesotho'])
    // The reported bug: the film's own Turkish track sat behind every addon row.
    expect(groups[0].choices.map((choice) => choice.key)).toEqual(['hls:2', 'c'])
    expect(groups[0].choices[0]).toEqual({ key: 'hls:2', label: 'Filmin kendi altyazısı', detail: undefined })
    expect(groups[1].choices[0]).toMatchObject({ key: 'hls:0', detail: 'English' })
  })

  it('TestGroupsNameAnUnmappedLanguageByTheStreamsLabel', () => {
    const [group] = groupSubtitles([{ id: 0, name: 'x', lang: 'xx' }], [])
    expect(group.name).toBe('XX')
    expect(groupSubtitles([{ id: 0, name: 'x', lang: 'st', label: 'Sesotho' }], [])[0].name).toBe('Sesotho')
  })

  it('TestGroupsLeadWithTheReleaseAndKeepTheSourceAsDetail', () => {
    const [turkish] = groupSubtitles(
      [],
      [track('a', 'tur', 'Türkçe · [OpenSubtitles] · Official · Film.2026.1080p.WEB')],
    )
    expect(turkish.choices[0]).toEqual({ key: 'a', label: 'Film.2026.1080p.WEB', detail: 'OpenSubtitles, Official' })
  })

  it('TestGroupsKeepServerOrderAndDropTheRepeatedLanguage', () => {
    const [turkish] = groupSubtitles([], [track('z', 'tur', 'Türkçe · Zed'), track('a', 'tur', 'Özel çeviri')])
    expect(turkish.choices).toEqual([
      { key: 'z', label: 'Zed' },
      { key: 'a', label: 'Özel çeviri' },
    ])
  })
})

describe('groupSubtitles by language id', () => {
  const external = (id: string, lang: string, srclang: string, label: string): SubtitleTrack => ({
    id, lang, srclang, label, source: 'x', url: `/${id}`,
  })

  it('TestGroupsMergeEverySpellingUnderSrclang', () => {
    const groups = groupSubtitles(
      [{ id: 0, name: 'x', label: 'Türkçe' }],
      [external('a', 'turkish', 'tr', 'Türkçe · A'), external('b', '', 'und', 'Altyazı · B')],
    )
    expect(groups.map((group) => [group.id, group.name, group.choices.length])).toEqual([
      ['tr', 'Türkçe', 2],
      ['und', 'Bilinmeyen', 1],
    ])
  })

  it('TestGroupsUseTheAddonTagWhenTheServerCouldNotTell', () => {
    const groups = groupSubtitles([], [external('a', 'tr', 'und', 'A'), external('b', 'xx', 'und', 'B')])
    expect(groups.map((group) => group.name)).toEqual(['Türkçe', 'XX'])
  })

  it('TestLanguageNamesStayAsTheyWere', () => {
    const codes = ['tr', 'en', 'de', 'fr', 'es', 'ja', 'ko', 'ru', 'it', 'ar', 'pt']
    const groups = groupSubtitles([], codes.map((code) => external(code, code, code, 'x')))
    expect(Object.fromEntries(groups.map((group) => [group.id, group.name]))).toEqual({
      tr: 'Türkçe', en: 'İngilizce', de: 'Almanca', fr: 'Fransızca', es: 'İspanyolca', ja: 'Japonca',
      ko: 'Korece', ru: 'Rusça', it: 'İtalyanca', ar: 'Arapça', pt: 'Portekizce',
    })
  })
})

describe('subtitle look', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('TestLookRoundTripsAndRejectsUnknownValues', () => {
    writeSubtitleLook({ size: 'huge', background: 'box' })
    expect(readSubtitleLook()).toEqual({ size: 'huge', background: 'box' })
    localStorage.setItem('movie-archive:subtitle-look', '{"size":"tiny","background":"neon"}')
    expect(readSubtitleLook()).toEqual({ size: 'medium', background: 'shadow' })
  })

  it('TestLookSurvivesBlockedStorage', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    expect(readSubtitleLook()).toEqual({ size: 'medium', background: 'shadow' })
  })
})
