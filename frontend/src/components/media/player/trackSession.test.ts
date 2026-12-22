import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { SubtitleTrack } from '../../../api/media'
import type { LanguagePair, TrackChoice } from '../../../api/preferences'
import type { StreamTrack } from './trackChoice'
import { TrackSession, type TrackSetup } from './trackSession'

const EN: StreamTrack = { id: 0, lang: 'en', name: 'English' }
const TR: StreamTrack = { id: 1, lang: 'tr', name: 'Türkçe' }
const external = (id: string, srclang = 'tr', release = 'Some.Show.S01E01.1080p.WEBRip-GRPA'): SubtitleTrack => ({
  id, srclang, lang: srclang, release, label: release, source: 'addon-1', url: `/${id}`,
})

const audio = vi.fn()
const subtitle = vi.fn()
const onPick = vi.fn()
let session: TrackSession

const setup = (audioPair: LanguagePair, subtitlePair: LanguagePair, patch: Partial<TrackSetup> = {}): TrackSetup => ({
  ready: true,
  defaults: { audio: audioPair, subtitle: subtitlePair },
  choice: {},
  playing: { name: '1080p', audioLang: '', season: 1, episode: 1 },
  onPick,
  ...patch,
})

beforeEach(() => {
  vi.clearAllMocks()
  session = new TrackSession({ audio, subtitle })
})

describe('TrackSession', () => {
  it('does nothing without a setup, as in live TV', () => {
    session.setExternal([external('a')], true)
    session.setStream([EN, TR], [TR], 0)
    session.pickAudio(1)
    expect(audio).not.toHaveBeenCalled()
    expect(subtitle).not.toHaveBeenCalled()
  })

  it.each(['subtitles first', 'tracks first'])('applies an external default with the %s', (order) => {
    session.setSetup(setup(['', ''], ['tr', '']))
    const steps = [() => session.setExternal([external('a')], true), () => session.setStream([EN], [], 0)]
    if (order === 'tracks first') steps.reverse()
    steps[0]()
    expect(subtitle).not.toHaveBeenCalled()
    steps[1]()
    expect(subtitle.mock.calls).toEqual([['a']])
  })

  it('chooses audio before the subtitles of the stream are known', () => {
    session.setSetup(setup(['tr', ''], ['tr', '']))
    session.setAudio([EN, TR])
    expect(audio.mock.calls).toEqual([[1]])
    expect(subtitle).not.toHaveBeenCalled()
    session.setStream([EN, TR], [TR], 1)
    expect(subtitle.mock.calls).toEqual([['']])
    expect(audio).toHaveBeenCalledTimes(1)
  })

  it('applies late preferences, but not over a pick', () => {
    session.setSetup(setup(['', ''], ['', ''], { ready: false }))
    session.setExternal([], true)
    session.setStream([EN, TR], [EN, TR], 0)
    session.pickAudio(0)
    session.setSetup(setup(['tr', ''], ['tr', '']))
    expect(audio).not.toHaveBeenCalled()
    expect(subtitle.mock.calls).toEqual([['hls:1']])
  })

  it('keeps a pick when the list it was waiting for arrives', () => {
    session.setSetup(setup(['', ''], ['tr', '']))
    session.setStream([EN], [EN], 0)
    session.pickSubtitle('hls:0')
    session.setExternal([external('a')], true)
    expect(subtitle).not.toHaveBeenCalled()
  })

  it('decides once, whatever arrives later', () => {
    session.setSetup(setup(['', ''], ['tr', '']))
    session.setExternal([external('a')], true)
    session.setStream([EN], [], 0)
    session.setStream([EN, TR], [TR], 0)
    session.setExternal([external('b'), external('a')], true)
    session.setSetup(setup(['tr', ''], ['en', '']))
    expect(subtitle.mock.calls).toEqual([['a']])
  })

  it('leaves subtitles alone when audio is picked', () => {
    session.setSetup(setup(['en', ''], ['tr', '']))
    session.setStream([EN, TR], [TR], 0)
    subtitle.mockClear()
    session.pickAudio(1)
    session.setExternal([], true)
    expect(subtitle).not.toHaveBeenCalled()
  })

  it('goes by the source when the stream does not say what is heard', () => {
    const playing = { name: '', audioLang: 'tr', season: 1, episode: 1 }
    session.setSetup(setup(['', ''], ['tr', ''], { playing }))
    session.setExternal([external('a')], true)
    session.setStream([], [], -1)
    expect(subtitle.mock.calls).toEqual([['']])
  })

  it('keeps everything for the same stream and starts over for another', () => {
    session.setSetup(setup(['tr', ''], ['', '']))
    session.setStream([EN, TR], [], 0)
    session.restart(true)
    session.setStream([EN, TR], [], 0)
    expect(audio).toHaveBeenCalledTimes(1)
    session.restart(false)
    session.setStream([{ ...TR, id: 0 }, { ...EN, id: 1 }], [], 1)
    expect(audio.mock.calls).toEqual([[1], [0]])
  })

  it('reports picks only, in words that hold in the next episode', () => {
    session.setSetup(setup(['tr', ''], ['tr', 'en']))
    session.setExternal([external('a')], true)
    session.setStream([EN, TR], [EN], 0)
    expect(onPick).not.toHaveBeenCalled()
    session.pickAudio(0)
    session.pickSubtitle('hls:0')
    session.pickSubtitle('a')
    session.pickSubtitle('')
    expect(onPick.mock.calls.map(([part]) => part as TrackChoice)).toMatchObject([
      { audio: { lang: 'en', name: 'English' } },
      { subtitle: { kind: 'embedded', lang: 'en', name: 'English' } },
      { subtitle: { kind: 'external', lang: 'tr', release: 'Some.Show.S01E01.1080p.WEBRip-GRPA', source: 'addon-1' } },
      { subtitle: { kind: 'off' } },
    ])
  })
})
