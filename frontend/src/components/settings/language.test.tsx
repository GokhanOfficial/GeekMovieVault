import { afterEach, describe, expect, it } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import type { IntegrationStatus } from '../../api/tracking'
import { plural, registerLocale, resetI18n, setLanguage } from '../../i18n'
import { SyncStatusCard } from './SyncStatusCard'

const english = async () => ({
  default: {
    integrations: {
      sync: {
        cardLabel: 'Sync status',
        lastChecked: '{time} was the last check',
        lastResult: 'Last result: {result}',
        importedEpisodes: plural({ one: '{count} episode imported', other: '{count} episodes imported' }),
      },
    },
  },
})

const status = {
  last_error: '',
  sync: { last_checked_at: '2026-01-01 00:00:00', last_result: { pulled_episodes: 1 } },
} as unknown as IntegrationStatus

afterEach(() => resetI18n())

describe('integrations language', () => {
  it('re-renders in another language, with its own word order', async () => {
    registerLocale('en', english)
    render(<SyncStatusCard provider="trakt" status={status} syncing={false} retrying={false} onRetryDead={() => {}} />)
    screen.getByRole('region', { name: 'Senkronizasyon durumu' })

    await act(async () => {
      await setLanguage('en')
    })

    const card = screen.getByRole('region', { name: 'Sync status' })
    expect(card).toHaveTextContent('Last result: 1 episode imported')
    expect(card).toHaveTextContent(/ago was the last check/)
  })
})
