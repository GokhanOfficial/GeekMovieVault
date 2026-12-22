import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import * as tracking from '../../api/tracking'
import type { IntegrationStatus } from '../../api/tracking'
import { SyncStatusCard } from './SyncStatusCard'

const status = (unmatched: number) =>
  ({ last_error: '', sync: { unmatched_count: unmatched } }) as unknown as IntegrationStatus

async function noteShownFor(item: Partial<tracking.UnmatchedItem>): Promise<boolean> {
  vi.spyOn(tracking, 'getIntegrationUnmatched').mockResolvedValue([
    { remote_key: 'k', title: 'Başlık', reason: 'x', seen_at: '2026-01-01 00:00:00', ...item },
  ])
  render(<SyncStatusCard provider="simkl" status={status(1)} syncing={false} retrying={false} onRetryDead={() => {}} />)
  await userEvent.click(screen.getByRole('button', { name: /Eşleştirilemeyen/ }))
  await screen.findByRole('list', { name: 'Eşleştirilemeyen öğeler' })
  return screen.queryByText(/SIMKL’deki/) !== null
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('SIMKL history note', () => {
  it('follows reason_code whatever the sentence says', async () => {
    expect(await noteShownFor({ reason: 'reworded', reason_code: 'simkl_history_removal_blocked' })).toBe(true)
  })

  it('stays away for another code', async () => {
    expect(await noteShownFor({ reason: 'SIMKL: izleme geçmişi olan başlık', reason_code: 'unmatched' })).toBe(false)
  })

  it('still reads the sentence from a server without codes', async () => {
    expect(await noteShownFor({ reason: 'SIMKL: izleme geçmişi olan başlık listeden çıkarılamaz' })).toBe(true)
  })
})
