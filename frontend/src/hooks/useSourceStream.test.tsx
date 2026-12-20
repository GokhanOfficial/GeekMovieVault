import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { applyEvent, useSourceStream, type SourceStreamState } from './useSourceStream'
import { doneEvent, installNdjsonStream, readyEvent, sourceEvent } from '../test/ndjsonMock'

const PATH = '/api/media/media/tmdb:movie:7/sources/stream'

const IDLE: SourceStreamState = {
  status: 'idle',
  providers: [],
  sources: [],
  missing: [],
  partial: false,
  cached: false,
  error: '',
}

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function Harness({ target }: { target: { mediaId: string; type: 'movie' | 'serie'; season?: number; episode?: number } }) {
  const { status, sources, providers, missing, partial, cached, error, start, reset } = useSourceStream()
  return (
    <div>
      <p data-testid="status">{status}</p>
      <p data-testid="rows">{sources.map((s) => s.id).join(',')}</p>
      <p data-testid="providers">{providers.map((p) => `${p.key}:${p.state}`).join(',')}</p>
      <p data-testid="missing">{missing.join(',')}</p>
      <p data-testid="partial">{String(partial)}</p>
      <p data-testid="cached">{String(cached)}</p>
      <p data-testid="error">{error}</p>
      <button type="button" onClick={() => start(target.mediaId, target.type, target.season != null ? { season: target.season, episode: target.episode ?? 0 } : undefined)}>
        start
      </button>
      <button type="button" onClick={reset}>
        reset
      </button>
    </div>
  )
}

describe('useSourceStream', () => {
  it('TestUseSourceStreamMakesNoRequestUntilStarted', () => {
    const stream = installNdjsonStream(PATH)
    stream.install()

    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)

    expect(screen.getByTestId('status')).toHaveTextContent('idle')
    expect(stream.calls()).toBe(0)
  })

  it('TestUseSourceStreamSendsTheTypeAndEpisodeItWasGiven', async () => {
    const stream = installNdjsonStream(PATH)
    stream.install()

    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'serie', season: 2, episode: 5 }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))

    await waitFor(() => expect(stream.calls()).toBe(1))
    expect(stream.url.searchParams.get('type')).toBe('serie')
    expect(stream.url.searchParams.get('season')).toBe('2')
    expect(stream.url.searchParams.get('episode')).toBe('5')
  })

  it('TestUseSourceStreamAppendsRowsInArrivalOrderWithoutSorting', async () => {
    // Arrival order is the contract. Sorting would slide rows under the reader's
    // cursor between seeing one and clicking it. This fixture is deliberately
    // NOT in the order a sort would produce (720p before 1080p, "zeta" first).
    const stream = installNdjsonStream(PATH)
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([{ key: 'zeta', display: 'Zeta' }, { key: 'alpha', display: 'Alpha' }]))
    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('streaming'))

    stream.push(sourceEvent({ id: 'zeta:720p:aaa', provider: 'zeta', quality: '720p' }))
    await waitFor(() => expect(screen.getByTestId('rows')).toHaveTextContent('zeta:720p:aaa'))

    stream.push(sourceEvent({ id: 'alpha:1080p:bbb', provider: 'alpha', quality: '1080p' }))
    await waitFor(() => expect(screen.getByTestId('rows')).toHaveTextContent('zeta:720p:aaa,alpha:1080p:bbb'))

    stream.push(doneEvent({ count: 2, providers_with_sources: 2 }))
    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('done'))
    // The order is still arrival order at the end, not the sorted one.
    expect(screen.getByTestId('rows')).toHaveTextContent('zeta:720p:aaa,alpha:1080p:bbb')
  })

  it('TestUseSourceStreamRemovesAProviderThatAnsweredWithNothing', async () => {
    // Requirement 5. A row that never resolves reads as "still loading" forever.
    const stream = installNdjsonStream(PATH)
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([{ key: 'dead', display: 'Dead' }, { key: 'live', display: 'Live' }]))
    await waitFor(() => expect(screen.getByTestId('providers')).toHaveTextContent('dead:waiting,live:waiting'))

    stream.push({ t: 'started', provider: 'dead', at_ms: 10 })
    await waitFor(() => expect(screen.getByTestId('providers')).toHaveTextContent('dead:fetching'))

    stream.push({ t: 'empty', provider: 'dead', at_ms: 120 })
    await waitFor(() => expect(screen.getByTestId('providers')).not.toHaveTextContent('dead:'))
    // Removed, but NOT named as missing: this provider answered. `missing` is what
    // the "zamanında yanıt vermedi" line renders, and a provider that replied
    // "not here" would send the viewer to retry a settled question.
    expect(screen.getByTestId('missing')).toHaveTextContent('')

    stream.push(sourceEvent({ id: 'live:1080p:ccc', provider: 'live' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1 }))
    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('done'))
    expect(screen.getByTestId('rows')).toHaveTextContent('live:1080p:ccc')
  })

  it('TestUseSourceStreamDropsASearchingRowWhenTheStreamEnds', async () => {
    // A provider still "waiting" when `done` arrives never answered. Leaving its
    // spinner visible over a finished stream is the state this prevents.
    const stream = installNdjsonStream(PATH)
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([{ key: 'slow', display: 'Slow' }]))
    await waitFor(() => expect(screen.getByTestId('providers')).toHaveTextContent('slow:waiting'))

    stream.push(doneEvent({ partial: true, cut_off: 'budget' }))
    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('done'))
    expect(screen.getByTestId('providers')).toHaveTextContent('')
    expect(screen.getByTestId('partial')).toHaveTextContent('true')
  })

  it('TestUseSourceStreamReportsACutOffAsPartial', async () => {
    const stream = installNdjsonStream(PATH)
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([]))
    stream.push(doneEvent({ cut_off: 'budget' }))
    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('done'))
    expect(screen.getByTestId('partial')).toHaveTextContent('true')
  })

  it('TestUseSourceStreamReportsCachedFromItsDoneEvent', async () => {
    // Requirement 7's visible proof: a second visit says so.
    const stream = installNdjsonStream(PATH)
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([{ key: 'a', display: 'A' }]))
    stream.push(sourceEvent({ id: 'a:1080p:ddd', provider: 'a' }))
    stream.push(doneEvent({ count: 1, providers_with_sources: 1, cached: true }))
    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('done'))
    expect(screen.getByTestId('cached')).toHaveTextContent('true')
  })

  it('TestUseSourceStreamReadsA429AsAnErrorNotAsAnEmptyList', async () => {
    // THE misdiagnosis this phase is about: a 429 read as NDJSON is zero events,
    // which renders as "this title has no sources".
    const stream = installNdjsonStream(PATH)
    stream.failWith(429, { error: 'Çok fazla istek' })
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))

    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('error'))
    expect(screen.getByTestId('error')).toHaveTextContent('Çok fazla istek gönderildi')
    // And the hook did not interpret it as an empty successful answer.
    expect(screen.getByTestId('partial')).toHaveTextContent('false')
  })

  it('TestUseSourceStreamReadsA401AsASignInPrompt', async () => {
    const stream = installNdjsonStream(PATH)
    stream.failWith(401, { error: 'unauthorized' })
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))

    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('error'))
    expect(screen.getByTestId('error')).toHaveTextContent('giriş yapmalısın')
  })

  it('TestUseSourceStreamRejectsA200ThatIsNotNDJSON', async () => {
    // An SPA fallback or a proxy page answers 200 with HTML. Parsing it yields zero
    // events, which is again indistinguishable from an empty answer.
    const stream = installNdjsonStream(PATH)
    stream.failWith(200, '<html>not a stream</html>', 'text/html')
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))

    await waitFor(() => expect(screen.getByTestId('status')).toHaveTextContent('error'))
    expect(screen.getByTestId('error')).toHaveTextContent('beklenmeyen bir yanıt')
  })

  it('TestUseSourceStreamIgnoresAHeartbeatAndAnUnknownEvent', async () => {
    const stream = installNdjsonStream(PATH)
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.calls()).toBe(1))

    stream.push(readyEvent([{ key: 'a', display: 'A' }]))
    stream.push({ t: 'hb' })
    stream.push({ t: 'provider_stats', provider: 'a', ms: 12 })
    stream.push(sourceEvent({ id: 'a:1080p:eee', provider: 'a' }))
    await waitFor(() => expect(screen.getByTestId('rows')).toHaveTextContent('a:1080p:eee'))
  })

  it('TestUseSourceStreamAbortsTheReaderOnReset', async () => {
    // A dropped reference keeps the connection; HTTP/1.1 allows six per origin and
    // one held for 120 s is a sixth of the tab's budget.
    const stream = installNdjsonStream(PATH)
    stream.install()
    render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.signals).toHaveLength(1))
    expect(stream.signals[0].aborted).toBe(false)

    await userEvent.click(screen.getByRole('button', { name: 'reset' }))

    expect(stream.signals[0].aborted).toBe(true)
    expect(screen.getByTestId('status')).toHaveTextContent('idle')
  })

  it('TestUseSourceStreamAbortsOnUnmount', async () => {
    const stream = installNdjsonStream(PATH)
    stream.install()
    const { unmount } = render(<Harness target={{ mediaId: 'tmdb:movie:7', type: 'movie' }} />)
    await userEvent.click(screen.getByRole('button', { name: 'start' }))
    await waitFor(() => expect(stream.signals).toHaveLength(1))

    unmount()

    expect(stream.signals[0].aborted).toBe(true)
  })
})

describe('applyEvent', () => {
  /**
   * The reducer, driven directly. Kept as its own suite because these are the
   * rules a future refactor is most likely to "simplify": arrival order, the
   * removal of a provider that answered with nothing, and the `done` sweep.
   */
  it('TestApplyEventBuildsTheProviderMapFromReady', () => {
    const next = applyEvent(IDLE, readyEvent([{ key: 'a', display: 'Alfa' }, { key: 'b', display: '' }]) as never)
    expect(next.status).toBe('streaming')
    expect(next.providers).toEqual([
      { key: 'a', display: 'Alfa', state: 'waiting' },
      // An empty display falls back to the key: a row with no label is unclickable
      // in practice.
      { key: 'b', display: 'b', state: 'waiting' },
    ])
  })

  it('TestApplyEventNeverSortsTheRows', () => {
    let state = IDLE
    state = applyEvent(state, sourceEvent({ id: 'z:720p:1', provider: 'z', quality: '720p' }) as never)
    state = applyEvent(state, sourceEvent({ id: 'a:1080p:2', provider: 'a', quality: '1080p' }) as never)
    expect(state.sources.map((s) => s.id)).toEqual(['z:720p:1', 'a:1080p:2'])
  })

  it('TestApplyEventRemovesAProviderOnFailedAsWellAsEmpty', () => {
    let state = applyEvent(IDLE, readyEvent([{ key: 'a', display: 'A' }, { key: 'b', display: 'B' }]) as never)
    state = applyEvent(state, { t: 'failed', provider: 'a', error: 'timeout' })
    expect(state.providers.map((p) => p.key)).toEqual(['b'])
    expect(state.missing).toEqual(['a'])
    expect(state.partial).toBe(true)
  })

  it('TestApplyEventDoesNotDuplicateAMissingProvider', () => {
    // A provider can report `failed` twice: once from the relay's URL gate and once
    // from its own failure line. The list is rendered as names, so one entry.
    let state = applyEvent(IDLE, readyEvent([{ key: 'a', display: 'A' }]) as never)
    state = applyEvent(state, { t: 'failed', provider: 'a', error: 'candidate rejected' })
    state = applyEvent(state, { t: 'failed', provider: 'a', error: 'timeout' })
    expect(state.missing).toEqual(['a'])
  })

  it('TestApplyEventIgnoresAnUnknownKindAndHeartbeat', () => {
    const state = applyEvent(IDLE, { t: 'hb' })
    expect(state).toBe(IDLE)
    expect(applyEvent(IDLE, { t: 'something_new' })).toBe(IDLE)
  })
})
