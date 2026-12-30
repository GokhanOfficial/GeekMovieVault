import { describe, expect, it, vi } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import SourcesPanel from './SourcesPanel'
import type { SourceStreamState } from '../../hooks/useSourceStream'
import { makeSource } from '../../test/factories'

/**
 * The panel's states, moved here from `SourcePicker.test.tsx`.
 *
 * The dialog those tests were written against no longer exists: an episode row
 * already knows which episode it is, so there is no "pick a source" step left to
 * put in a modal, and a modal cannot show rows arriving one at a time. The STATES
 * are what mattered, and five of the test names below are unchanged on purpose —
 * they are the only place "partial with results" and "failure versus empty" are
 * written down, and a panel that drops them is a regression the hook's own tests
 * would not notice.
 *
 * The panel is driven by the hook's state directly rather than through a stream,
 * so each state can be asserted without a fixture that produces it.
 */

function panelState(overrides: Partial<SourceStreamState> = {}): SourceStreamState {
  return {
    status: 'done',
    providers: [],
    sources: [],
    missing: [],
    partial: false,
    cached: false,
    error: '',
    ...overrides,
  }
}

function renderPanel(overrides: Partial<SourceStreamState> = {}, extra: Partial<React.ComponentProps<typeof SourcesPanel>> = {}) {
  const props = {
    subtitle: '',
    signedIn: true,
    state: panelState(overrides),
    target: { mediaId: 'tmdb:movie:603', type: 'movie' as const },
    onSelect: vi.fn(),
    onRetry: vi.fn(),
    ...extra,
  } satisfies React.ComponentProps<typeof SourcesPanel>
  return { ...render(<SourcesPanel {...props} />), props }
}

describe('SourcesPanel states', () => {
  it('TestSourcePickerExplainsAWaitThatTakesSeconds', () => {
    // Not decoration: this fan-out legitimately takes up to two minutes, and an
    // unexplained spinner that long reads as a hang.
    renderPanel({ status: 'waiting' })

    expect(screen.getByText(/Kaynaklar aranıyor\. Bu işlem birkaç saniye sürebilir\./)).toBeInTheDocument()
  })

  it('TestSourcesPanelShowsThePoolsProgressWhileItDrains', () => {
    // The count is the difference between "something is happening" and "this
    // page is stuck": two of three providers have answered, and the viewer can
    // see the pool shrinking.
    renderPanel({
      status: 'streaming',
      providers: [
        { key: 'a', display: 'A', state: 'ready' },
        { key: 'b', display: 'B', state: 'fetching' },
        { key: 'c', display: 'C', state: 'waiting' },
      ],
    })

    expect(screen.getByText(/1\/3 sağlayıcı yanıtladı/)).toBeInTheDocument()
  })

  it('TestSourcesPanelListsOneRowPerSource', () => {
    const hls = makeSource({ id: 'provider-a:1080p:aaa', provider: 'provider-a', quality: '1080p' })
    const mp4 = makeSource({ id: 'provider-b:720p:bbb', provider: 'provider-b', display: 'provider-b', quality: '720p', format: 'mp4' })
    const { props } = renderPanel({ sources: [hls, mp4] })

    const rows = screen.getAllByRole('button', { name: /kaynağını oynat/ })
    expect(rows).toHaveLength(2)
    // The format is shown because it decides what the player does with the
    // bytes, and a user who wants to open the link elsewhere needs to know.
    expect(rows[0]).toHaveTextContent('HLS')
    expect(rows[1]).toHaveTextContent('MP4')
    expect(props.onSelect).not.toHaveBeenCalled()
  })

  it('TestSourcesPanelReportsTheChosenSource', async () => {
    const source = makeSource()
    const { props } = renderPanel({ sources: [source] })

    await userEvent.click(screen.getByRole('button', { name: /kaynağını oynat/ }))

    // The whole object, not just its id: the caller needs `format` to build the
    // player and the id to build the URL.
    expect(props.onSelect).toHaveBeenCalledWith(source)
  })

  it('TestSourcesPanelMarksTheRowThatIsPlaying', () => {
    const source = makeSource()
    renderPanel({ sources: [source] }, { activeSourceId: source.id })

    // The marker is the only way to tell which of several identical labels is
    // the stream currently playing.
    const row = screen.getByRole('button', { name: /kaynağını oynat/ })
    expect(row).toHaveAttribute('aria-current', 'true')
    expect(row).toHaveTextContent('Oynatılıyor')
  })

  it('TestSourcePickerSaysSoWhenNothingWasFoundAndOffersARetry', async () => {
    const onRetry = vi.fn()
    renderPanel({ sources: [] }, { onRetry })

    expect(screen.getByText('Bu yapım için kaynak bulunamadı.')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(onRetry).toHaveBeenCalledTimes(1)
  })

  it('TestSourcePickerNamesTheProvidersThatDidNotAnswer', () => {
    renderPanel({ sources: [], partial: true, missing: ['provider-a'] })

    expect(screen.getByText(/Sağlayıcılar zamanında yanıt vermedi \(provider-a\)/)).toBeInTheDocument()
  })

  it('TestSourcePickerReportsAPartialAnswerEvenWhenItHasResults', async () => {
    // A usable list with `partial: true` is not a failure, but it is not the whole
    // picture either: a viewer who wanted 1080p and sees only 720p cannot know that
    // the provider who usually has it simply missed the budget, and so cannot know
    // that retrying would help. The line is quiet and the list stays interactive.
    const onRetry = vi.fn()
    renderPanel(
      {
        sources: [makeSource({ id: 'p:720p:aaa', quality: '720p' })],
        partial: true,
        missing: ['provider-a', 'provider-b'],
      },
      { onRetry },
    )

    expect(screen.getByText(/provider-a, provider-b/)).toBeInTheDocument()
    expect(screen.getByText(/720p/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Tekrar dene' }))
    expect(onRetry).toHaveBeenCalledTimes(1)
  })

  it('TestSourcesPanelStaysSilentForACompleteAnswer', () => {
    // The inverse, which is what keeps the notice meaningful: a complete answer
    // must not carry a provider footnote, and must not offer a pointless retry.
    renderPanel({ sources: [makeSource()], partial: false, missing: [] })

    expect(screen.queryByText(/zamanında yanıt vermedi/)).toBeNull()
    expect(screen.queryByRole('button', { name: 'Tekrar dene' })).toBeNull()
  })

  it('TestSourcePickerReportsAFailureAsAnErrorNotAsAnEmptyList', () => {
    // A 5xx is not "no sources": different words, and retry is the only action.
    renderPanel({ status: 'error', error: 'Kaynaklar alınamadı. Birkaç dakika sonra tekrar dene.' })

    expect(screen.getByRole('alert')).toHaveTextContent('Kaynaklar alınamadı')
    expect(screen.queryByText('Bu yapım için kaynak bulunamadı.')).toBeNull()
    expect(screen.getByRole('button', { name: 'Tekrar dene' })).toBeInTheDocument()
  })

  it('TestSourcePickerOffersNoRetryWhileALoadIsRunning', () => {
    // A retry above a spinner is a second identical request racing the first.
    renderPanel({ status: 'waiting' })

    expect(screen.queryByRole('button', { name: 'Tekrar dene' })).toBeNull()
  })

  it('TestSourcesPanelAsksForSignInRatherThanShowingAnEmptyList', () => {
    // An anonymous viewer has not asked the server anything. Answering "no
    // sources" would be a claim this page cannot make.
    renderPanel({ status: 'idle' }, { signedIn: false })

    expect(screen.getByText('Kaynaklar için giriş yap.')).toBeInTheDocument()
    expect(screen.queryByText('Bu yapım için kaynak bulunamadı.')).toBeNull()
  })

  it('TestSourcesPanelAsksASignedInViewerForAnEpisode', () => {
    // Idle means two different things. Telling a signed-in viewer to sign in is a
    // dead end: nothing they do will change the panel.
    renderPanel({ status: 'idle' }, { signedIn: true })

    expect(screen.getByText('Kaynakları listelemek için bir bölüm seç.')).toBeInTheDocument()
    expect(screen.queryByText('Kaynaklar için giriş yap.')).toBeNull()
  })

  it('TestSourcesPanelNamesTheEpisodeItIsListing', () => {
    // A season with several episodes listed leaves the viewer guessing which one
    // the rows belong to; the caller passes the description.
    renderPanel({ sources: [makeSource()] }, { subtitle: 'Sezon 2, Bölüm 5' })

    expect(screen.getByText('Sezon 2, Bölüm 5')).toBeInTheDocument()
  })

  it('TestSourcesPanelNamesEachUnansweredProvider', () => {
    // The pool is visible as it drains: a viewer can see WHO is still being
    // asked, which is what makes a two-minute budget tolerable.
    renderPanel({
      status: 'streaming',
      providers: [
        { key: 'a', display: 'A', state: 'ready' },
        { key: 'b', display: 'B', state: 'waiting' },
      ],
    })

    expect(screen.getByText('B')).toBeInTheDocument()
    expect(screen.queryByText('A')).toBeNull()
    expect(screen.getAllByText('Aranıyor')).toHaveLength(1)
  })

  it('TestSourcesPanelHasNoAxeViolations', async () => {
    const { axe } = await import('../../test/axe')
    const { container } = renderPanel({ sources: [makeSource()] })

    expect(await axe(container)).toHaveNoViolations()
  })
})

/**
 * The row's two links.
 *
 * Asserted on the rendered `href`, not on a call to `playUrl`: a mocked helper
 * would pass while the component passed the wrong argument shape — which is
 * exactly the bug this phase was warned about (`download` is a field of the
 * target, not a third argument).
 */
/** Downloads and the direct link are folded behind the row's own disclosure. */
async function openRowActions() {
  await userEvent.click(screen.getByRole('button', { name: /indir ve bağlantı/ }))
}

describe('SourcesPanel row actions', () => {
  const SOURCE = makeSource({ id: 'provider-a:1080p:5b5d37e41cb3132d' })

  it('cancels the pending download on episode change and ignores a late ticket', async () => {
    let respond!: (response: Response) => void
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockReturnValue(new Promise((resolve) => { respond = resolve }))
    const save = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined)
    try {
      const { rerender, props } = renderPanel(
        { sources: [SOURCE] },
        { target: { mediaId: 'tmdb:serie:12', type: 'serie', season: 1, episode: 2 } },
      )
      await openRowActions()
      await userEvent.dblClick(screen.getByRole('link', { name: /MP4 olarak indir/ }))
      expect(fetchMock).toHaveBeenCalledOnce()
      const [input, init] = fetchMock.mock.calls[0]
      const url = new URL(String(input), location.origin)
      expect(url.pathname).toBe('/api/stream/download')
      expect(url.searchParams.get('format')).toBe('mp4')
      expect(url.searchParams.get('prepare')).toBe('1')
      expect(url.searchParams.has('subtitle')).toBe(false)
      expect(screen.getByRole('status')).toHaveTextContent(/hazırlanıyor/)
      rerender(<SourcesPanel {...props} target={{ ...props.target, episode: 3 }} />)
      expect(init?.signal?.aborted).toBe(true)
      await act(async () => respond(Response.json({ ticket: 'late' })))
      expect(save).not.toHaveBeenCalled()
      expect(screen.queryByRole('status')).toBeNull()
    } finally {
      fetchMock.mockRestore()
      save.mockRestore()
    }
  })

  it.each([
    () => Response.json({ code: 'download_start_failed' }, { status: 502 }),
    () => Response.json({ ticket: '' }),
    () => new Response('error', { status: 502 }),
    () => new Response('media', { headers: { 'Content-Type': 'video/mp4' } }),
  ])('shows failed or invalid preparation responses instead of saving them (%#)', async (response) => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(response())
    const save = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined)
    try {
      renderPanel({ sources: [SOURCE] })
      await openRowActions()
      await userEvent.click(screen.getByRole('link', { name: /MP4 olarak indir/ }))
      expect(await screen.findByRole('alert')).toHaveTextContent(/İndirme başlatılamadı/)
      expect(save).not.toHaveBeenCalled()
    } finally {
      fetchMock.mockRestore()
      save.mockRestore()
    }
  })

  it('TestSourcesPanelDownloadLinkUsesRemuxDownloadEndpointForMkvAndMp4', async () => {
    renderPanel({ sources: [SOURCE] })

    await openRowActions()
    const mkv = screen.getByRole('link', { name: /kaynağını indir \(MKV\)/ })
    const mkvHref = mkv.getAttribute('href') ?? ''
    expect(mkvHref).toContain('/api/stream/download?')
    expect(mkvHref).toContain('format=mkv')
    expect(mkvHref).toContain(encodeURIComponent(SOURCE.id))
    expect(mkvHref).toContain('tmdb%3Amovie%3A603')

    const mp4 = screen.getByRole('link', { name: /MP4 olarak indir/ })
    const mp4Href = mp4.getAttribute('href') ?? ''
    expect(mp4Href).toContain('/api/stream/download?')
    expect(mp4Href).toContain('format=mp4')
    expect(mp4Href).toContain(encodeURIComponent(SOURCE.id))
  })

  it('TestSourcesPanelPlayBodyDoesNotAskForADownload', async () => {
    renderPanel({ sources: [SOURCE] })

    const play = screen.getByRole('button', { name: /kaynağını oynat/ })
    expect(play.closest('a')).toBeNull()
    await openRowActions()
    const hrefs = screen.getAllByRole('link').map((el) => el.getAttribute('href') ?? '')
    expect(hrefs.every((h) => h.includes('/api/stream/download?'))).toBe(true)
    expect(hrefs).toHaveLength(2)
  })

  it('TestSourcesPanelCarriesTheEpisodeCoordinatesIntoTheDownloadLink', async () => {
    renderPanel(
      { sources: [SOURCE] },
      { target: { mediaId: 'tmdb:serie:1396', type: 'serie' as const, season: 2, episode: 5 } },
    )

    await openRowActions()
    const download = screen.getByRole('link', { name: /kaynağını indir \(MKV\)/ })
    const href = download.getAttribute('href') ?? ''
    expect(href).toContain('/api/stream/download?')
    expect(href).toContain('season=2')
    expect(href).toContain('episode=5')
    expect(href).toContain('tmdb%3Aserie%3A1396')
    expect(href).toContain('format=mkv')
  })

  it('TestSourcesPanelRendersCollapseButtonWhenEmbedded', async () => {
    const onCollapse = vi.fn()
    renderPanel({ sources: [SOURCE] }, { onCollapse })

    await userEvent.click(screen.getByRole('button', { name: /Kaynakları gizle/ }))
    expect(onCollapse).toHaveBeenCalledTimes(1)
  })

  it('TestSourcesPanelCopyButtonWritesTheDirectURLToTheClipboard', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ url: 'https://cdn.example/play.m3u8?md5=X' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    renderPanel({ sources: [SOURCE] })

    await openRowActions()
    await userEvent.click(screen.getByRole('button', { name: /doğrudan bağlantısını kopyala/ }))

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const requested = String(fetchMock.mock.calls[0][0])
    // The JSON mode, because a manual redirect gives an opaque response with no
    // readable Location, and following it would start the download.
    expect(requested).toContain('/api/stream/direct?')
    expect(requested).toContain('as=json')
    expect(writeText).toHaveBeenCalledWith('https://cdn.example/play.m3u8?md5=X')
    expect(await screen.findByText('Kopyalandı')).toBeInTheDocument()

    vi.unstubAllGlobals()
    fetchMock.mockRestore()
  })

  it('TestSourcesPanelCopyButtonWritesNothingWhenTheRequestFails', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ error: 'Bu kaynak artık güncel değil, kaynak listesini yenileyin' }), {
        status: 409,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    renderPanel({ sources: [SOURCE] })

    await openRowActions()
    await userEvent.click(screen.getByRole('button', { name: /doğrudan bağlantısını kopyala/ }))

    expect(writeText).not.toHaveBeenCalled()
    // The server's sentence, not a generic one: 409 source_stale tells the viewer to
    // refresh the list, which is a different action from "try again later".
    expect(await screen.findByText(/Kopyalanamadı: Bu kaynak artık güncel değil/)).toBeInTheDocument()

    vi.unstubAllGlobals()
    fetchMock.mockRestore()
  })

  it('TestSourcesPanelCopyButtonWritesNoUrlWhenTheServerReturnsNone', async () => {
    // A 200 with no `url` is a server bug. Writing `undefined` to the clipboard
    // would hand the viewer a broken link that looks like a success.
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } }),
    )
    renderPanel({ sources: [SOURCE] })

    await openRowActions()
    await userEvent.click(screen.getByRole('button', { name: /doğrudan bağlantısını kopyala/ }))

    expect(writeText).not.toHaveBeenCalled()
    expect(await screen.findByText(/Kopyalanamadı: Sunucu bağlantı döndürmedi/)).toBeInTheDocument()

    vi.unstubAllGlobals()
    fetchMock.mockRestore()
  })

  it('TestSourcesPanelKeepsRowActionsFoldedUntilAsked', async () => {
    renderPanel({ sources: [SOURCE] })

    const more = screen.getByRole('button', { name: /indir ve bağlantı/ })
    expect(more).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('link')).toBeNull()

    await userEvent.click(more)
    expect(more).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getAllByRole('link')).toHaveLength(2)
  })

  it('TestSourcesPanelWarnsOnceThatACopiedLinkIsHeaderless', () => {
    // Only when a candidate actually needs headers: a warning that is false is
    // worse than none, and one printed on every row is noise nobody reads.
    renderPanel({
      sources: [
        makeSource({ id: 'provider-a:1080p:aaaa', headers: true }),
        makeSource({ id: 'provider-a:720p:bbbb', headers: true, quality: '720p' }),
      ],
    })

    expect(screen.getAllByText(/bağlantı, sağlayıcıya özel oturum bilgilerini taşımaz/)).toHaveLength(1)
  })

  it('TestSourcesPanelStaysSilentAboutHeadersWhenTheCandidateNeedsNone', () => {
    renderPanel({ sources: [makeSource({ headers: false })] })

    expect(screen.queryByText(/sağlayıcıya özel oturum bilgilerini taşımaz/)).toBeNull()
  })
})

describe('SourcesPanel filters', () => {
  const list = [
    makeSource({ id: 'a', provider: 'a', display: 'Bir', quality: '720p', lang: 'TR Dublaj' }),
    makeSource({ id: 'b', provider: 'b', display: 'İki', quality: '1080p', lang: 'TR Altyazı' }),
    makeSource({ id: 'c', provider: 'c', display: 'Üç', quality: '4K', lang: 'Orijinal' }),
    makeSource({ id: 'd', provider: 'd', display: 'Dört', quality: '1080p', lang: 'TR Dublaj / Altyazı' }),
    makeSource({ id: 'e', provider: 'e', display: 'Beş', quality: '480p', lang: 'TR Dublaj' }),
  ]
  const order = () =>
    screen.getAllByRole('button', { name: /kaynağını oynat/ }).map((row) => row.getAttribute('aria-label')?.split(' ')[0])

  it('TestSourcesPanelFiltersWithoutReorderingArrivals', async () => {
    renderPanel({ sources: list })
    expect(order()).toEqual(['Bir', 'İki', 'Üç', 'Dört', 'Beş'])

    await userEvent.click(screen.getByRole('button', { name: 'Dublaj' }))
    expect(order()).toEqual(['Bir', 'Dört', 'Beş'])

    await userEvent.click(screen.getByRole('button', { name: '1080p' }))
    expect(order()).toEqual(['Dört'])
  })

  it('TestSourcesPanelCanClearAFilterThatHidesEverything', async () => {
    renderPanel({ sources: list })
    await userEvent.click(screen.getByRole('button', { name: 'Altyazı' }))
    await userEvent.click(screen.getByRole('button', { name: '4K' }))

    expect(screen.getByText('Bu filtreyle eşleşen kaynak yok.')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Filtreyi temizle' }))
    expect(order()).toHaveLength(5)
  })

  it('TestSourcesPanelOffersNoFilterForAShortList', () => {
    renderPanel({ sources: list.slice(0, 3) })
    expect(screen.queryByRole('group', { name: 'Kaynakları filtrele' })).toBeNull()
  })

  it('TestSourcesPanelDeduplicatesNormalizedQualityChipsAndMatchesCompoundVariants', async () => {
    const compoundSources = [
      makeSource({ id: 's1', provider: 'p1', display: 'ProviderA', quality: '1080p · 1918×802', lang: 'TR Altyazı' }),
      makeSource({ id: 's2', provider: 'p2', display: 'ProviderB', quality: '1080p · Otomatik', lang: 'TR Altyazı' }),
      makeSource({ id: 's3', provider: 'p3', display: 'ProviderC', quality: '1920×800', lang: 'TR Dublaj' }),
      makeSource({ id: 's4', provider: 'p4', display: 'UhdA', quality: '2160p', lang: 'TR Altyazı' }),
      makeSource({ id: 's5', provider: 'p5', display: 'UhdB', quality: '4K', lang: 'TR Dublaj' }),
      makeSource({ id: 's6', provider: 'p6', display: 'HdA', quality: '1280×536', lang: 'TR Dublaj' }),
    ]

    renderPanel({ sources: compoundSources })

    const filterGroup = screen.getByRole('group', { name: 'Kaynakları filtrele' })
    const chipLabels = Array.from(filterGroup.querySelectorAll('button')).map((b) => b.textContent)
    expect(chipLabels).toEqual(['Dublaj', 'Altyazı', '4K', '1080p', '720p'])

    // Clicking 1080p matches compound, auto-tagged, and raw WxH 1080p rows without re-sorting.
    await userEvent.click(screen.getByRole('button', { name: '1080p' }))
    expect(order()).toEqual(['ProviderA', 'ProviderB', 'ProviderC'])

    // Switching to 4K matches both 2160p and 4K rows.
    await userEvent.click(screen.getByRole('button', { name: '1080p' }))
    await userEvent.click(screen.getByRole('button', { name: '4K' }))
    expect(order()).toEqual(['UhdA', 'UhdB'])
  })
})

describe('SourcesPanel quality & track badges', () => {
  it('TestSourcesPanelKeepsCompoundQualityOutOfTheLeftColumnAndMovesOtomatikToBadges', () => {
    renderPanel({
      sources: [
        makeSource({
          id: 'provider-a:1080p:1',
          provider: 'provider-a',
          display: 'Provider A HD',
          quality: '1080p · 1918×802',
          info: { id: 'provider-a:1080p:1', bitrateMbps: 6.0, directPlayable: false },
        }),
        makeSource({
          id: 'provider-a:1080p:2',
          provider: 'provider-a',
          display: 'Provider A HD Oto',
          quality: '1080p · Otomatik',
          info: { id: 'provider-a:1080p:2', bitrateMbps: 4.0, directPlayable: false },
        }),
      ],
    })

    const rows = screen.getAllByRole('button', { name: /kaynağını oynat/ })
    expect(rows[0]).toHaveTextContent('1080p')
    expect(rows[0]).toHaveTextContent('6.0 Mbps')
    expect(rows[0]).not.toHaveTextContent('1918×802')

    expect(rows[1]).toHaveTextContent('1080p')
    expect(rows[1]).toHaveTextContent('4.0 Mbps')
    expect(rows[1]).toHaveTextContent('Otomatik')

    // Left quality slot carries only the normalized quality label.
    const qualitySlots = rows.map((row) => row.querySelector('span.font-display'))
    for (const slot of qualitySlots) {
      expect(slot).toHaveTextContent(/^1080p$/)
    }
  })

  it('TestSourcesPanelFormatsUnknownAudioAndSubtitleTagsCleanly', () => {
    renderPanel({
      sources: [
        makeSource({
          id: 'provider-b:1080p:1',
          provider: 'provider-b',
          display: 'Provider B',
          quality: '1080p',
          info: {
            id: 'provider-b:1080p:1',
            bitrateMbps: 3.5,
            audioTracks: [{ language: 'UNKNOWN', title: 'Unknown' }],
            subtitleTracks: [{ language: 'unknown' }],
            directPlayable: false,
          },
        }),
        makeSource({
          id: 'mixed:1080p:2',
          provider: 'mixed',
          display: 'MixedLang',
          quality: '1080p',
          info: {
            id: 'mixed:1080p:2',
            audioTracks: [{ language: 'tur' }, { language: 'unknown' }],
            directPlayable: false,
          },
        }),
        makeSource({
          id: 'codec:1080p:3',
          provider: 'codec',
          display: 'CodecFallback',
          quality: '1080p',
          info: {
            id: 'codec:1080p:3',
            audioTracks: [{ language: 'unknown', codec: 'aac', channels: 6 }],
            directPlayable: false,
          },
        }),
      ],
    })

    expect(screen.queryByText(/UNKNOWN/i)).toBeNull()
    expect(screen.getByText('1 ses')).toBeInTheDocument()
    expect(screen.getByText('1 altyazı')).toBeInTheDocument()
    expect(screen.getByText('Ses · TR')).toBeInTheDocument()
    expect(screen.getByText('Ses · AAC 5.1')).toBeInTheDocument()
  })
})
