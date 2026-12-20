import { StrictMode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook } from '@testing-library/react'
import { useTouchIntegrations } from './useTouchIntegrations'
import { callsTo, onRoute, replyWith, resetApiMock } from '../test/apiMock'

vi.mock('../api/client', async () => {
  const { apiMockClient } = await import('../test/apiMock')
  return { default: apiMockClient }
})

const TOUCH = '/user/integrations/touch'

beforeEach(() => {
  resetApiMock()
  replyWith('post', TOUCH, null)
})

describe('useTouchIntegrations', () => {
  it('touches once per key, even when StrictMode runs the effect twice', () => {
    const { rerender } = renderHook(({ k }: { k: string | null }) => useTouchIntegrations(k), {
      initialProps: { k: 'app' },
      wrapper: StrictMode,
    })
    expect(callsTo(TOUCH)).toHaveLength(1)

    rerender({ k: 'app' })
    expect(callsTo(TOUCH)).toHaveLength(1)

    rerender({ k: 'detail:tmdb:movie:7' })
    expect(callsTo(TOUCH)).toHaveLength(2)
  })

  it('waits while there is no key', () => {
    const { rerender } = renderHook(({ k }: { k: string | null }) => useTouchIntegrations(k), {
      initialProps: { k: null as string | null },
    })
    expect(callsTo(TOUCH)).toHaveLength(0)
    rerender({ k: 'app' })
    expect(callsTo(TOUCH)).toHaveLength(1)
  })

  it('touches again after a sign-out and sign-in in the same tab', () => {
    const { rerender } = renderHook(({ k }: { k: string | null }) => useTouchIntegrations(k), {
      initialProps: { k: 'app' as string | null },
    })
    expect(callsTo(TOUCH)).toHaveLength(1)

    rerender({ k: null })
    expect(callsTo(TOUCH)).toHaveLength(1)
    rerender({ k: 'app' })
    expect(callsTo(TOUCH)).toHaveLength(2)
  })

  it('ignores a failing touch', async () => {
    onRoute('post', TOUCH, () => {
      throw new Error('503')
    })
    expect(() => renderHook(() => useTouchIntegrations('app'))).not.toThrow()
    await Promise.resolve()
    expect(callsTo(TOUCH)).toHaveLength(1)
  })
})
