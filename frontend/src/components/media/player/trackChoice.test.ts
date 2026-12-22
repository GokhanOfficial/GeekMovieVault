import { describe, expect, it } from 'vitest'
import type { SubtitleTrack } from '../../../api/media'
import type { LanguagePair, SubtitleChoice } from '../../../api/preferences'
import {
  SUBTITLES_OFF,
  chooseAudio,
  chooseSubtitle,
  namesOtherEpisode,
  parseRelease,
  releaseSimilarity,
  rememberEmbedded,
  rememberExternal,
  sourceAudioLanguage,
  type StreamTrack,
  type SubtitleInput,
} from './trackChoice'
import { externalLanguage, trackLanguage } from './tracks'

const track = (id: number, lang: string, name = '', forced?: boolean): StreamTrack => ({ id, lang, name, forced })
const sub = (id: string, srclang: string, release = '', extra: Partial<SubtitleTrack> = {}): SubtitleTrack => ({
  id,
  lang: srclang,
  srclang,
  release,
  label: `X · ${release}`,
  source: 'addon-1',
  url: `/s/${id}`,
  ...extra,
})
const saved = (kind: SubtitleChoice['kind'], lang: string, patch: Partial<SubtitleChoice> = {}): SubtitleChoice => ({
  kind,
  lang,
  name: '',
  release: '',
  source: '',
  ...patch,
})

describe('trackLanguage', () => {
  it.each([
    [{ lang: 'tur' }, 'tr'],
    [{ lang: 'en-US' }, 'en'],
    [{ lang: 'pt_BR' }, 'pt'],
    [{ lang: 'turkish' }, 'tr'],
    [{ lang: 'und', name: 'Türkçe Dublaj' }, 'tr'],
    [{ lang: '', name: 'ITALIAN 5.1' }, 'it'],
    [{ name: 'Deutsch (Stereo)' }, 'de'],
    [{ lang: 'swe', name: 'Svenska' }, 'swe'],
    [{ lang: 'und', name: 'audio_1' }, ''],
    [{}, ''],
  ])('%j is %s', (input, expected) => expect(trackLanguage(input)).toBe(expected))

  it('falls back to the tag of the add-on when the server could not tell', () => {
    expect(externalLanguage(sub('a', 'und', '', { lang: 'tur' }))).toBe('tr')
    expect(externalLanguage(sub('a', 'tr', '', { lang: 'xx' }))).toBe('tr')
  })
})

describe('parseRelease', () => {
  it.each<[string, Partial<ReturnType<typeof parseRelease>>]>([
    [
      'Some.Show.S01E02.The.Name.1080p.WEB-DL.DDP5.1.H.264-GRPA',
      { group: 'grpa', source: 'webdl', resolution: '1080p', codec: 'x264', tenBit: false },
    ],
    ['Some Show S01E02 1080p WEB-DL DDP5 1 H 264 GRPA', { group: 'grpa', source: 'webdl', codec: 'x264' }],
    ['Some.Show.S01E02.2160p.UHD.BluRay.x265.10bit.HDR10.DV-GRPB.srt', {
      group: 'grpb', source: 'bluray', resolution: '2160p', codec: 'x265', tenBit: true, hdr: ['hdr', 'dv'],
    }],
    ['[GrpC] Some Show - 05 [1080p HEVC 10-bit]', { group: 'grpc', codec: 'x265', tenBit: true, resolution: '1080p' }],
    ['Some Show - 02 [1080p] [GRPA] v2', { group: 'grpa', resolution: '1080p' }],
    ['Some.Show.S01.COMPLETE.720p.BRRip.DDP5.1x265', { group: '', source: 'bluray', codec: 'x265', resolution: '720p' }],
    ['10bit WEBRip', { group: '', source: 'webrip', tenBit: true }],
    ['Some.Film.2020.EXTENDED.1080p.BluRay.x264-GRPA.HI.en', { group: 'grpa', edition: ['extended'] }],
    ["Some.Film.2020.Director's.Cut.1080p.WEB.h264-GRPA[tag]", { group: 'grpa', source: 'web', edition: ['directorscut'] }],
    ['A.Web.of.Things.S01E01.1080p.HDTV.x264-GRPA', { source: 'tv', group: 'grpa' }],
    ['Some.Show.S01E02.1080p.WEB-DL', { group: '', source: 'webdl' }],
    ['Spider-Thing', { group: '', source: '' }],
    ['Signs.2002.1080p.BluRay.x264-GRPA', { special: '' }],
    ['Some.Show.S01E02.1080p.WEB.x264-GRPA.Forced', { special: 'partial', group: 'grpa' }],
    ['', { group: '', source: '', other: [] }],
  ])('%s', (name, expected) => expect(parseRelease(name)).toMatchObject(expected))
})

describe('releaseSimilarity', () => {
  /** The candidate the reference is closest to, first of equals. */
  const closest = (reference: string, candidates: string[]) => {
    const scores = candidates.map((name) => releaseSimilarity(parseRelease(reference), parseRelease(name)))
    return candidates[scores.indexOf(Math.max(...scores))]
  }

  it.each([
    [
      'the same source type and depth',
      '10bit WEBRip',
      [
        'Some.Show.S01E03.1080p.BluRay.x264-GRPA',
        'Some.Show.S01E03.1080p.WEB-DL.x264-GRPB',
        'Some.Show.S01E03.1080p.10bit.WEBRip.x265-GRPC',
        'Some.Show.S01E03.1080p.WEBRip.x264-GRPD',
      ],
      2,
    ],
    [
      'the group before resolution and codec',
      'Some.Show.S01E02.1080p.WEB-DL.x264-GRPA',
      ['Some.Show.S01E03.1080p.WEB-DL.x264-GRPB', 'Some.Show.S01E03.720p.WEB-DL.x265-GRPA'],
      1,
    ],
    [
      'the source type before resolution, codec and depth',
      'Some.Show.S01E02.1080p.BluRay.x265.10bit-GRPA',
      ['Some.Show.S01E03.1080p.HDTV.x265.10bit-GRPB', 'Some.Show.S01E03.720p.BluRay.x264-GRPC'],
      1,
    ],
    [
      'web-dl for a webrip rather than a disc',
      'Some.Show.S01E02.1080p.WEBRip.x264-GRPA',
      ['Some.Show.S01E03.1080p.BluRay.x264-GRPB', 'Some.Show.S01E03.1080p.WEB-DL.x264-GRPC'],
      1,
    ],
    [
      'the same edition',
      'Some.Film.2020.1080p.BluRay.x264-GRPA',
      ['Some.Film.2020.EXTENDED.1080p.BluRay.x264-GRPB', 'Some.Film.2020.720p.BluRay.x264-GRPC'],
      1,
    ],
    [
      'HDR among equals',
      'Some.Film.2020.2160p.WEB-DL.HDR.x265',
      ['Some.Film.2020.2160p.WEB-DL.x265', 'Some.Film.2020.2160p.WEB-DL.HDR10.HEVC'],
      1,
    ],
    [
      'spaces and brackets like dots',
      'Some.Show.S01E02.1080p.WEBRip.x265-GRPA',
      ['Some Show - S01E03 (1080p BluRay x265 GRPB)', 'Some Show - S01E03 (1080p WEB-Rip H265 GRPA)'],
      1,
    ],
    ['nothing by the words of the title', 'The.Long.Name.720p', ['Other', 'The Long Name'], 0],
  ])('prefers %s', (_why, reference, candidates, winner) =>
    expect(closest(reference, candidates)).toBe(candidates[winner]),
  )
})

describe('namesOtherEpisode', () => {
  it.each<[string, number, number, boolean]>([
    ['Some.Show.S01E02.1080p.WEB-DL', 1, 2, false],
    ['Some.Show.S01E03.1080p.WEB-DL', 1, 2, true],
    ['Some.Show.S02E02.1080p.WEB-DL', 1, 2, true],
    ['Some.Show.s1e2', 1, 2, false],
    ['Some Show 1x02 720p', 1, 2, false],
    ['Some Show 1x03 720p', 1, 2, true],
    ['Some.Show.S01.1080p.DDP5.1x265', 1, 2, false],
    ['Some.Show.S01E02-1080p', 1, 9, true],
    ['Some.Show.S01E01-E04.1080p', 1, 3, false],
    ['Some.Show.S01E01E02.1080p', 1, 2, false],
    ['Some.Show.S01E01-E04.1080p', 1, 5, true],
    ['Some.Show.S01.COMPLETE.1080p', 1, 7, false],
    ['Some.Show.S02.COMPLETE.1080p', 1, 7, true],
    ['Some.Show.S01-S03.1080p', 2, 7, false],
    ['Some Show Season 2 Episode 4', 2, 4, false],
    ['Some Show 2. Sezon 5. Bölüm', 2, 4, true],
    ['The.100.S01E05.720p', 1, 5, false],
    ['24.S02E03.720p', 2, 3, false],
    ['[GrpC] Some Show - 05 [1080p].ass', 1, 5, false],
    ['[GrpC] Some Show - 06 [1080p].ass', 1, 5, true],
    ['[GrpC] Some Show S2 - 05 [1080p]', 2, 6, true],
    // Counted from the start of the show: says nothing about a later season.
    ['[GrpC] Some Show - 29 [1080p]', 2, 5, false],
    ['Some Show 1080p 10bit', 1, 2, false],
    ['10bit WEBRip', 1, 2, false],
  ])('%s for S%iE%i: %s', (name, season, episode, other) =>
    expect(namesOtherEpisode(name, season, episode)).toBe(other),
  )

  it('never excludes anything for a film', () => expect(namesOtherEpisode('Some.Film.S01E02')).toBe(false))
})

describe('chooseAudio', () => {
  const tracks = [track(0, 'en', 'English'), track(1, 'tr', 'Türkçe'), track(2, 'en', 'English Commentary'), track(3, 'ja', '')]

  it.each<[string, LanguagePair, { lang: string; name: string } | undefined, StreamTrack[], number | null]>([
    ['the primary language', ['tr', 'en'], undefined, tracks, 1],
    ['the second when the first is absent', ['de', 'en'], undefined, tracks, 0],
    ['nothing without a match', ['de', ''], undefined, tracks, null],
    ['nothing without preferences', ['', ''], undefined, tracks, null],
    ['a full track before a commentary', ['en', ''], undefined, [tracks[2], tracks[0]], 0],
    ['a commentary when it is all there is', ['en', ''], undefined, [tracks[2]], 2],
    ['the saved language before the defaults', ['tr', ''], { lang: 'ja', name: 'x' }, tracks, 3],
    ['the saved name within the language', ['tr', ''], { lang: 'en', name: 'Commentary by the cast' }, tracks, 2],
    ['not a commentary for a normal pick', ['', ''], { lang: 'en', name: 'English Stereo Track' }, [tracks[2], tracks[0]], 0],
    ['the defaults when the saved language is absent', ['tr', ''], { lang: 'ko', name: '' }, tracks, 1],
  ])('takes %s', (_what, defaults, choice, list, expected) =>
    expect(chooseAudio({ defaults, saved: choice, tracks: list })).toBe(expected),
  )
})

describe('chooseSubtitle', () => {
  const choose = (patch: Partial<SubtitleInput>) =>
    chooseSubtitle({
      defaults: ['', ''],
      embedded: [],
      external: [],
      settled: true,
      audioLang: 'en',
      playing: { name: '1080p', audioLang: '', season: 1, episode: 2 },
      ...patch,
    })
  const web = sub('web', 'tr', 'Some.Show.S01E02.1080p.WEBRip.10bit-GRPA')
  const disc = sub('disc', 'tr', 'Some.Show.S01E02.720p.BluRay-GRPB')
  const other = sub('other', 'tr', 'Some.Show.S01E03.1080p.WEBRip.10bit-GRPA')

  it.each<[string, Partial<SubtitleInput>, string | null]>([
    ['nothing without preferences', { embedded: [track(0, 'tr')], external: [web] }, null],
    ['the embedded default', { defaults: ['tr', ''], embedded: [track(0, 'en'), track(1, 'tr')], external: [web] }, 'hls:1'],
    ['the embedded default at once', { defaults: ['tr', ''], embedded: [track(1, 'tr')], settled: false }, 'hls:1'],
    ['no guess while the list loads', { defaults: ['tr', 'en'], embedded: [track(1, 'en')], settled: false }, null],
    ['the external default closest to the source', { defaults: ['tr', ''], external: [disc, web] }, 'web'],
    ['the server order among equals', { defaults: ['tr', ''], external: [sub('a', 'tr', 'x'), sub('b', 'tr', 'y')] }, 'a'],
    ['the second language', { defaults: ['de', 'tr'], external: [web] }, 'web'],
    ['off when that language is heard', { defaults: ['tr', 'en'], audioLang: 'tr', embedded: [track(0, 'en')] }, ''],
    ['off before the list has loaded', { defaults: ['tr', ''], audioLang: 'tr', settled: false }, ''],
    ['off when the second language is heard', { defaults: ['de', 'en'], embedded: [track(0, 'en')] }, ''],
    ['no other episode', { defaults: ['tr', ''], external: [other] }, null],
    ['a full external before signs', { defaults: ['tr', ''], embedded: [track(0, 'tr', 'Signs & Songs')], external: [web] }, 'web'],
    ['a full track before a flagged one', { defaults: ['tr', ''], embedded: [track(0, 'tr', 'Türkçe', true), track(1, 'tr')] }, 'hls:1'],
    ['the second language before signs', { defaults: ['tr', 'de'], embedded: [track(0, 'tr', 'Forced'), track(1, 'de')] }, 'hls:1'],
    ['signs when there is nothing else', { defaults: ['tr', ''], embedded: [track(0, 'tr', 'Forced')] }, 'hls:0'],
    ['saved off', { saved: SUBTITLES_OFF, defaults: ['tr', ''], embedded: [track(0, 'tr')] }, ''],
    ['the saved embedded language, even when heard', { saved: saved('embedded', 'en'), embedded: [track(3, 'en')] }, 'hls:3'],
    [
      'the closest name of the saved embedded one',
      { saved: saved('embedded', 'tr', { name: 'Türkçe SDH' }), embedded: [track(0, 'tr', 'Türkçe'), track(1, 'tr', 'Türkçe SDH')] },
      'hls:1',
    ],
    ['an external one for an absent embedded', { saved: saved('embedded', 'tr'), external: [disc, web] }, 'web'],
    ['no guess for an absent embedded', { saved: saved('embedded', 'tr'), settled: false }, null],
    ['the defaults for an absent saved language', { saved: saved('embedded', 'ko'), defaults: ['tr', ''], external: [web] }, 'web'],
    ['a full external for a picked full embedded', { saved: saved('embedded', 'tr', { name: 'Türkçe' }), embedded: [track(0, 'tr', 'Forced')], external: [web] }, 'web'],
    ['the defaults before signs in the picked language', { saved: saved('embedded', 'en', { name: 'English' }), defaults: ['tr', ''], embedded: [track(1, 'en', 'English (forced)'), track(2, 'tr')] }, 'hls:2'],
    ['signs in the picked language without defaults', { saved: saved('embedded', 'en', { name: 'English' }), embedded: [track(1, 'en', 'English (forced)')] }, 'hls:1'],
    ['the closest saved release', { saved: saved('external', 'tr', { release: '10bit WEBRip' }), external: [disc, other, web] }, 'web'],
    ['the list before an embedded one', { saved: saved('external', 'tr'), embedded: [track(0, 'tr')], settled: false }, null],
    ['an embedded one for an absent external', { saved: saved('external', 'tr'), embedded: [track(0, 'tr')], external: [other] }, 'hls:0'],
    ['the first of the language without any likeness', { saved: saved('external', 'tr', { release: 'zzz' }), external: [sub('e', 'en', 'zzz'), sub('a', 'tr', 'x'), sub('b', 'tr', 'y')] }, 'a'],
  ])('takes %s', (_what, input, expected) => expect(choose(input)).toBe(expected))

  it('remembers what tells a flagged track and an unnamed release apart', () => {
    expect(rememberEmbedded(track(0, 'tr', 'Türkçe', true)).name).toBe('Türkçe forced')
    expect(rememberExternal(sub('a', 'tr', '', { label: 'Türkçe · addon-1 · 10bit WEBRip' }))).toMatchObject({
      kind: 'external',
      lang: 'tr',
      release: '10bit WEBRip',
      source: 'addon-1',
    })
  })
})

describe('sourceAudioLanguage', () => {
  const info = (language: string) => ({ id: 's', directPlayable: false, audioTracks: [{ language }] })
  it.each([
    [{ lang: 'TR Dublaj' }, 'tr'],
    [{ lang: 'TR Altyazı' }, ''],
    [{ lang: 'TR Dublaj / Altyazı' }, ''],
    [{ lang: 'eng' }, 'en'],
    [{ lang: 'multi' }, ''],
    [{ lang: 'TR Dublaj', info: info('eng') }, 'en'],
    [{ lang: 'eng', info: info('und') }, 'en'],
  ])('%j is %s', (source, expected) => expect(sourceAudioLanguage(source)).toBe(expected))
})
