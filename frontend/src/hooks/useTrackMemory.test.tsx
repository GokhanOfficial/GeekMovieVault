import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import type { Preferences, TrackChoice } from '../api/preferences'
import { callsTo, deferredResponse, onRoute, replyWith, replyWithError, resetApiMock } from '../test/apiMock'
import { useTrackMemory } from './useTrackMemory'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const PREFERENCES = '/user/preferences'
const NO_PAIRS = { audio: ['', ''], subtitle: ['', ''] } as Preferences['playback']['movie']
const preferences = (patch: Partial<Preferences> = {}): Preferences => ({
  ui_language: null,
  remember_tracks: true,
  playback: { movie: NO_PAIRS, series: { audio: ['tr', 'en'], subtitle: ['tr', ''] } },
  ...patch,
})
const audio = (lang: string): TrackChoice => ({ audio: { lang, name: '' } })
const OFF: TrackChoice = { subtitle: { kind: 'off', lang: '', name: '', release: '', source: '' } }

let titles = 0
let media = ''
let url = ''
const mount = (userId: number | undefined = 1) =>
  renderHook(({ episode }) => useTrackMemory(userId, media, 'series', episode), { initialProps: { episode: '1:1' } })
const saves = () => callsTo(url).filter((call) => call.method === 'put').map((call) => call.body)

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
  titles += 1
  media = `tmdb:serie:${titles}`
  url = `/user/track-choice/${media}`
  replyWith('get', PREFERENCES, preferences())
  replyWith('get', url, { choice: null })
  replyWith('put', url, { choice: null })
})
afterEach(() => vi.restoreAllMocks())

describe('useTrackMemory', () => {
  it('loads once per title and hands over the group and the saved choice', async () => {
    replyWith('get', url, { choice: audio('en') })
    const { result, rerender } = mount()
    expect(result.current.ready).toBe(false)
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(result.current.defaults.audio).toEqual(['tr', 'en'])
    expect(result.current.choice).toEqual(audio('en'))
    rerender({ episode: '1:2' })
    expect(callsTo(PREFERENCES)).toHaveLength(1)
    expect(callsTo(url)).toHaveLength(1)
  })

  it('reads changed preferences when the next title opens', async () => {
    const first = mount()
    await waitFor(() => expect(first.result.current.ready).toBe(true))
    first.unmount()
    replyWith('get', PREFERENCES, preferences({ playback: { movie: NO_PAIRS, series: NO_PAIRS } }))
    const second = mount()
    await waitFor(() => expect(second.result.current.ready).toBe(true))
    expect(second.result.current.defaults.audio).toEqual(['', ''])
  })

  it('asks for nothing when nobody is signed in', () => {
    renderHook(() => useTrackMemory(undefined, media, 'series', '1:1'))
    expect(callsTo(PREFERENCES)).toHaveLength(0)
  })

  it('uses a pick in the next episode although saving it failed, and tries again', async () => {
    replyWithError('put', url)
    const { result, rerender } = mount()
    await waitFor(() => expect(result.current.ready).toBe(true))
    act(() => result.current.onPick(audio('en')))
    await waitFor(() => expect(saves()).toHaveLength(1))
    replyWith('put', url, { choice: null })
    await act(async () => rerender({ episode: '1:2' }))
    expect(result.current.choice).toEqual(audio('en'))
    expect(saves()).toEqual([audio('en'), audio('en')])
  })

  it('sends one request at a time, the newest picks last', async () => {
    const first = deferredResponse()
    onRoute('put', url, () => first.promise)
    const { result } = mount()
    await waitFor(() => expect(result.current.ready).toBe(true))
    act(() => {
      result.current.onPick(audio('en'))
      result.current.onPick(audio('de'))
      result.current.onPick(audio('tr'))
      result.current.onPick(OFF)
    })
    expect(saves()).toEqual([audio('en')])
    replyWith('put', url, { choice: null })
    await act(async () => first.reject(new Error('network down')))
    expect(saves()).toEqual([audio('en'), { ...audio('tr'), ...OFF }])
  })

  it('shows an unsaved pick when the title is opened again', async () => {
    replyWithError('put', url)
    const first = mount()
    await waitFor(() => expect(first.result.current.ready).toBe(true))
    await act(async () => first.result.current.onPick(OFF))
    first.unmount()
    replyWith('get', url, { choice: audio('en') })
    const again = mount()
    await waitFor(() => expect(again.result.current.ready).toBe(true))
    expect(again.result.current.choice).toEqual({ ...audio('en'), ...OFF })
    again.unmount()
    // Another account on this browser does not get it.
    const stranger = mount(2)
    await waitFor(() => expect(stranger.result.current.ready).toBe(true))
    expect(stranger.result.current.choice).toEqual(audio('en'))
  })

  it('saves and reuses nothing when remembering is off, but keeps the pick for this episode', async () => {
    replyWith('get', PREFERENCES, preferences({ remember_tracks: false }))
    replyWith('get', url, { choice: audio('ja') })
    const { result, rerender } = mount()
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(result.current.choice).toEqual({})
    expect(result.current.defaults.audio).toEqual(['tr', 'en'])
    act(() => result.current.onPick(audio('en')))
    expect(result.current.choice).toEqual(audio('en'))
    rerender({ episode: '1:2' })
    expect(result.current.choice).toEqual({})
    expect(saves()).toEqual([])
  })

  it('is ready without preferences when loading fails, and loads again for the next episode', async () => {
    replyWithError('get', PREFERENCES)
    const { result, rerender } = mount()
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(result.current.defaults).toEqual(NO_PAIRS)
    replyWith('get', PREFERENCES, preferences())
    rerender({ episode: '1:2' })
    await waitFor(() => expect(result.current.defaults.audio).toEqual(['tr', 'en']))
  })
})
