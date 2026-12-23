import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, renderHook, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useStreamToken } from './useStreamToken'
import { callsTo, deferredResponse, onRoute, replyWith, replyWithError, resetApiMock } from '../test/apiMock'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const TOKEN_URL = '/auth/stream-token'
const EPISODE = { mediaId: 'tmdb:serie:1399', type: 'serie', season: 2, episode: 9 } as const

beforeEach(() => {
  resetApiMock()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('useStreamToken', () => {
  it('TestUseStreamTokenRequestsNothingUntilItIsCalled', async () => {
    // Fetching on mount is what produced tokenless links: the button was live
    // while the value was still '', and `shareableUrl` omits the parameter then.
    replyWith('get', TOKEN_URL, { token: 'abc' })
    const { result } = renderHook(() => useStreamToken())

    expect(result.current.pending).toBe(false)
    expect(result.current.error).toBe('')
    expect(callsTo(TOKEN_URL)).toHaveLength(0)
  })

  it('TestUseStreamTokenResolvesWithTheToken', async () => {
    replyWith('get', TOKEN_URL, { token: 'stream-token-abc' })
    const { result } = renderHook(() => useStreamToken())

    await expect(result.current.getToken(EPISODE)).resolves.toBe('stream-token-abc')
    expect(callsTo(TOKEN_URL)[0].signal).not.toBeNull()
  })

  it('TestUseStreamTokenReusesTheTokenForTheSameEpisode', async () => {
    replyWith('get', TOKEN_URL, { token: 'stream-token-abc' })
    const { result } = renderHook(() => useStreamToken())

    await result.current.getToken(EPISODE)
    await result.current.getToken(EPISODE)

    expect(callsTo(TOKEN_URL)).toHaveLength(1)
  })

  it('TestUseStreamTokenAsksForATokenOfItsOwnPerEpisode', async () => {
    // The server refuses a token outside its title, so a reused one is a dead link.
    onRoute('get', TOKEN_URL, (call) => ({ data: { token: `token-${String(call.params?.episode)}` } }))
    const { result } = renderHook(() => useStreamToken())

    await expect(result.current.getToken(EPISODE)).resolves.toBe('token-9')
    await expect(result.current.getToken({ ...EPISODE, episode: 10 })).resolves.toBe('token-10')
    await expect(result.current.getToken(EPISODE)).resolves.toBe('token-9')
    expect(callsTo(TOKEN_URL).map((call) => call.params)).toEqual([
      { media: 'tmdb:serie:1399', type: 'serie', season: 2, episode: 9 },
      { media: 'tmdb:serie:1399', type: 'serie', season: 2, episode: 10 },
    ])
  })

  it('TestUseStreamTokenDoesNotAnswerAnotherEpisodeFromAnOpenRequest', async () => {
    const ninth = deferredResponse()
    onRoute('get', TOKEN_URL, (call) =>
      call.params?.episode === 9 ? ninth.promise : { data: { token: 'token-10' } },
    )
    const { result } = renderHook(() => useStreamToken())

    const first = result.current.getToken(EPISODE)
    await act(async () => {
      await expect(result.current.getToken({ ...EPISODE, episode: 10 })).resolves.toBe('token-10')
    })
    expect(callsTo(TOKEN_URL)[0].signal?.aborted).toBe(true)
    expect(result.current.pending).toBe(false)
    ninth.resolve({ data: { token: 'token-9' } })
    await expect(first).resolves.toBe('token-9')
  })

  it('TestUseStreamTokenSharesOneRequestBetweenConcurrentCallers', async () => {
    // A double click must not mint two tokens, and the first response must not
    // be abandoned for the second.
    const pending = deferredResponse()
    onRoute('get', TOKEN_URL, () => pending.promise)
    const { result } = renderHook(() => useStreamToken())

    let first!: Promise<string>
    let second!: Promise<string>
    act(() => {
      first = result.current.getToken(EPISODE)
      second = result.current.getToken(EPISODE)
    })
    expect(callsTo(TOKEN_URL)).toHaveLength(1)
    expect(result.current.pending).toBe(true)

    await act(async () => {
      pending.resolve({ data: { token: 'stream-token-abc' } })
      await expect(first).resolves.toBe('stream-token-abc')
      await expect(second).resolves.toBe('stream-token-abc')
    })
    expect(result.current.pending).toBe(false)
  })

  it('TestUseStreamTokenReportsAFailureAndStaysRetryable', async () => {
    replyWithError('get', TOKEN_URL, 'boom')
    const { result } = renderHook(() => useStreamToken())

    await act(async () => {
      await expect(result.current.getToken(EPISODE)).rejects.toThrow()
    })
    expect(result.current.error).toContain('yetkilendirme kodu alınamadı')
    expect(result.current.pending).toBe(false)

    replyWith('get', TOKEN_URL, { token: 'stream-token-abc' })
    let token = ''
    await act(async () => {
      token = await result.current.getToken(EPISODE)
    })
    expect(token).toBe('stream-token-abc')
    // The stale failure must not keep warning once the retry worked.
    expect(result.current.error).toBe('')
  })

  it('TestUseStreamTokenCancelsAnOpenRequestOnUnmount', async () => {
    const pending = deferredResponse()
    onRoute('get', TOKEN_URL, () => pending.promise)
    const { result, unmount } = renderHook(() => useStreamToken())

    void result.current.getToken(EPISODE)
    const call = callsTo(TOKEN_URL)[0]
    expect(call?.signal?.aborted).toBe(false)

    unmount()

    expect(call?.signal?.aborted).toBe(true)
    pending.resolve({ data: { token: 'stream-token-abc' } })
  })

  it('TestUseStreamTokenDisablesTheCallerWhileTheRequestIsOpen', async () => {
    // The "disable until ready" half of the fix is only meaningful if `pending`
    // actually tracks the request: a button left live let a second click copy a
    // second, differently-tokened link.
    const pending = deferredResponse()
    onRoute('get', TOKEN_URL, () => pending.promise)

    function Button() {
      const { getToken, pending: busy } = useStreamToken()
      return (
        <>
          <button type="button" disabled={busy} onClick={() => void getToken(EPISODE)}>
            kopyala
          </button>
          <span role="status">{busy ? 'bekliyor' : 'hazır'}</span>
        </>
      )
    }
    const { getByRole } = render(<Button />)

    await userEvent.click(getByRole('button', { name: 'kopyala' }))
    await waitFor(() => {
      expect(getByRole('button', { name: 'kopyala' })).toBeDisabled()
    })
    expect(screen.getByRole('status')).toHaveTextContent('bekliyor')

    pending.resolve({ data: { token: 'stream-token-abc' } })
    await waitFor(() => {
      expect(getByRole('button', { name: 'kopyala' })).toBeEnabled()
    })
  })
})
