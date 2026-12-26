import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { useCollectionPosters } from './useCollectionPosters'
import type { UserList } from '../../api/tracking'
import { callsTo, onRoute, resetApiMock } from '../../test/apiMock'

vi.mock('../../api/client', async () => {
  const { apiMockClient } = await import('../../test/apiMock')
  return { default: apiMockClient }
})

function makeList(overrides: Partial<UserList> = {}): UserList {
  return {
    id: 7,
    slug: 'sci-fi',
    name: 'Sci-Fi',
    kind: 'collection',
    source: 'local',
    item_count: 2,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

function Probe({ lists }: { lists: UserList[] }) {
  const posters = useCollectionPosters(lists, true)
  return <output data-testid="posters">{JSON.stringify(posters)}</output>
}

beforeEach(() => {
  resetApiMock()
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('useCollectionPosters', () => {
  it('refetches posters when a collection count changes and clears them when emptied', async () => {
    let callNum = 0
    onRoute('get', '/user/lists/7/items', () => {
      callNum += 1
      return {
        data: {
          list: makeList(),
          items:
            callNum === 1
              ? [{ media_id: 'tmdb:movie:1', media_type: 'movie', title: 'Old', poster: '/old.jpg', year: '2020', vote_average: 7, added_at: '' }]
              : [{ media_id: 'tmdb:movie:2', media_type: 'movie', title: 'New', poster: '/new.jpg', year: '2025', vote_average: 8, added_at: '' }],
        },
      }
    })

    const view = render(<Probe lists={[makeList({ item_count: 2 })]} />)
    await waitFor(() => expect(screen.getByTestId('posters')).toHaveTextContent('/old.jpg'))

    // Item removed -> count changes to 1: must refetch and replace the stale poster.
    view.rerender(<Probe lists={[makeList({ item_count: 1, updated_at: '2026-01-02T00:00:00Z' })]} />)
    await waitFor(() => expect(screen.getByTestId('posters')).toHaveTextContent('/new.jpg'))
    expect(callsTo('/user/lists/7/items')).toHaveLength(2)

    // Collection emptied -> count becomes 0: stale poster must be cleared without fetching.
    view.rerender(<Probe lists={[makeList({ item_count: 0, updated_at: '2026-01-03T00:00:00Z' })]} />)
    await waitFor(() => expect(screen.getByTestId('posters')).toHaveTextContent('{}'))
    expect(callsTo('/user/lists/7/items')).toHaveLength(2)
  })
})
