import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useAddonCatalog } from './useAddonCatalog'
import type { AddonCatalogMeta } from '../../api/media'
import { callsTo, deferredResponse, onRoute, resetApiMock } from '../../test/apiMock'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

const CAT_A: AddonCatalogMeta = {
  key: 'addon:1:a',
  manifest_id: '1',
  manifest_label: 'Addon 1',
  catalog_id: 'a',
  type: 'movie',
  name: 'Catalog A',
  via: 'http',
}

const CAT_B: AddonCatalogMeta = {
  key: 'addon:1:b',
  manifest_id: '1',
  manifest_label: 'Addon 1',
  catalog_id: 'b',
  type: 'movie',
  name: 'Catalog B',
  via: 'http',
}

function Harness() {
  const cat = useAddonCatalog()
  return (
    <div>
      <button type="button" onClick={() => cat.select(CAT_A)}>A</button>
      <button type="button" onClick={() => cat.select(CAT_B)}>B</button>
      <ul>
        {cat.items.map((item) => (
          <li key={item.token}>{item.title}</li>
        ))}
      </ul>
    </div>
  )
}

beforeEach(() => resetApiMock())
afterEach(() => vi.restoreAllMocks())

describe('useAddonCatalog', () => {
  it('drops a stale response from a previously selected catalog', async () => {
    const resA = deferredResponse()
    const resB = deferredResponse()
    onRoute('get', '/media/addon/catalog', (call) =>
      call.params?.catalog_id === 'a' ? resA.promise : resB.promise,
    )

    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'A' }))
    await waitFor(() => expect(callsTo('/media/addon/catalog')).toHaveLength(1))

    await userEvent.click(screen.getByRole('button', { name: 'B' }))
    await waitFor(() => expect(callsTo('/media/addon/catalog')).toHaveLength(2))

    await act(async () => {
      resB.resolve({
        data: {
          shelf: { key: 'addon:1:b', title: 'B', subtitle: '', source: '', type: 'movie', items: [{ token: 'tb', title: 'Item B', poster: '', year: '2025', type: 'movie', source: '', rating: 8 }] },
          page: 1,
          has_next: false,
          total: 1,
        },
      })
    })
    expect(await screen.findByText('Item B')).toBeInTheDocument()

    await act(async () => {
      resA.resolve({
        data: {
          shelf: { key: 'addon:1:a', title: 'A', subtitle: '', source: '', type: 'movie', items: [{ token: 'ta', title: 'Item A', poster: '', year: '2025', type: 'movie', source: '', rating: 8 }] },
          page: 1,
          has_next: false,
          total: 1,
        },
      })
    })
    expect(screen.queryByText('Item A')).toBeNull()
    expect(screen.getByText('Item B')).toBeInTheDocument()
  })
})
