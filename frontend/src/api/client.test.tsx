import { afterEach, describe, expect, it, vi } from 'vitest'
import { render } from '@testing-library/react'
import api from './client'
import CardImage from '../components/media/CardImage'
import { isArtworkPaused } from '../lib/cancelImage'

const POSTER = 'https://images.example.com/w342/sample.jpg'

afterEach(() => {
  vi.restoreAllMocks()
})

describe('api client artwork priority', () => {
  it('pauses unfinished artwork during a request and resumes on success, error, abort, and URIError', async () => {
    vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(false)
    const view = render(<CardImage src={POSTER} alt="" />)
    const img = view.container.querySelector('img')!
    expect(img).toHaveAttribute('src', POSTER)

    // 1. Success releases the pause.
    let pausedDuringAdapter = false
    await api.get('/media/search', {
      adapter: async (config) => {
        pausedDuringAdapter = isArtworkPaused() && !img.hasAttribute('src')
        return { data: {}, status: 200, statusText: 'OK', headers: {}, config }
      },
    })
    expect(pausedDuringAdapter).toBe(true)
    expect(isArtworkPaused()).toBe(false)
    expect(img).toHaveAttribute('src', POSTER)

    // 2. Non-Axios URIError without config still releases immediately.
    await expect(
      api.get('/media/search', {
        adapter: async () => {
          throw new URIError('URI malformed')
        },
      }),
    ).rejects.toThrow(URIError)
    expect(isArtworkPaused()).toBe(false)
    expect(img).toHaveAttribute('src', POSTER)

    // 3. Aborted signal releases immediately even if the adapter never resolves.
    const controller = new AbortController()
    const pending = api.get('/media/search', {
      signal: controller.signal,
      adapter: () => new Promise(() => undefined),
    })
    expect(isArtworkPaused()).toBe(true)
    controller.abort()
    expect(isArtworkPaused()).toBe(false)
    expect(img).toHaveAttribute('src', POSTER)
    await expect(pending).rejects.toThrow()

    // 4. Background requests with skipArtworkPause leave artwork running.
    let pausedForBackground = true
    await api.post(
      '/user/integrations/touch',
      undefined,
      {
        skipArtworkPause: true,
        adapter: async (config) => {
          pausedForBackground = isArtworkPaused()
          return { data: null, status: 204, statusText: 'No Content', headers: {}, config }
        },
      },
    )
    expect(pausedForBackground).toBe(false)
    expect(img).toHaveAttribute('src', POSTER)

    view.unmount()
  })
})
