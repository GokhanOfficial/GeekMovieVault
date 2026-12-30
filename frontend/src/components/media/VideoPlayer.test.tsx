import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import VideoPlayer, { HLS_CONFIG, sanitizeVttText } from './VideoPlayer'
import CardImage from './CardImage'
import { isArtworkPaused } from '../../lib/cancelImage'
import { registerLocale, resetI18n, setLanguage } from '../../i18n'
import tr from '../../i18n/locales/tr'
import type { TrackChoice } from '../../api/preferences'
import type { TrackSetup } from './player/trackSession'

interface FakeHlsInstance {
  config: Record<string, unknown> | undefined
  loadSource: ReturnType<typeof vi.fn>
  attachMedia: ReturnType<typeof vi.fn>
  destroy: ReturnType<typeof vi.fn>
  startLoad: ReturnType<typeof vi.fn>
  stopLoad: ReturnType<typeof vi.fn>
  recoverMediaError: ReturnType<typeof vi.fn>
  on: ReturnType<typeof vi.fn>
  audioTrack: number
  audioTracks: Array<{ id: number; name?: string; lang?: string }>
  currentLevel: number
  subtitleTrack: number
  subtitleDisplay: boolean
  subtitleTracks: Array<{ id: number; name?: string; lang?: string }>
  emit: (event: string, data?: unknown) => void
}

interface FakeArtInstance {
  option: Record<string, unknown>
  video: HTMLVideoElement
  hls?: unknown
  isDestroy: boolean
  currentTime: number
  duration: number
  volume: number
  subtitleOffset: number
  toggle: ReturnType<typeof vi.fn>
  destroy: ReturnType<typeof vi.fn>
  on: ReturnType<typeof vi.fn>
  once: ReturnType<typeof vi.fn>
  emit: (event: string, ...args: unknown[]) => void
  notice: { show: string }
  subtitle: {
    show: boolean
    switch: ReturnType<typeof vi.fn>
  }
  template: { $player: HTMLElement; $track?: { track: unknown } }
  controls: {
    items: Map<string, { click?: () => void; html?: string }>
    add: ReturnType<typeof vi.fn>
    remove: ReturnType<typeof vi.fn>
  }
  setting: {
    items: Map<string, Record<string, unknown>>
    find: ReturnType<typeof vi.fn>
    add: ReturnType<typeof vi.fn>
    update: ReturnType<typeof vi.fn>
    remove: ReturnType<typeof vi.fn>
  }
}

const mockState = vi.hoisted(() => ({
  hlsSupported: true,
  hlsInstance: null as FakeHlsInstance | null,
  artInstance: null as FakeArtInstance | null,
  artCtorCalls: 0,
}))

vi.mock('hls.js', () => {
  class FakeHls implements FakeHlsInstance {
    static Events = {
      ERROR: 'hlsError',
      MANIFEST_PARSED: 'hlsManifestParsed',
      AUDIO_TRACKS_UPDATED: 'hlsAudioTracksUpdated',
      AUDIO_TRACK_SWITCHED: 'hlsAudioTrackSwitched',
      SUBTITLE_TRACKS_UPDATED: 'hlsSubtitleTracksUpdated',
      FRAG_LOADED: 'hlsFragLoaded',
      INIT_PTS_FOUND: 'hlsInitPtsFound',
    }
    static ErrorTypes = {
      NETWORK_ERROR: 'networkError',
      MEDIA_ERROR: 'mediaError',
      OTHER_ERROR: 'otherError',
    }
    static isSupported = () => mockState.hlsSupported

    config: Record<string, unknown> | undefined
    loadSource = vi.fn()
    attachMedia = vi.fn()
    destroy = vi.fn()
    startLoad = vi.fn()
    stopLoad = vi.fn()
    recoverMediaError = vi.fn()
    audioTrack = 0
    audioTracks: Array<{ id: number; name?: string; lang?: string }> = []
    currentLevel = -1
    subtitleTrack = -1
    subtitleDisplay = false
    subtitleTracks: Array<{ id: number; name?: string; lang?: string }> = []
    private listeners = new Map<string, Array<(event: string, data: unknown) => void>>()

    on = vi.fn((event: string, handler: (event: string, data: unknown) => void) => {
      const list = this.listeners.get(event) ?? []
      list.push(handler)
      this.listeners.set(event, list)
    })

    emit(event: string, data?: unknown) {
      for (const fn of this.listeners.get(event) ?? []) {
        fn(event, data)
      }
    }

    constructor(config?: Record<string, unknown>) {
      this.config = { ...config }
      mockState.hlsInstance = this
    }
  }
  return { default: FakeHls }
})

vi.mock('artplayer', () => {
  class FakeArtplayer implements FakeArtInstance {
    static MOBILE_DBCLICK_PLAY = true
    static LOG_VERSION = true

    option: Record<string, unknown>
    video: HTMLVideoElement
    hls?: unknown
    isDestroy = false
    currentTime = 0
    duration = 1200
    volume = 0.5
    subtitleOffset = 0
    toggle = vi.fn()
    notice = { show: '' }
    template: FakeArtInstance['template']
    controls = {
      items: new Map<string, { click?: () => void; html?: string }>(),
      add: vi.fn((item: { name: string; click?: () => void; html?: string }) => {
        this.controls.items.set(item.name, item)
      }),
      remove: vi.fn((name: string) => {
        this.controls.items.delete(name)
      }),
    }
    subtitle = {
      show: false,
      switch: vi.fn().mockResolvedValue(''),
    }
    setting = {
      items: new Map<string, Record<string, unknown>>(),
      find: vi.fn((name: string) => this.setting.items.get(name)),
      add: vi.fn((item: Record<string, unknown> & { name: string }) => {
        this.setting.items.set(item.name, item)
      }),
      update: vi.fn((item: Record<string, unknown> & { name: string }) => {
        this.setting.items.set(item.name, item)
      }),
      remove: vi.fn((name: string) => {
        this.setting.items.delete(name)
      }),
    }

    private listeners = new Map<string, Array<(...args: unknown[]) => void>>()
    private onceListeners = new Map<string, Array<(...args: unknown[]) => void>>()

    on = vi.fn((event: string, fn: (...args: unknown[]) => void) => {
      const list = this.listeners.get(event) ?? []
      list.push(fn)
      this.listeners.set(event, list)
      return this
    })

    once = vi.fn((event: string, fn: (...args: unknown[]) => void) => {
      const list = this.onceListeners.get(event) ?? []
      list.push(fn)
      this.onceListeners.set(event, list)
      return this
    })

    emit = (event: string, ...args: unknown[]) => {
      for (const fn of this.listeners.get(event) ?? []) {
        fn(...args)
      }
      const onces = this.onceListeners.get(event) ?? []
      this.onceListeners.delete(event)
      for (const fn of onces) {
        fn(...args)
      }
    }

    destroy = vi.fn((removeHtml?: boolean) => {
      if (this.isDestroy) return
      this.isDestroy = true
      this.emit('destroy')
      if (removeHtml && this.video.parentElement) {
        this.video.parentElement.innerHTML = ''
      }
    })

    constructor(option: Record<string, unknown>) {
      mockState.artCtorCalls += 1
      this.option = option
      const container = option.container as HTMLElement
      const video = document.createElement('video')
      if (option.type !== 'm3u8' && typeof option.url === 'string') {
        video.setAttribute('src', option.url)
      }
      container.innerHTML = ''
      container.appendChild(video)
      this.template = { $player: container }
      this.video = video
      mockState.artInstance = this

      if (option.type === 'm3u8') {
        const customType = option.customType as
          | { m3u8?: (video: HTMLVideoElement, url: string, art: FakeArtplayer) => void }
          | undefined
        if (customType?.m3u8 && typeof option.url === 'string') {
          void customType.m3u8(video, option.url, this)
        }
      }
    }
  }
  return { default: FakeArtplayer }
})

const ORIGINAL_MEDIA_SOURCE = Object.getOwnPropertyDescriptor(window, 'MediaSource')

beforeEach(() => {
  Object.defineProperty(window, 'MediaSource', {
    value: class {
      static isTypeSupported() {
        return true
      }
    },
    configurable: true,
    writable: true,
  })
})

afterEach(() => {
  vi.restoreAllMocks()
  mockState.hlsSupported = true
  mockState.hlsInstance = null
  mockState.artInstance = null
  mockState.artCtorCalls = 0
  if (ORIGINAL_MEDIA_SOURCE) Object.defineProperty(window, 'MediaSource', ORIGINAL_MEDIA_SOURCE)
  else delete (window as { MediaSource?: unknown }).MediaSource
})

function mockSurfaceRect(surface: HTMLElement, width = 300, height = 200) {
  vi.spyOn(surface, 'getBoundingClientRect').mockReturnValue({
    left: 0,
    top: 0,
    right: width,
    bottom: height,
    width,
    height,
    x: 0,
    y: 0,
    toJSON: () => ({}),
  })
}

/** Opens the in-player panel the way a viewer does: through ArtPlayer's control. */
function openTracks() {
  act(() => mockState.artInstance!.controls.items.get('tracks')!.click!())
  return screen.getByRole('dialog', { name: 'Ses ve altyazı' })
}

function makeTouchEvent(type: 'touchstart' | 'touchmove' | 'touchend', clientX: number, clientY: number) {
  const touch = { clientX, clientY }
  const ev = new Event(type, { bubbles: true, cancelable: true }) as unknown as TouchEvent & {
    touches: unknown[]
    changedTouches: unknown[]
  }
  Object.defineProperty(ev, 'touches', { value: type === 'touchend' ? [] : [touch] })
  Object.defineProperty(ev, 'changedTouches', { value: [touch] })
  return ev
}

describe('VideoPlayer ArtPlayer + hls.js integration', () => {
  it('TestVideoPlayerMountsArtPlayerWithGestureDisabledAndTunedHlsConfig', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')

    const { container } = render(<VideoPlayer src="/api/stream/play?src=a&hls=1" format="hls" title="Dizi" />)

    await waitFor(() => {
      expect(mockState.artInstance).not.toBeNull()
      expect(mockState.hlsInstance).not.toBeNull()
    })

    // ArtPlayer built-in swipe gesture MUST be disabled.
    expect(mockState.artInstance?.option.gesture).toBe(false)
    expect(screen.getByLabelText('Dizi')).toBeInTheDocument()

    // Verify tuned low-buffer hls.js configuration.
    expect(mockState.hlsInstance?.config).toMatchObject(HLS_CONFIG)
    expect(mockState.hlsInstance?.loadSource).toHaveBeenCalledWith('/api/stream/play?src=a&hls=1')
    expect(mockState.hlsInstance?.attachMedia).toHaveBeenCalledWith(container.querySelector('video'))
  })

  it('TestVideoPlayerDoesNotImportHlsForMp4OrNativeHls', async () => {
    render(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Yedi" />)

    await waitFor(() => {
      expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true)
    })
    expect(mockState.hlsInstance).toBeNull()
    expect(mockState.artInstance?.video).toHaveAttribute('src', '/api/stream/play?src=a')
  })

  it('TestVideoPlayerUsesNativeHlsWhenBrowserSupportsIt', async () => {
    mockState.hlsSupported = false
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('probably')

    render(<VideoPlayer src="/api/stream/play?src=a" format="hls" title="Dizi" />)

    await waitFor(() => {
      expect(mockState.artInstance).not.toBeNull()
      expect(mockState.artInstance?.video).toHaveAttribute('src', '/api/stream/play?src=a')
    })
    expect(mockState.hlsInstance).toBeNull()
  })

  it('updates late metadata without resetting the playing HLS stream', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
    const { rerender } = render(<VideoPlayer src="/play" format="hls" title="Dizi" />)
    await waitFor(() => expect(mockState.hlsInstance).not.toBeNull())
    const art = mockState.artInstance!
    const hls = mockState.hlsInstance!
    rerender(<VideoPlayer src="/play" format="hls" title="Yeni" poster="/poster.jpg" />)
    expect(art.destroy).not.toHaveBeenCalled()
    expect(hls.destroy).not.toHaveBeenCalled()
    expect(art.video).toHaveAttribute('aria-label', 'Yeni')
    expect(art).toHaveProperty('poster', '/poster.jpg')
  })

  it('TestVideoPlayerDestroysArtPlayerAndHlsOnUnmount', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')

    const { unmount } = render(<VideoPlayer src="/api/stream/play?src=a" format="hls" title="Dizi" />)

    await waitFor(() => {
      expect(mockState.hlsInstance).not.toBeNull()
    })
    const art = mockState.artInstance!
    const hls = mockState.hlsInstance!

    unmount()

    expect(art.destroy).toHaveBeenCalled()
    expect(hls.destroy).toHaveBeenCalled()
  })
})

describe('VideoPlayer on-demand subtitles and DUAL multi-audio', () => {
  it('TestVideoPlayerLoadsExternalSubtitleOnlyWhenSelected', async () => {
    const subs = [
      { id: 's1', lang: 'tur', srclang: 'tr', label: 'Türkçe · AltyazıDB', source: 'SubPool', url: '/api/stream/subtitle?id=s1' },
      { id: 's2', lang: 'eng', srclang: 'en', label: 'İngilizce · SubSource', source: 'SubPool', url: '/api/stream/subtitle?id=s2' },
    ]

    const changed = vi.fn()
    render(<VideoPlayer src="/api/stream/play?src=a" format="hls" title="Yedi" subtitles={subs} onExternalSubtitle={changed} />)

    await waitFor(() => {
      expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true)
    })

    // ZERO external subtitle fetches on mount; subtitle starts disabled.
    expect(mockState.artInstance?.subtitle.switch).not.toHaveBeenCalled()
    expect(mockState.artInstance?.subtitle.show).toBe(false)

    const panel = openTracks()
    expect(within(panel).getByRole('button', { name: 'Kapalı' })).toHaveAttribute('aria-pressed', 'true')

    // Turkish is the default language group, and the row drops the language
    // its group already names.
    fireEvent.click(within(panel).getByRole('button', { name: 'AltyazıDB' }))

    expect(mockState.artInstance?.subtitle.switch).toHaveBeenCalledTimes(1)
    expect(mockState.artInstance?.subtitle.switch).toHaveBeenCalledWith('/api/stream/subtitle?id=s1', {
      name: 'Türkçe · AltyazıDB',
      type: 'vtt',
    })
    expect(mockState.artInstance?.subtitle.show).toBe(true)

    // The offset stepper appears only while an external subtitle is active.
    fireEvent.click(within(panel).getByRole('button', { name: 'Altyazıyı yarım saniye geciktir' }))
    expect(mockState.artInstance?.subtitleOffset).toBe(0.5)
    expect(changed).toHaveBeenLastCalledWith({ id: 's1', offset: 0.5 })

    // Switching back to Kapalı hides subtitles; controls stay inside TrackPanel (no external <select>).
    fireEvent.click(within(panel).getByRole('button', { name: 'Kapalı' }))
    expect(changed).toHaveBeenLastCalledWith(null)
    expect(mockState.artInstance?.subtitle.show).toBe(false)
    expect(within(panel).queryByRole('button', { name: 'Altyazıyı yarım saniye geciktir' })).toBeNull()
    expect(document.querySelector('select')).toBeNull()
  })

  it('TestVideoPlayerReadsCuesFromArtPlayersOwnTrack', async () => {
    // hls.js adds the stream's subtitle tracks before ArtPlayer's, so reading
    // textTracks[0] (ArtPlayer's default) drew nothing for addon subtitles.
    render(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Yedi" />)
    await waitFor(() => expect(mockState.artInstance).not.toBeNull())
    const art = mockState.artInstance!
    const own = { label: 'Artplayer' }
    art.template.$track = { track: own }
    expect((art.subtitle as unknown as { textTrack: unknown }).textTrack).toBe(own)
  })

  it('TestVideoPlayerReappliesTheOffsetToANewlyLoadedSubtitle', async () => {
    const subs = [
      { id: 's1', lang: 'tur', srclang: 'tr', label: 'Türkçe · A', source: 'x', url: '/a' },
      { id: 's2', lang: 'tur', srclang: 'tr', label: 'Türkçe · B', source: 'x', url: '/b' },
    ]
    render(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Yedi" subtitles={subs} />)
    await waitFor(() => expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true))
    const panel = openTracks()
    fireEvent.click(within(panel).getByRole('button', { name: 'A' }))
    fireEvent.click(within(panel).getByRole('button', { name: 'Altyazıyı yarım saniye öne al' }))
    const art = mockState.artInstance!
    art.subtitleOffset = 0
    act(() => art.emit('subtitleLoad'))
    expect(art.subtitleOffset).toBe(-0.5)
  })

  it('TestVideoPlayerOffersEpisodeControlsAndAnUpNextCardOnlyWhenThereIsANextEpisode', async () => {
    const onNext = vi.fn()
    const { rerender } = render(
      <VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Dizi" onNext={onNext} nextLabel="2. bölüm" />,
    )
    await waitFor(() => expect(mockState.artInstance?.controls.items.has('episode-next')).toBe(true))
    const art = mockState.artInstance!
    expect(art.controls.items.has('episode-next')).toBe(true)
    expect(art.controls.items.has('episode-previous')).toBe(false)

    act(() => art.emit('video:ended'))
    fireEvent.click(screen.getByRole('button', { name: 'Sonraki bölümü aç' }))
    expect(onNext).toHaveBeenCalledTimes(1)

    rerender(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Dizi" />)
    expect(screen.queryByRole('button', { name: 'Sonraki bölümü aç' })).toBeNull()
  })

  it('TestVideoPlayerSwitchesDualAudioTracksAndBuiltInHlsSubtitles', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')

    render(<VideoPlayer src="/api/stream/play?src=dual&hls=1" format="hls" title="Dual Film" />)

    await waitFor(() => {
      expect(mockState.hlsInstance).not.toBeNull()
    })

    act(() => {
      mockState.hlsInstance!.emit('hlsAudioTracksUpdated', {
        audioTracks: [
          { id: 0, name: 'Türkçe Dublaj', lang: 'tur' },
          { id: 1, name: 'Orijinal', lang: 'eng' },
        ],
      })
      mockState.hlsInstance!.emit('hlsSubtitleTracksUpdated', {
        subtitleTracks: [{ id: 0, name: 'Türkçe', lang: 'tur' }],
      })
      mockState.hlsInstance!.emit('hlsManifestParsed', {
        levels: [{ height: 720 }, { height: 1080 }],
      })
    })

    const panel = openTracks()
    fireEvent.click(within(panel).getByRole('button', { name: 'Orijinal (İngilizce)' }))
    expect(mockState.hlsInstance?.audioTrack).toBe(1)

    // Quality stays in ArtPlayer's own settings menu.
    const quality = mockState.artInstance!.setting.items.get('hls-quality') as {
      selector: Array<{ html: string; levelIndex: number }>
      onSelect: (item: { html: string; levelIndex: number }) => string
    }
    expect(quality.selector.map((item) => item.html)).toEqual(['Otomatik', '720p', '1080p'])
    act(() => void quality.onSelect(quality.selector[2]))
    expect(mockState.hlsInstance?.currentLevel).toBe(1)

    // Built-in HLS subtitle starts off and turns on only when chosen.
    expect(mockState.hlsInstance?.subtitleTrack).toBe(-1)
    const subtitles = within(panel).getByRole('region', { name: 'Altyazı' })
    // Turkish opens first, and the film's own track leads it.
    fireEvent.click(within(subtitles).getAllByRole('button', { name: 'Gömülü altyazı' })[0])
    expect(mockState.hlsInstance?.subtitleTrack).toBe(0)
    expect(mockState.hlsInstance?.subtitleDisplay).toBe(true)
  })
})

describe('VideoPlayer strict mobile touch gestures', () => {
  it('TestVideoPlayerHandlesExactDoubleTapZonesAndRightSideVolumeDragOnly', async () => {
    render(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Yedi" />)

    await waitFor(() => {
      expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true)
    })

    const art = mockState.artInstance!
    art.currentTime = 100
    art.duration = 600
    art.volume = 0.5

    const surface = screen.getByTestId('video-player-surface')
    mockSurfaceRect(surface, 300, 200)

    // 1. Left 33% double-tap (x = 40 < 100) -> -10s
    surface.dispatchEvent(makeTouchEvent('touchstart', 40, 100))
    surface.dispatchEvent(makeTouchEvent('touchend', 40, 100))
    surface.dispatchEvent(makeTouchEvent('touchstart', 40, 100))
    surface.dispatchEvent(makeTouchEvent('touchend', 40, 100))
    expect(art.currentTime).toBe(90)
    expect(art.notice.show).toBe('-10 sn')

    // 2. Right 33% double-tap (x = 260 > 200) -> +10s
    surface.dispatchEvent(makeTouchEvent('touchstart', 260, 100))
    surface.dispatchEvent(makeTouchEvent('touchend', 260, 100))
    surface.dispatchEvent(makeTouchEvent('touchstart', 260, 100))
    surface.dispatchEvent(makeTouchEvent('touchend', 260, 100))
    expect(art.currentTime).toBe(100)
    expect(art.notice.show).toBe('+10 sn')

    // 3. Center 34% double-tap (x = 150) -> toggle play/pause
    surface.dispatchEvent(makeTouchEvent('touchstart', 150, 100))
    surface.dispatchEvent(makeTouchEvent('touchend', 150, 100))
    surface.dispatchEvent(makeTouchEvent('touchstart', 150, 100))
    surface.dispatchEvent(makeTouchEvent('touchend', 150, 100))
    expect(art.toggle).toHaveBeenCalledTimes(1)

    // 4. Right-side vertical drag UP (x = 260 >= 195, dy = -60) -> volume increases
    surface.dispatchEvent(makeTouchEvent('touchstart', 260, 140))
    const moveUp = makeTouchEvent('touchmove', 260, 80)
    surface.dispatchEvent(moveUp)
    surface.dispatchEvent(makeTouchEvent('touchend', 260, 80))
    expect(moveUp.defaultPrevented).toBe(true)
    expect(art.volume).toBeGreaterThan(0.5)
    expect(art.notice.show).toMatch(/^Ses: %\d+$/)

    // 5. Horizontal swipe across center -> MUST DO NOTHING (no seek!)
    const timeBeforeHoriz = art.currentTime
    const volBeforeHoriz = art.volume
    surface.dispatchEvent(makeTouchEvent('touchstart', 120, 100))
    const moveHoriz = makeTouchEvent('touchmove', 240, 102)
    surface.dispatchEvent(moveHoriz)
    surface.dispatchEvent(makeTouchEvent('touchend', 240, 102))
    expect(moveHoriz.defaultPrevented).toBe(false)
    expect(art.currentTime).toBe(timeBeforeHoriz)
    expect(art.volume).toBe(volBeforeHoriz)

    // 6. Left-side vertical swipe -> MUST DO NOTHING (no brightness / no volume!)
    const volBeforeLeft = art.volume
    surface.dispatchEvent(makeTouchEvent('touchstart', 40, 150))
    const moveLeft = makeTouchEvent('touchmove', 40, 50)
    surface.dispatchEvent(moveLeft)
    surface.dispatchEvent(makeTouchEvent('touchend', 40, 50))
    expect(moveLeft.defaultPrevented).toBe(false)
    expect(art.volume).toBe(volBeforeLeft)
  })
})

describe('VideoPlayer recovery, resume & progress hooks', () => {
  it('TestVideoPlayerRecoversFromTransientFatalHlsErrorsBeforeFailing', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
    const onError = vi.fn()

    render(<VideoPlayer src="/api/stream/play?src=a" format="hls" title="Dizi" onError={onError} />)

    await waitFor(() => {
      expect(mockState.hlsInstance).not.toBeNull()
    })
    const hls = mockState.hlsInstance!

    // Non-fatal error ignored.
    act(() => hls.emit('hlsError', { fatal: false, type: 'networkError' }))
    expect(hls.startLoad).not.toHaveBeenCalled()
    expect(onError).not.toHaveBeenCalled()

    // First 3 fatal NETWORK_ERROR events trigger startLoad recovery.
    act(() => {
      hls.emit('hlsError', { fatal: true, type: 'networkError' })
      hls.emit('hlsError', { fatal: true, type: 'networkError' })
      hls.emit('hlsError', { fatal: true, type: 'networkError' })
    })
    expect(hls.startLoad).toHaveBeenCalledTimes(3)
    expect(screen.queryByRole('alert')).toBeNull()

    // First 2 fatal MEDIA_ERROR events trigger recoverMediaError.
    act(() => {
      hls.emit('hlsError', { fatal: true, type: 'mediaError' })
      hls.emit('hlsError', { fatal: true, type: 'mediaError' })
    })
    expect(hls.recoverMediaError).toHaveBeenCalledTimes(2)
    expect(screen.queryByRole('alert')).toBeNull()

    // Next fatal error surfaces Turkish alert banner.
    act(() => hls.emit('hlsError', { fatal: true, type: 'networkError' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Yayın oynatılamadı')
    expect(onError).toHaveBeenCalledTimes(1)
  })

  it('TestVideoPlayerRefreshesTheSignedPlaylistInPlaceWhenItExpires', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
    let resolvePrewarm: (() => void) | null = null
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(
      () =>
        new Promise<Response>((resolve) => {
          resolvePrewarm = () => resolve(new Response('#EXTM3U\n', { status: 200 }))
        }),
    )
    const onError = vi.fn()
    render(<VideoPlayer src="/api/stream/play?src=a&hls=1" format="hls" title="Film" onError={onError} />)
    await waitFor(() => expect(mockState.hlsInstance).not.toBeNull())
    const hls = mockState.hlsInstance!
    const video = mockState.artInstance!.video
    let currentTime = 1080
    Object.defineProperty(video, 'currentTime', {
      configurable: true,
      get: () => currentTime,
      set: (v: number) => {
        currentTime = v
      },
    })

    act(() => {
      hls.emit('hlsManifestParsed', { levels: [{ height: 720 }, { height: 1080 }] })
      hls.emit('hlsAudioTracksUpdated', { audioTracks: [{ id: 0, name: 'Türkçe' }, { id: 1, name: 'Orijinal' }] })
    })
    fireEvent.click(within(openTracks()).getByRole('button', { name: 'Orijinal' }))
    expect(hls.audioTrack).toBe(1)

    // A non-fatal 403 pre-warms /api/stream/play WITHOUT tearing down the current
    // MediaSource (loadSource is not called yet), so playback keeps its buffer on screen.
    act(() => hls.emit('hlsError', { fatal: false, type: 'networkError', response: { code: 403 } }))
    expect(hls.stopLoad).toHaveBeenCalledTimes(1)
    expect(fetchSpy).toHaveBeenCalledWith('/api/stream/play?src=a&hls=1', expect.objectContaining({ credentials: 'same-origin' }))
    expect(hls.loadSource).toHaveBeenCalledTimes(1)

    // A duplicate in-flight 403 while pre-warming is swallowed instead of failing.
    act(() => hls.emit('hlsError', { fatal: true, type: 'otherError', response: { code: 403 } }))
    expect(onError).not.toHaveBeenCalled()

    // While pre-warming ran, playback advanced from 1080s to 1086s from buffer.
    currentTime = 1086
    await act(async () => {
      resolvePrewarm?.()
    })

    await waitFor(() => expect(hls.loadSource).toHaveBeenCalledTimes(2))
    expect(hls.loadSource).toHaveBeenLastCalledWith('/api/stream/play?src=a&hls=1')
    // From the first segment: starting at 1086 would take the playlist's rounded
    // durations as the clock and shift external subtitles by their summed error.
    expect(hls.config?.startPosition).toBe(0)

    // The refreshed playlist keeps the viewer's audio and resumes at the latest playhead.
    hls.audioTrack = 0
    act(() => hls.emit('hlsManifestParsed', { levels: [{ height: 720 }, { height: 1080 }] }))
    expect(hls.audioTrack).toBe(1)
    expect(hls.startLoad).toHaveBeenLastCalledWith(0)
    currentTime = 0
    act(() => void video.dispatchEvent(new Event('loadedmetadata')))
    expect(currentTime).toBe(0)
    act(() => hls.emit('hlsInitPtsFound', {}))
    act(() => void video.dispatchEvent(new Event('loadedmetadata')))
    expect(currentTime).toBe(1086)
    expect(onError).not.toHaveBeenCalled()

    // A second 403 within a minute is not cured by another refresh: it is reported.
    act(() => hls.emit('hlsError', { fatal: true, type: 'otherError', response: { code: 403 } }))
    expect(hls.loadSource).toHaveBeenCalledTimes(2)
    expect(await screen.findByRole('alert')).toHaveTextContent('Yayın oynatılamadı')
  })

  it('TestVideoPlayerResetsRetriesOnFragmentLoadAndRefreshesOnPersistent502', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('#EXTM3U\n', { status: 200 }))
    const onError = vi.fn()
    render(<VideoPlayer src="/api/stream/play?src=a&hls=1" format="hls" title="Film" onError={onError} />)
    await waitFor(() => expect(mockState.hlsInstance).not.toBeNull())
    const hls = mockState.hlsInstance!

    // Two transient network errors followed by a successful fragment load reset the budget.
    act(() => {
      hls.emit('hlsError', { fatal: true, type: 'networkError' })
      hls.emit('hlsError', { fatal: true, type: 'networkError' })
      hls.emit('hlsFragLoaded')
    })
    expect(hls.startLoad).toHaveBeenCalledTimes(2)

    // Three more network errors are tolerated because the counter reset; the 4th (502)
    // triggers an in-place playlist refresh instead of immediately failing.
    act(() => {
      hls.emit('hlsError', { fatal: true, type: 'networkError', response: { code: 502 } })
      hls.emit('hlsError', { fatal: true, type: 'networkError', response: { code: 502 } })
      hls.emit('hlsError', { fatal: true, type: 'networkError', response: { code: 502 } })
      hls.emit('hlsError', { fatal: true, type: 'networkError', response: { code: 502 } })
    })
    expect(hls.startLoad).toHaveBeenCalledTimes(5)
    await waitFor(() => expect(hls.loadSource).toHaveBeenCalledTimes(2))
    expect(onError).not.toHaveBeenCalled()
  })

  it('TestVideoPlayerWaitsOutTheRateLimiterInsteadOfFailing', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
      const onError = vi.fn()
      render(<VideoPlayer src="/api/stream/play?src=a" format="hls" title="Film" onError={onError} />)
      await waitFor(() => expect(mockState.hlsInstance).not.toBeNull())
      const hls = mockState.hlsInstance!

      act(() => hls.emit('hlsError', { fatal: true, type: 'networkError', response: { code: 429 } }))
      expect(hls.startLoad).not.toHaveBeenCalled()
      await act(async () => {
        vi.advanceTimersByTime(1600)
      })
      expect(hls.startLoad).toHaveBeenCalledTimes(1)
      expect(onError).not.toHaveBeenCalled()
    } finally {
      vi.useRealTimers()
    }
  })

  it('TestVideoPlayerExplainsMissingMediaSource', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
    delete (window as { MediaSource?: unknown }).MediaSource
    const onError = vi.fn()

    render(<VideoPlayer src="/api/stream/play?src=a" format="hls" title="Dizi" onError={onError} />)

    expect(await screen.findByRole('alert')).toHaveTextContent('HLS oynatmayı desteklemiyor')
    expect(onError).toHaveBeenCalledTimes(1)
    expect(mockState.hlsInstance).toBeNull()
  })

  it('TestVideoPlayerResetsErrorWhenSourceChanges', async () => {
    const { rerender } = render(<VideoPlayer src="/api/stream/play?src=broken" format="mp4" title="Yedi" />)

    await waitFor(() => {
      expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true)
    })

    act(() => mockState.artInstance!.emit('video:error'))
    expect(await screen.findByRole('alert')).toHaveTextContent('Yayın oynatılamadı')

    rerender(<VideoPlayer src="/api/stream/play?src=working" format="mp4" title="Yedi" />)
    await waitFor(() => {
      expect(screen.queryByRole('alert')).toBeNull()
      expect(mockState.artInstance?.video).toHaveAttribute('src', '/api/stream/play?src=working')
    })
  })

  it('TestVideoPlayerShowsASkipButtonInsideTheActiveSegmentAndSeeksOnClick', async () => {
    const segments = [{ type: 'intro' as const, start: 10, end: 90, source: 'introdb' }]
    render(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Dizi" segments={segments} />)
    await waitFor(() => expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true))
    const art = mockState.artInstance!
    art.duration = 1200

    art.currentTime = 5
    act(() => art.emit('video:timeupdate'))
    expect(screen.queryByRole('button', { name: 'İntroyu atla' })).toBeNull()

    art.currentTime = 20
    act(() => art.emit('video:timeupdate'))
    fireEvent.click(screen.getByRole('button', { name: 'İntroyu atla' }))
    expect(art.currentTime).toBe(90)

    act(() => art.emit('video:seeked'))
    expect(screen.queryByRole('button', { name: 'İntroyu atla' })).toBeNull()
  })

  it('TestVideoPlayerSkipButtonOpensTheNextEpisodeAtTheEndCredits', async () => {
    const onNext = vi.fn()
    const segments = [{ type: 'outro' as const, start: 1100, end: 1195, source: 'aniskip' }]
    render(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Dizi" onNext={onNext} segments={segments} />)
    await waitFor(() => expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true))
    const art = mockState.artInstance!
    art.duration = 1200
    art.currentTime = 1110
    act(() => art.emit('video:timeupdate'))
    fireEvent.click(screen.getByRole('button', { name: 'Sonraki bölüm' }))
    expect(onNext).toHaveBeenCalledTimes(1)
  })

  it('TestVideoPlayerAutoSkipsASegmentOnlyOncePerSession', async () => {
    localStorage.setItem('gmv_skip_prefs', JSON.stringify({ autoSkipIntro: true }))
    const segments = [{ type: 'intro' as const, start: 10, end: 90, source: 'introdb' }]
    render(<VideoPlayer src="/api/stream/play?src=a" format="mp4" title="Dizi" segments={segments} />)
    await waitFor(() => expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true))
    const art = mockState.artInstance!
    art.duration = 1200

    art.currentTime = 12
    act(() => art.emit('video:timeupdate'))
    expect(art.currentTime).toBe(90)

    art.currentTime = 20
    act(() => art.emit('video:seeked'))
    expect(art.currentTime).toBe(20)
    expect(screen.getByRole('button', { name: 'İntroyu atla' })).toBeTruthy()
    localStorage.clear()
  })

  it('TestVideoPlayerResumesInitialTimeAndEmitsProgressAndEnded', async () => {
    const onProgress = vi.fn()
    const onEnded = vi.fn()

    render(
      <VideoPlayer
        src="/api/stream/play?src=a"
        format="mp4"
        title="Yedi"
        initialTime={245}
        onProgress={onProgress}
        onEnded={onEnded}
      />,
    )

    await waitFor(() => {
      expect(mockState.artInstance?.controls.items.has('tracks')).toBe(true)
    })
    const art = mockState.artInstance!
    art.duration = 1200

    act(() => art.emit('ready'))
    expect(art.currentTime).toBe(245)

    art.currentTime = 300
    act(() => art.emit('video:pause'))
    expect(onProgress).toHaveBeenCalledWith(300, 1200)

    art.currentTime = 1200
    act(() => art.emit('video:ended'))
    expect(onEnded).toHaveBeenCalledTimes(1)
  })

  it('TestVideoPlayerMapsHlsTrackIndicesAndSyncsThePanel', async () => {
    render(<VideoPlayer src="/api/stream/play?src=provider-a" format="hls" title="Vahşinin Kalbi" />)

    await waitFor(() => {
      expect(mockState.hlsInstance).not.toBeNull()
      expect(mockState.artInstance).not.toBeNull()
    })

    const hls = mockState.hlsInstance!
    // Simulate hls.js 1.7.3 shared incrementing id counter across AUDIO (0,1) and SUBTITLES (2,3,4).
    hls.audioTrack = -1
    hls.audioTracks = [
      { id: 0, name: 'Türkçe', lang: 'tr' },
      { id: 1, name: 'English', lang: 'en' },
    ]
    hls.subtitleTracks = [
      { id: 2, name: 'English', lang: 'en' },
      { id: 3, name: 'Sesotho', lang: 'st' },
      { id: 4, name: 'Türkçe', lang: 'tr' },
    ]

    act(() => {
      hls.emit('hlsManifestParsed', { levels: [{ height: 1080 }, { height: 480 }] })
      hls.emit('hlsAudioTracksUpdated', { audioTracks: hls.audioTracks })
      hls.emit('hlsSubtitleTracksUpdated', { subtitleTracks: hls.subtitleTracks })
    })

    const panel = openTracks()
    const audio = within(panel).getByRole('region', { name: 'Ses' })
    expect(within(audio).getByRole('button', { name: 'Türkçe' })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(within(audio).getByRole('button', { name: /English/ }))
    expect(hls.audioTrack).toBe(1)

    // 3rd subtitle track (Türkçe, raw media.id=4) must use 0-based array index 2.
    const subs = within(panel).getByRole('region', { name: 'Altyazı' })
    expect(within(subs).getByRole('button', { name: /^Türkçe/ })).toHaveAttribute('aria-pressed', 'true')
    fireEvent.click(within(subs).getByRole('button', { name: 'Gömülü altyazı' }))
    expect(hls.subtitleTrack).toBe(2)
    expect(hls.subtitleDisplay).toBe(true)
  })

  it('TestSanitizeVttTextStripsASSOverridesAndHtmlTags', () => {
    const raw =
      'WEBVTT\n\n00:01:02.000 --> 00:01:05.500\n{\\c&H55BEEF&\\fnComic Sans MS\\fs16}Önümde daha yıllarım var.\\N{\\k42}Ko{\\k47}no <font size="18"><i>test</i></font>'
    const clean = sanitizeVttText(raw)
    expect(clean).not.toContain('{\\')
    expect(clean).not.toContain('<font')
    expect(clean).toContain('00:01:02.000 --> 00:01:05.500')
    expect(clean).toContain('Önümde daha yıllarım var.\nKono test')
  })
})

describe('VideoPlayer language change', () => {
  afterEach(() => act(() => resetI18n()))

  const standIn = (node: unknown): unknown =>
    typeof node === 'string'
      ? `~${node}`
      : Object.fromEntries(Object.entries(node as object).map(([key, value]) => [key, standIn(value)]))

  it('rebuilds in the new language and keeps position, audio, subtitle and pause state', async () => {
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
    const subtitles = [{ id: 's1', lang: 'tur', srclang: 'tr', label: 'Türkçe · A', source: 'x', url: '/a' }]
    render(<VideoPlayer src="/play" format="hls" title="Film" subtitles={subtitles} />)
    await waitFor(() => expect(mockState.hlsInstance).not.toBeNull())
    const firstArt = mockState.artInstance!
    const firstHls = mockState.hlsInstance!
    expect(firstArt.option.lang).toBe('tr')
    const audioTracks = [
      { id: 0, name: 'A', lang: 'tr' },
      { id: 1, name: 'B', lang: 'en' },
    ]
    act(() => firstHls.emit('hlsManifestParsed', { levels: [], audioTracks }))
    let panel = openTracks()
    fireEvent.click(within(panel).getByRole('button', { name: /^B/ }))
    fireEvent.click(within(panel).getByRole('button', { name: 'A' , pressed: false }))
    firstArt.currentTime = 100
    Object.defineProperty(firstArt.video, 'paused', { value: true, configurable: true })

    registerLocale('en', async () => ({ default: standIn(tr) }))
    await act(async () => {
      await setLanguage('en')
    })
    await waitFor(() => expect(mockState.hlsInstance).not.toBe(firstHls))
    const art = mockState.artInstance!
    const hls = mockState.hlsInstance!
    expect(firstArt.destroy).toHaveBeenCalled()
    expect(art.option.lang).toBe('en')
    expect((art.option.i18n as Record<string, Record<string, string>>).en.Play).toBe('~Oynat')
    expect(art.option.autoplay).toBe(false)
    expect(hls.config?.startPosition).toBe(0)

    act(() => hls.emit('hlsManifestParsed', { levels: [], audioTracks }))
    await waitFor(() => expect(hls.audioTrack).toBe(1))
    expect(art.subtitle.switch).toHaveBeenCalledWith('/a', expect.anything())
    act(() => art.controls.items.get('tracks')!.click!())
    panel = screen.getByRole('dialog', { name: '~Ses ve altyazı' })
    expect(within(panel).getByRole('button', { name: /^B/ })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('VideoPlayer opening tracks', () => {
  afterEach(() => act(() => resetI18n()))

  const AUDIO = [
    { id: 0, name: 'English', lang: 'eng' },
    { id: 1, name: 'Turkish', lang: 'tur' },
  ]
  const SUBTITLES = [
    { id: 2, name: 'English', lang: 'eng' },
    { id: 3, name: 'Turkish', lang: 'tur' },
  ]
  const external = (id: string, release: string) => ({
    id, lang: 'tur', srclang: 'tr', release, label: `Türkçe · ${release}`, source: 'addon-1', url: `/${id}`,
  })
  const LIST = [external('disc', 'Some.Show.S01E02.1080p.BluRay-GRPB'), external('web', 'Some.Show.S01E02.10bit.WEBRip-GRPA')]
  const onPick = vi.fn()
  const setup = (patch: Partial<TrackSetup> = {}, choice: TrackChoice = {}): TrackSetup => ({
    ready: true,
    defaults: { audio: ['tr', 'en'], subtitle: ['tr', ''] },
    choice,
    playing: { name: '1080p', audioLang: '', season: 1, episode: 2 },
    onPick,
    ...patch,
  })

  beforeEach(() => {
    onPick.mockClear()
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('')
  })

  /** What hls.js does: the manifest, then both lists, and its own default only when none was set. */
  async function announce(audio = AUDIO, subtitles = SUBTITLES) {
    const hls = mockState.hlsInstance!
    await act(async () => {
      hls.audioTrack = -1
      hls.emit('hlsManifestParsed', { levels: [], audioTracks: audio, subtitleTracks: subtitles })
      hls.subtitleTracks = subtitles
      hls.emit('hlsSubtitleTracksUpdated', { subtitleTracks: subtitles })
      if (audio.length > 0) {
        hls.audioTracks = audio
        hls.emit('hlsAudioTracksUpdated', { audioTracks: audio })
        if (hls.audioTrack === -1) hls.audioTrack = 0
      }
      await new Promise((resolve) => window.setTimeout(resolve, 5))
    })
    return hls
  }
  const mounted = async () => {
    await waitFor(() => expect(mockState.hlsInstance).not.toBeNull())
    return mockState.artInstance!
  }
  const pressed = (region: string) =>
    within(within(screen.getByRole('dialog')).getByRole('region', { name: region }))
      .getAllByRole('button', { pressed: true })
      .map((button) => button.textContent)

  it('opens in the preferred audio, chosen before hls.js loads another, with subtitles off', async () => {
    render(<VideoPlayer src="/play" format="hls" title="T" tracks={setup()} subtitles={LIST} />)
    const art = await mounted()
    const hls = mockState.hlsInstance!
    let atEvent = -2
    const listen = hls.on as unknown as (event: string, run: () => void) => void
    listen('hlsAudioTracksUpdated', () => (atEvent = hls.audioTrack))
    await announce()
    expect(atEvent).toBe(1)
    expect(hls.audioTrack).toBe(1)
    expect(hls.subtitleTrack).toBe(-1)
    expect(art.subtitle.switch).not.toHaveBeenCalled()
    openTracks()
    expect(pressed('Ses')).toEqual(['Turkish (Türkçe)'])
    expect(pressed('Altyazı')).toContain('Kapalı')
    expect(onPick).not.toHaveBeenCalled()
  })

  it('opens in the second language with subtitles, shown as selected and without a notice', async () => {
    render(<VideoPlayer src="/play" format="hls" title="T" tracks={setup()} subtitles={LIST} subtitlesSettled={false} />)
    const art = await mounted()
    const hls = await announce([AUDIO[0]])
    expect(hls.subtitleTrack).toBe(1)
    expect(art.notice.show).toBe('')
    expect(art.subtitleOffset).toBe(0)
    openTracks()
    expect(pressed('Altyazı').some((text) => text?.startsWith('Gömülü'))).toBe(true)
    expect(onPick).not.toHaveBeenCalled()
  })

  it.each([true, false])('waits for the external list (arrives before the tracks: %s)', async (early) => {
    const choice: TrackChoice = {
      subtitle: { kind: 'external', lang: 'tr', name: '', release: 'Some.Show.S01E01.10bit.WEBRip-GRPA', source: '' },
    }
    const changed = vi.fn()
    const player = (settled: boolean) => (
      <VideoPlayer src="/play" format="hls" title="T" tracks={setup({}, choice)} subtitles={settled ? LIST : []} subtitlesSettled={settled} onExternalSubtitle={changed} />
    )
    const { rerender } = render(player(false))
    const art = await mounted()
    if (early) rerender(player(true))
    await announce()
    if (!early) {
      expect(art.subtitle.switch).not.toHaveBeenCalled()
      expect(mockState.hlsInstance!.subtitleTrack).toBe(-1)
      rerender(player(true))
    }
    expect(art.subtitle.switch).toHaveBeenCalledTimes(1)
    expect(art.subtitle.switch).toHaveBeenCalledWith('/web', expect.anything())
    expect(art.subtitle.show).toBe(true)
    expect(art.notice.show).toBe('')
    expect(changed).toHaveBeenLastCalledWith({ id: 'web', offset: 0 })
    const tracks = openTracks()
    fireEvent.click(within(tracks).getAllByRole('button', { name: /Gömülü altyazı/ })[0])
    expect(changed).toHaveBeenLastCalledWith(null)
  })

  it('keeps a pick made before the list and the preferences arrive', async () => {
    const player = (settled: boolean) => (
      <VideoPlayer src="/play" format="hls" title="T" tracks={setup({ ready: settled })} subtitles={settled ? LIST : []} subtitlesSettled={settled} />
    )
    const { rerender } = render(player(false))
    const art = await mounted()
    const hls = await announce()
    const panel = openTracks()
    fireEvent.click(within(panel).getByRole('button', { name: /^English \(/ }))
    fireEvent.click(within(panel).getByRole('button', { name: 'Kapalı' }))
    rerender(player(true))
    expect(hls.audioTrack).toBe(0)
    expect(hls.subtitleTrack).toBe(-1)
    expect(art.subtitle.switch).not.toHaveBeenCalled()
    expect(onPick.mock.calls).toEqual([
      [{ audio: { lang: 'en', name: 'English' } }],
      [{ subtitle: expect.objectContaining({ kind: 'off' }) }],
    ])
  })

  it('starts as the stream does without preferences or without a setup', async () => {
    const none = { audio: ['', ''], subtitle: ['', ''] } as TrackSetup['defaults']
    for (const tracks of [undefined, setup({ defaults: none })]) {
      const { unmount } = render(<VideoPlayer src="/play" format="hls" title="T" tracks={tracks} subtitles={LIST} />)
      const art = await mounted()
      const hls = await announce()
      expect(hls.audioTrack).toBe(0)
      expect(hls.subtitleTrack).toBe(-1)
      expect(art.subtitle.switch).not.toHaveBeenCalled()
      unmount()
      mockState.hlsInstance = null
    }
  })

  it('puts automatic and picked tracks back after a language change, saving nothing', async () => {
    const choice: TrackChoice = { audio: { lang: 'en', name: 'English' } }
    render(<VideoPlayer src="/play" format="hls" title="T" tracks={setup({}, choice)} subtitles={LIST} />)
    await mounted()
    const first = await announce()
    expect([first.audioTrack, first.subtitleTrack]).toEqual([0, 1])
    fireEvent.click(within(openTracks()).getByRole('button', { name: /^Turkish \(/ }))
    expect([first.audioTrack, first.subtitleTrack]).toEqual([1, 1])
    onPick.mockClear()

    registerLocale('en', async () => ({ default: tr }))
    await act(async () => {
      await setLanguage('en')
    })
    await waitFor(() => expect(mockState.hlsInstance).not.toBe(first))
    const second = await announce()
    expect([second.audioTrack, second.subtitleTrack]).toEqual([1, 1])
    expect(onPick).not.toHaveBeenCalled()
  })

  it('chooses again for another source, with other track numbers', async () => {
    const choice: TrackChoice = { audio: { lang: 'en', name: 'English' } }
    const player = (src: string) => <VideoPlayer src={src} format="hls" title="T" tracks={setup({}, choice)} subtitles={LIST} />
    const { rerender } = render(player('/one'))
    await mounted()
    const first = await announce()
    rerender(player('/two'))
    await waitFor(() => expect(mockState.hlsInstance).not.toBe(first))
    const second = await announce([...AUDIO].reverse(), [...SUBTITLES].reverse())
    expect([second.audioTrack, second.subtitleTrack]).toEqual([1, 0])
  })

  it('resumes at the saved position with its notice while tracks are chosen', async () => {
    render(<VideoPlayer src="/play" format="hls" title="T" tracks={setup()} subtitles={LIST} initialTime={300} />)
    const art = await mounted()
    // The clock is set by the first segment; the seek follows once it is known.
    expect(mockState.hlsInstance!.config?.startPosition).toBe(0)
    expect(art.currentTime).not.toBe(300)
    act(() => art.emit('video:loadedmetadata'))
    const notice = art.notice.show
    expect(notice).not.toBe('')
    await announce([AUDIO[0]])
    expect(art.currentTime).toBe(300)
    expect(art.notice.show).toBe(notice)
  })

  it('applies an external default to a plain file', async () => {
    render(<VideoPlayer src="/file" format="mp4" title="T" tracks={setup()} subtitles={LIST} />)
    await waitFor(() => expect(mockState.artInstance).not.toBeNull())
    const art = mockState.artInstance!
    act(() => art.emit('video:loadedmetadata'))
    await waitFor(() => expect(art.subtitle.switch).toHaveBeenCalledTimes(1))
  })

  it('uses the tracks a native HLS browser exposes, and a late one does not switch them off', async () => {
    delete (window as { MediaSource?: unknown }).MediaSource
    vi.spyOn(HTMLVideoElement.prototype, 'canPlayType').mockReturnValue('maybe')
    render(<VideoPlayer src="/play" format="hls" title="T" tracks={setup()} />)
    await waitFor(() => expect(mockState.artInstance).not.toBeNull())
    const { video } = mockState.artInstance!
    const audioTracks = [
      { label: 'English', language: 'en', enabled: true },
      { label: 'Deutsch', language: 'de', enabled: false },
    ]
    const textTracks = [
      { kind: 'subtitles', label: 'English', language: 'en', mode: 'disabled' },
      { kind: 'subtitles', label: 'Türkçe', language: 'tr', mode: 'disabled' },
    ]
    Object.defineProperty(video, 'audioTracks', { value: audioTracks })
    Object.defineProperty(video, 'textTracks', { value: textTracks })
    Object.defineProperty(video, 'readyState', { value: 1 })
    act(() => void video.dispatchEvent(new Event('loadedmetadata')))
    await waitFor(() => expect(textTracks[1].mode).toBe('showing'))
    expect(audioTracks.map((entry) => entry.enabled)).toEqual([true, false])
    act(() => void video.dispatchEvent(new Event('loadedmetadata')))
    expect(textTracks.map((entry) => entry.mode)).toEqual(['disabled', 'showing'])
  })

  it('re-acquires playback and HLS recovery artwork holds after an earlier hold times out', async () => {
    vi.useFakeTimers()
    vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(false)
    const artwork = render(<CardImage src="https://images.example.com/poster.jpg" alt="" />)
    const img = artwork.container.querySelector('img')!

    const player = render(<VideoPlayer src="/play" format="hls" title="T" />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0)
    })
    const art = mockState.artInstance!
    const hls = mockState.hlsInstance!
    expect(art).not.toBeNull()
    expect(hls).not.toBeNull()

    // Initial 20s startup hold pauses artwork, then expires on timeout.
    expect(isArtworkPaused()).toBe(true)
    expect(img).not.toHaveAttribute('src')
    act(() => {
      vi.advanceTimersByTime(20_000)
    })
    expect(isArtworkPaused()).toBe(false)
    expect(img).toHaveAttribute('src', 'https://images.example.com/poster.jpg')

    // After the startup hold timed out, buffering (video:waiting) must pause artwork again.
    act(() => {
      art.emit('video:waiting')
    })
    expect(isArtworkPaused()).toBe(true)
    expect(img).not.toHaveAttribute('src')

    // Let the buffering hold time out, then verify seeking also pauses artwork again.
    act(() => {
      vi.advanceTimersByTime(10_000)
    })
    expect(isArtworkPaused()).toBe(false)
    act(() => {
      art.emit('video:seeking')
    })
    expect(isArtworkPaused()).toBe(true)
    act(() => {
      art.emit('video:playing')
    })
    expect(isArtworkPaused()).toBe(false)

    // First HLS fatal network error pauses artwork; let the 10s recovery hold expire.
    act(() => {
      hls.emit('hlsError', { fatal: true, type: 'networkError' })
    })
    expect(isArtworkPaused()).toBe(true)
    act(() => {
      vi.advanceTimersByTime(10_000)
    })
    expect(isArtworkPaused()).toBe(false)

    // Second HLS fatal network error after expiry must pause artwork again.
    act(() => {
      hls.emit('hlsError', { fatal: true, type: 'networkError' })
    })
    expect(isArtworkPaused()).toBe(true)

    player.unmount()
    artwork.unmount()
    vi.useRealTimers()
  })
})
