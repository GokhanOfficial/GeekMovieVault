import { describe, expect, it } from 'vitest'
import { makeIntegrationStatus } from '../../test/factories'
import { shareUnchanged, validateOwnApp } from './integrations'

const record = (trakt = makeIntegrationStatus('trakt')) => ({
  trakt,
  simkl: makeIntegrationStatus('simkl'),
  mdblist: makeIntegrationStatus('mdblist'),
})

describe('shareUnchanged', () => {
  it('returns the stored record itself when a poll found nothing new', () => {
    const prev = record()
    expect(shareUnchanged(prev, record())).toBe(prev)
  })

  it('replaces only the service that changed', () => {
    const prev = record()
    const next = record(makeIntegrationStatus('trakt', { last_error: 'boom' }))
    const merged = shareUnchanged(prev, next)
    expect(merged).not.toBe(prev)
    expect(merged.trakt).toBe(next.trakt)
    expect(merged.simkl).toBe(prev.simkl)
    expect(merged.mdblist).toBe(prev.mdblist)
  })
})

describe('validateOwnApp', () => {
  const form = (api_key: string, api_secret: string) => ({ api_key, api_secret })

  it('needs a Client ID for a new app, and for SIMKL a secret too', () => {
    expect(validateOwnApp('trakt', form('', ''), 'none')).toBe('Client ID gerekli.')
    expect(validateOwnApp('trakt', form('', 'only-secret'), 'server')).toBe('Client ID gerekli.')
    expect(validateOwnApp('trakt', form('id', ''), 'none')).toBeNull()
    expect(validateOwnApp('simkl', form('id', ''), 'server')).toBe('SIMKL için Client Secret de gerekli.')
    expect(validateOwnApp('simkl', form('id', 'secret'), 'none')).toBeNull()
  })

  it('lets a viewer with their own app change just one part', () => {
    expect(validateOwnApp('trakt', form('', 'new-secret'), 'user')).toBeNull()
    expect(validateOwnApp('simkl', form('', 'new-secret'), 'user')).toBeNull()
    expect(validateOwnApp('trakt', form('new-id', ''), 'user')).toBeNull()
  })

  it('still wants a secret with a new SIMKL Client ID, and something to change', () => {
    expect(validateOwnApp('simkl', form('new-id', ''), 'user')).toBe(
      'Client ID değişince SIMKL için Client Secret de gerekli.',
    )
    expect(validateOwnApp('trakt', form('', ' '), 'user')).toMatch(/Client ID ya da Client Secret/)
  })
})
