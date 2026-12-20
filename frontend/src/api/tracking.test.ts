import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  getIntegrationUnmatched,
  retryIntegrationOutbox,
  startIntegrationSync,
  touchIntegrations,
} from './tracking'
import { callsTo, onRoute, replyWith, resetApiMock } from '../test/apiMock'

vi.mock('./client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

function throttled(data: unknown, headers: Record<string, string> = {}) {
  return () => {
    throw Object.assign(new Error('429'), { response: { status: 429, data, headers } })
  }
}

beforeEach(() => resetApiMock())

describe('startIntegrationSync', () => {
  it('maps 202 started and running', async () => {
    replyWith('post', '/user/integrations/trakt/sync', { status: 'started' })
    await expect(startIntegrationSync('trakt')).resolves.toEqual({ kind: 'started' })
    replyWith('post', '/user/integrations/trakt/sync', { status: 'running' })
    await expect(startIntegrationSync('trakt')).resolves.toEqual({ kind: 'running' })
  })

  it('reads the wait from the 429 body, then from the Retry-After header', async () => {
    onRoute('post', '/user/integrations/simkl/sync', throttled({ error: 'x', retry_after: 42 }))
    await expect(startIntegrationSync('simkl')).resolves.toEqual({ kind: 'throttled', retryAfter: 42 })

    onRoute('post', '/user/integrations/simkl/sync', throttled({}, { 'retry-after': '9' }))
    await expect(startIntegrationSync('simkl')).resolves.toEqual({ kind: 'throttled', retryAfter: 9 })

    onRoute('post', '/user/integrations/simkl/sync', throttled(null))
    await expect(startIntegrationSync('simkl')).resolves.toEqual({ kind: 'throttled', retryAfter: 120 })
  })

  it('rethrows anything that is not a 429', async () => {
    onRoute('post', '/user/integrations/simkl/sync', () => {
      throw Object.assign(new Error('400'), { response: { status: 400, data: { detail: 'kapalı' } } })
    })
    await expect(startIntegrationSync('simkl')).rejects.toThrow('400')
  })
})

describe('integration endpoints', () => {
  it('posts the touch and never throws', () => {
    replyWith('post', '/user/integrations/touch', null)
    touchIntegrations()
    expect(callsTo('/user/integrations/touch')).toHaveLength(1)

    resetApiMock() // no route: the mock rejects
    expect(() => touchIntegrations()).not.toThrow()
  })

  it('reads the unmatched list, null as empty', async () => {
    replyWith('get', '/user/integrations/trakt/unmatched', null)
    await expect(getIntegrationUnmatched('trakt')).resolves.toEqual([])
  })

  it('returns how many dead entries were retried', async () => {
    replyWith('post', '/user/integrations/trakt/outbox/retry', { retried: 3 })
    await expect(retryIntegrationOutbox('trakt')).resolves.toBe(3)
  })
})
