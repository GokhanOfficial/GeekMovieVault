import { afterEach, describe, expect, it } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { registerLocale, resetI18n, setLanguage } from '../../i18n'
import { plural } from '../../i18n/message'
import tr from '../../i18n/locales/tr'
import type { UserList } from '../../api/tracking'
import { CollectionView } from './LibraryViews'

const standIn = {
  ...tr,
  library: {
    ...tr.library,
    defaultList: { watchlist: 'Watch later', watched: 'Watched' },
    localSource: 'Local',
    collection: { ...tr.library.collection, itemCount: plural({ one: '{count} title', other: '{count} titles' }) },
  },
}

const list: UserList = {
  id: 1,
  slug: 'watchlist',
  name: 'Daha sonra izle',
  kind: 'watchlist',
  source: 'local',
  item_count: 0,
  created_at: '',
  updated_at: '',
}

afterEach(() => act(() => resetI18n()))

describe('library language', () => {
  it('TestCollectionViewRerendersAndRenamesBuiltInListsOnly', async () => {
    registerLocale('en', async () => ({ default: standIn }))
    const view = (shown: UserList) => (
      <MemoryRouter>
        <CollectionView
          list={shown}
          items={[]}
          loading={false}
          error=""
          busyKey={null}
          onRetry={() => {}}
          onRemove={() => {}}
          onDelete={() => {}}
        />
      </MemoryRouter>
    )
    const { rerender } = render(view(list))
    expect(screen.getByRole('heading', { name: 'Daha sonra izle' })).toBeInTheDocument()

    await act(async () => {
      await setLanguage('en')
    })

    expect(screen.getByRole('heading', { name: 'Watch later' })).toBeInTheDocument()
    expect(screen.getByText('0 titles')).toBeInTheDocument()
    expect(screen.getByText('Local')).toBeInTheDocument()

    rerender(view({ ...list, slug: 'mine', name: 'Akşam filmleri', kind: 'collection' }))
    expect(screen.getByRole('heading', { name: 'Akşam filmleri' })).toBeInTheDocument()
  })
})
