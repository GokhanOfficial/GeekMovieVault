import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Plus } from 'lucide-react'
import {
  createUserList,
  deleteProgress,
  deleteUserList,
  getContinueWatching,
  getUserListItems,
  getUserLists,
  removeUserListItem,
  type ProgressItem,
  type UserList,
  type UserListItem,
} from '../api/tracking'
import { wordTab } from '../components/browse/wordTab'
import Ambient from '../components/layout/Ambient'
import CollectionTile from '../components/library/CollectionTile'
import {
  CollectionView,
  CreateCollectionDialog,
  DiscoverLink,
  ListItemsGrid,
  SettingsButton,
  TabSkeleton,
  type LibraryTab,
} from '../components/library/LibraryViews'
import { useCollectionPosters } from '../components/library/useCollectionPosters'
import { ContinueWatchingCard } from '../components/media/ContinueWatchingRow'
import { Button } from '../components/ui/button'
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../components/ui/dialog'
import { EmptyState } from '../components/ui/empty-state'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { describeError } from '../lib/apiError'
import FavoritesPage from './FavoritesPage'

const TABS: Array<{ key: LibraryTab; label: string }> = [
  { key: 'continue', label: 'Devam et' },
  { key: 'watchlist', label: 'Daha sonra izle' },
  { key: 'watched', label: 'İzlenenler' },
  { key: 'collections', label: 'Koleksiyonlar' },
  { key: 'favorites', label: 'Favoriler' },
]

const PANEL_ID = 'library-panel'
const tabId = (key: LibraryTab) => `library-tab-${key}`

function toLibraryTab(value: string | null): LibraryTab {
  return TABS.find((tab) => tab.key === value)?.key ?? 'continue'
}

/** `?list=` names an open collection; anything but a positive integer is no list. */
function toListId(value: string | null): number {
  const id = Number(value)
  return Number.isInteger(id) && id > 0 ? id : 0
}

export default function LibraryPage() {
  useDocumentTitle('Kütüphane')

  // The URL owns both the tab and the open collection, so /favorites' redirect,
  // a shared link and the back button all land on the same view.
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = toLibraryTab(searchParams.get('tab'))
  const listId = activeTab === 'collections' ? toListId(searchParams.get('list')) : 0

  // `null` is "not asked yet", which is what keeps a count off a tab nobody has
  // loaded instead of printing 0 on it.
  const [continueItems, setContinueItems] = useState<ProgressItem[] | null>(null)
  const [watchlistItems, setWatchlistItems] = useState<UserListItem[] | null>(null)
  const [watchedItems, setWatchedItems] = useState<UserListItem[] | null>(null)
  const [lists, setLists] = useState<UserList[] | null>(null)
  const [favoriteCount, setFavoriteCount] = useState<number | undefined>()

  const [openList, setOpenList] = useState<UserList | null>(null)
  const [collectionItems, setCollectionItems] = useState<UserListItem[]>([])
  const [collectionLoading, setCollectionLoading] = useState(false)
  const [collectionError, setCollectionError] = useState('')
  const [collectionAttempt, setCollectionAttempt] = useState(0)

  /** The tab whose data is on screen; anything else is still loading. */
  const [loadedTab, setLoadedTab] = useState<LibraryTab | null>(null)
  const [error, setError] = useState('')
  const [actionError, setActionError] = useState('')
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [pendingDelete, setPendingDelete] = useState<UserList | null>(null)

  const controllerRef = useRef<AbortController | null>(null)

  const loadTab = useCallback((tab: LibraryTab) => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    setLoadedTab(null)
    setError('')
    setActionError('')

    const run = async () => {
      if (tab === 'continue') {
        const items = await getContinueWatching(50, controller.signal)
        if (!controller.signal.aborted) setContinueItems(items)
      } else if (tab === 'watchlist') {
        const res = await getUserListItems('watchlist', controller.signal)
        if (!controller.signal.aborted) setWatchlistItems(res.items)
      } else if (tab === 'watched') {
        const res = await getUserListItems('watched', controller.signal)
        if (!controller.signal.aborted) setWatchedItems(res.items)
      } else if (tab === 'collections') {
        const all = await getUserLists(controller.signal)
        if (!controller.signal.aborted) setLists(all)
      }
      // Favourites load themselves; see FavoritesPage.
    }

    run()
      .catch((err) => {
        if (controller.signal.aborted) return
        console.error('Kütüphane sekmesi yüklenemedi', err)
        setError('İçerikler yüklenemedi. Bağlantını kontrol edip tekrar dene.')
      })
      .finally(() => {
        if (controllerRef.current === controller) setLoadedTab(tab)
      })
  }, [])

  useEffect(() => {
    loadTab(activeTab)
    return () => {
      controllerRef.current?.abort()
    }
  }, [activeTab, loadTab])

  // The list summary carries the counts of the tabs that are not open yet.
  // Silent: a tab without a number is still a tab.
  const initialTab = useRef(activeTab)
  useEffect(() => {
    if (initialTab.current === 'collections') return
    const controller = new AbortController()
    getUserLists(controller.signal)
      .then((all) => {
        if (!controller.signal.aborted) setLists((prev) => prev ?? all)
      })
      .catch(() => undefined)
    return () => controller.abort()
  }, [])

  useEffect(() => {
    if (!listId) {
      setOpenList(null)
      setCollectionItems([])
      return
    }
    const controller = new AbortController()
    setOpenList(null)
    setCollectionItems([])
    setCollectionLoading(true)
    setCollectionError('')
    setActionError('')
    getUserListItems(listId, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        setCollectionItems(res.items)
        setOpenList(res.list)
      })
      .catch((err) => {
        if (controller.signal.aborted) return
        console.error('Koleksiyon içeriği yüklenemedi', err)
        setCollectionError(describeError(err, 'Koleksiyon içeriği yüklenemedi.'))
      })
      .finally(() => {
        if (!controller.signal.aborted) setCollectionLoading(false)
      })
    return () => controller.abort()
  }, [listId, collectionAttempt])

  const collections = (lists ?? []).filter((list) => list.kind === 'collection')
  const current = collections.find((list) => list.id === listId) ?? openList
  const posters = useCollectionPosters(collections, activeTab === 'collections' && !listId)

  const summaryCount = (kind: UserList['kind']) => lists?.find((list) => list.kind === kind)?.item_count
  const counts: Record<LibraryTab, number | undefined> = {
    continue: continueItems?.length,
    watchlist: watchlistItems?.length ?? summaryCount('watchlist'),
    watched: watchedItems?.length ?? summaryCount('watched'),
    collections: lists ? collections.length : undefined,
    favorites: favoriteCount,
  }

  const selectTab = (tab: LibraryTab) => {
    const next = new URLSearchParams(searchParams)
    next.delete('list')
    if (tab === 'continue') next.delete('tab')
    else next.set('tab', tab)
    setSearchParams(next, { replace: true })
  }

  const tabRefs = useRef<Partial<Record<LibraryTab, HTMLButtonElement | null>>>({})
  const onTabKeyDown = (event: KeyboardEvent) => {
    const index = TABS.findIndex((tab) => tab.key === activeTab)
    const step = { ArrowRight: index + 1, ArrowLeft: index - 1, Home: 0, End: TABS.length - 1 }[event.key]
    if (step === undefined) return
    event.preventDefault()
    const next = TABS[(step + TABS.length) % TABS.length].key
    selectTab(next)
    tabRefs.current[next]?.focus()
  }

  // The strip scrolls sideways on a phone; the open tab must be in view.
  // Counts arrive late and widen it, so they count as a move too.
  const countKey = Object.values(counts).join()
  useEffect(() => {
    tabRefs.current[activeTab]?.scrollIntoView({ block: 'nearest', inline: 'center', behavior: 'instant' })
  }, [activeTab, countKey])

  const handleCreateCollection = async (name: string) => {
    const created = await createUserList(name)
    setLists((prev) => [created, ...(prev ?? [])])
    setCreating(false)
  }

  const handleDeleteCollection = async (list: UserList) => {
    const key = `del-col:${list.id}`
    setBusyKey(key)
    setActionError('')
    try {
      await deleteUserList(list.id)
      setLists((prev) => (prev ?? []).filter((row) => row.id !== list.id))
      if (listId === list.id) selectTab('collections')
    } catch (err) {
      console.error('Koleksiyon silinemedi', err)
      setActionError(describeError(err, 'Koleksiyon silinemedi.'))
    } finally {
      setBusyKey(null)
      setPendingDelete(null)
    }
  }

  const handleRemoveContinue = async (item: ProgressItem) => {
    const key = `cw:${item.media_id}`
    setBusyKey(key)
    setActionError('')
    try {
      await deleteProgress(item.media_id)
      setContinueItems((prev) => (prev ?? []).filter((row) => row.media_id !== item.media_id))
    } catch (err) {
      console.error('İlerleme silinemedi', err)
      setActionError(describeError(err, 'İçerik devam et listesinden çıkarılamadı.'))
    } finally {
      setBusyKey(null)
    }
  }

  const handleRemoveListItem = async (listRef: 'watchlist' | 'watched' | number, mediaId: string) => {
    const key = `list:${listRef}:${mediaId}`
    setBusyKey(key)
    setActionError('')
    try {
      await removeUserListItem(listRef, mediaId)
      const without = (rows: UserListItem[] | null) => (rows ?? []).filter((row) => row.media_id !== mediaId)
      if (listRef === 'watchlist') setWatchlistItems(without)
      else if (listRef === 'watched') setWatchedItems(without)
      else {
        setCollectionItems(without)
        setLists((prev) =>
          (prev ?? []).map((row) => (row.id === listRef ? { ...row, item_count: Math.max(0, row.item_count - 1) } : row)),
        )
      }
    } catch (err) {
      console.error('Liste öğesi kaldırılamadı', err)
      setActionError(describeError(err, 'İçerik listeden çıkarılamadı.'))
    } finally {
      setBusyKey(null)
    }
  }

  const renderTab = (): ReactNode => {
    if (activeTab === 'favorites') return <FavoritesPage embedded onCount={setFavoriteCount} />

    if (activeTab === 'collections' && listId) {
      return (
        <CollectionView
          list={current}
          items={collectionItems}
          loading={collectionLoading}
          error={collectionError}
          busyKey={busyKey}
          onRetry={() => setCollectionAttempt((value) => value + 1)}
          onRemove={(mediaId) => void handleRemoveListItem(listId, mediaId)}
          onDelete={setPendingDelete}
        />
      )
    }

    if (loadedTab !== activeTab) return <TabSkeleton tab={activeTab} />

    if (error) {
      return (
        <EmptyState
          role="alert"
          title="Kütüphane açılamadı"
          description={error}
          action={<Button onClick={() => loadTab(activeTab)}>Tekrar dene</Button>}
        />
      )
    }

    if (activeTab === 'continue') {
      if (!continueItems?.length) {
        return (
          <EmptyState
            title="Yarım kalan bir şey yok"
            description="İzlemeye başladığın film ya da bölüm, kaldığın yerden sürdürebilmen için burada durur."
            action={<DiscoverLink>İzleyecek bir şey bul</DiscoverLink>}
          />
        )
      }
      return (
        <>
          <Ambient src={continueItems[0].backdrop || continueItems[0].poster} strength={0.3} />
          <div className="wide-grid">
            {continueItems.map((item) => (
              <ContinueWatchingCard
                key={`${item.media_id}:${item.season}:${item.episode}`}
                item={item}
                onRemove={(row) => void handleRemoveContinue(row)}
                removing={busyKey === `cw:${item.media_id}`}
              />
            ))}
          </div>
        </>
      )
    }

    if (activeTab === 'watchlist') {
      if (!watchlistItems?.length) {
        return (
          <EmptyState
            title="Daha sonra izle listen boş"
            description="Gözüne takılan bir şeyi sayfasından buraya ekleyebilir ya da Trakt, SIMKL ve MDBList’teki listelerini içe aktarabilirsin."
            action={
              <>
                <DiscoverLink>Listeni doldur</DiscoverLink>
                <SettingsButton>Liste içe aktar</SettingsButton>
              </>
            }
          />
        )
      }
      return (
        <ListItemsGrid
          items={watchlistItems}
          busyPrefix="list:watchlist:"
          busyKey={busyKey}
          removeLabel="daha sonra izle listesinden çıkar"
          onRemove={(mediaId) => void handleRemoveListItem('watchlist', mediaId)}
        />
      )
    }

    if (activeTab === 'watched') {
      if (!watchedItems?.length) {
        return (
          <EmptyState
            title="Henüz izlediğin bir şey yok"
            description="Bitirdiğin filmler kendiliğinden buraya düşer. Daha önce izlediklerini de sayfalarından işaretleyebilirsin."
            action={<DiscoverLink>Bu akşam ne izlesem</DiscoverLink>}
          />
        )
      }
      return (
        <ListItemsGrid
          items={watchedItems}
          busyPrefix="list:watched:"
          busyKey={busyKey}
          removeLabel="izlenenlerden çıkar"
          onRemove={(mediaId) => void handleRemoveListItem('watched', mediaId)}
        />
      )
    }

    if (collections.length === 0) {
      return (
        <EmptyState
          title="İlk koleksiyonunu kur"
          description="Bir akşamın, bir yönetmenin ya da bir ruh halinin filmlerini bir araya getir. Trakt ve MDBList listelerin de eşitlendiğinde burada görünür."
          action={
            <>
              <Button onClick={() => setCreating(true)}>Yeni koleksiyon</Button>
              <SettingsButton>Liste içe aktar</SettingsButton>
            </>
          }
        />
      )
    }

    return (
      <>
        <div className="mb-8">
          <Button variant="secondary" onClick={() => setCreating(true)}>
            <Plus className="-ml-1 mr-1.5 h-4 w-4" aria-hidden="true" />
            Yeni koleksiyon
          </Button>
        </div>
        <div className="grid grid-cols-2 gap-x-4 gap-y-10 md:grid-cols-[repeat(auto-fill,minmax(15rem,1fr))] md:gap-x-8 md:gap-y-12">
          {collections.map((list) => (
            <CollectionTile
              key={list.id}
              list={list}
              posters={posters[list.id]}
              to={`/library?tab=collections&list=${list.id}`}
              deleting={busyKey === `del-col:${list.id}`}
              onDelete={list.source === 'local' ? () => setPendingDelete(list) : undefined}
            />
          ))}
        </div>
      </>
    )
  }

  return (
    <div className="page">
      <div className="flex flex-wrap items-baseline justify-between gap-x-8 gap-y-1">
        <h1 className="page-title">Kütüphane</h1>
        <Link
          to="/settings"
          className="inline-flex min-h-11 items-center text-sm text-muted-foreground underline decoration-foreground/25 underline-offset-4 transition-colors hover:text-foreground"
        >
          <span className="max-md:hidden">Trakt, SIMKL ve MDBList eşitlemesi</span>
          <span className="md:hidden">Liste eşitlemesi</span>
        </Link>
      </div>

      <div
        role="tablist"
        aria-label="Kütüphane bölümleri"
        className="no-scrollbar -mx-[var(--gutter)] mb-8 mt-3 flex gap-6 overflow-x-auto px-[var(--gutter)] md:gap-8"
      >
        {TABS.map((tab) => {
          const active = activeTab === tab.key
          return (
            <button
              key={tab.key}
              ref={(node) => {
                tabRefs.current[tab.key] = node
              }}
              type="button"
              role="tab"
              id={tabId(tab.key)}
              aria-selected={active}
              aria-controls={PANEL_ID}
              tabIndex={active ? 0 : -1}
              onClick={() => selectTab(tab.key)}
              onKeyDown={onTabKeyDown}
              className={wordTab(active, 'focus-visible:-outline-offset-2')}
            >
              {tab.label}{' '}
              {counts[tab.key] !== undefined && (
                <span className="font-sans text-sm font-medium tabular-nums text-muted-foreground">{counts[tab.key]}</span>
              )}
            </button>
          )
        })}
      </div>

      {actionError && (
        <p className="mb-5 text-sm text-destructive" role="alert">
          {actionError}
        </p>
      )}

      <div role="tabpanel" id={PANEL_ID} aria-labelledby={tabId(activeTab)}>
        {renderTab()}
      </div>

      <CreateCollectionDialog open={creating} onClose={() => setCreating(false)} onCreate={handleCreateCollection} />

      <Dialog open={Boolean(pendingDelete)} onOpenChange={(open) => !open && setPendingDelete(null)}>
        <DialogHeader>
          <DialogTitle>Koleksiyon silinsin mi?</DialogTitle>
          <DialogDescription>
            {pendingDelete?.name} ve içindeki liste silinecek. Filmler arşivde kalır, bu işlem geri alınamaz.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setPendingDelete(null)} disabled={busyKey !== null}>
            Vazgeç
          </Button>
          <Button
            variant="destructive"
            disabled={busyKey !== null}
            onClick={() => pendingDelete && void handleDeleteCollection(pendingDelete)}
          >
            {busyKey !== null ? 'Siliniyor' : 'Koleksiyonu sil'}
          </Button>
        </DialogFooter>
      </Dialog>
    </div>
  )
}

