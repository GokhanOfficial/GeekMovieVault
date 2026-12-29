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
  listName,
  type LibraryTab,
} from '../components/library/LibraryViews'
import { useCollectionPosters } from '../components/library/useCollectionPosters'
import { ContinueWatchingCard } from '../components/media/ContinueWatchingRow'
import { Button } from '../components/ui/button'
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../components/ui/dialog'
import { EmptyState } from '../components/ui/empty-state'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useRevalidateOnFocus } from '../hooks/useRevalidateOnFocus'
import { describeError } from '../lib/apiError'
import FavoritesPage from './FavoritesPage'
import { useT } from '../i18n'

const TABS: readonly LibraryTab[] = ['continue', 'watchlist', 'watched', 'collections', 'favorites']

const PANEL_ID = 'library-panel'
type ActionErrorKey = `library.errors.${'collectionDelete' | 'removeContinue' | 'removeItem'}`
const tabId = (key: LibraryTab) => `library-tab-${key}`

function toLibraryTab(value: string | null): LibraryTab {
  return TABS.find((tab) => tab === value) ?? 'continue'
}

/** `?list=` names an open collection; anything but a positive integer is no list. */
function toListId(value: string | null): number {
  const id = Number(value)
  return Number.isInteger(id) && id > 0 ? id : 0
}

export default function LibraryPage() {
  const t = useT()
  useDocumentTitle(t('library.title'))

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
  const [collectionError, setCollectionError] = useState<{ err: unknown } | null>(null)
  const [collectionAttempt, setCollectionAttempt] = useState(0)

  /** The tab whose data is on screen; anything else is still loading. */
  const [loadedTab, setLoadedTab] = useState<LibraryTab | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  const [actionError, setActionError] = useState<{ err: unknown; key: ActionErrorKey } | null>(null)
  const [busyKey, setBusyKey] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [pendingDelete, setPendingDelete] = useState<UserList | null>(null)

  const controllerRef = useRef<AbortController | null>(null)
  const collectionControllerRef = useRef<AbortController | null>(null)
  const listsControllerRef = useRef<AbortController | null>(null)
  const tabSeqRef = useRef(0)
  const collectionSeqRef = useRef(0)
  const listsSeqRef = useRef(0)

  const invalidateReads = useCallback(() => {
    tabSeqRef.current += 1
    collectionSeqRef.current += 1
    listsSeqRef.current += 1
    controllerRef.current?.abort()
    controllerRef.current = null
    collectionControllerRef.current?.abort()
    collectionControllerRef.current = null
    listsControllerRef.current?.abort()
    listsControllerRef.current = null
  }, [])

  const refreshListsSummary = useCallback(() => {
    listsControllerRef.current?.abort()
    const controller = new AbortController()
    listsControllerRef.current = controller
    const seq = ++listsSeqRef.current
    getUserLists(controller.signal, { background: true })
      .then((all) => {
        if (!controller.signal.aborted && listsControllerRef.current === controller && listsSeqRef.current === seq) {
          setLists(all)
        }
      })
      .catch(() => undefined)
  }, [])

  const loadTab = useCallback((tab: LibraryTab, options: { silent?: boolean } = {}) => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    const seq = ++tabSeqRef.current
    const silent = Boolean(options.silent)
    if (!silent) {
      setLoadedTab(null)
      setLoadFailed(false)
      setActionError(null)
    }

    const isCurrent = () =>
      !controller.signal.aborted && controllerRef.current === controller && tabSeqRef.current === seq

    const reqOpts = silent ? { background: true } : undefined
    const run = async () => {
      if (tab === 'continue') {
        const items = await getContinueWatching(50, controller.signal, reqOpts)
        if (isCurrent()) setContinueItems(items)
      } else if (tab === 'watchlist') {
        const res = await getUserListItems('watchlist', controller.signal, reqOpts)
        if (isCurrent()) setWatchlistItems(res.items)
      } else if (tab === 'watched') {
        const res = await getUserListItems('watched', controller.signal, reqOpts)
        if (isCurrent()) setWatchedItems(res.items)
      } else if (tab === 'collections') {
        const all = await getUserLists(controller.signal, reqOpts)
        if (isCurrent()) setLists(all)
      }
      // Favourites load themselves; see FavoritesPage.
    }

    run()
      .catch((err) => {
        if (!isCurrent()) return
        console.error('Kütüphane sekmesi yüklenemedi', err)
        if (!silent) setLoadFailed(true)
      })
      .finally(() => {
        if (isCurrent()) setLoadedTab(tab)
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
    listsControllerRef.current = controller
    const seq = ++listsSeqRef.current
    getUserLists(controller.signal, { background: true })
      .then((all) => {
        if (!controller.signal.aborted && listsControllerRef.current === controller && listsSeqRef.current === seq) {
          setLists((prev) => prev ?? all)
        }
      })
      .catch(() => undefined)
    return () => controller.abort()
  }, [])

  const loadCollection = useCallback((id: number, options: { silent?: boolean } = {}) => {
    collectionControllerRef.current?.abort()
    const controller = new AbortController()
    collectionControllerRef.current = controller
    const seq = ++collectionSeqRef.current
    const silent = Boolean(options.silent)
    if (!silent) {
      setOpenList(null)
      setCollectionItems([])
      setCollectionLoading(true)
      setCollectionError(null)
      setActionError(null)
    }
    const isCurrent = () =>
      !controller.signal.aborted && collectionControllerRef.current === controller && collectionSeqRef.current === seq
    getUserListItems(id, controller.signal, silent ? { background: true } : undefined)
      .then((res) => {
        if (!isCurrent()) return
        setCollectionItems(res.items)
        setOpenList(res.list)
      })
      .catch((err) => {
        if (!isCurrent()) return
        console.error('Koleksiyon içeriği yüklenemedi', err)
        if (!silent) setCollectionError({ err })
      })
      .finally(() => {
        if (isCurrent()) {
          setCollectionLoading(false)
        }
      })
  }, [])

  useEffect(() => {
    if (!listId) {
      collectionControllerRef.current?.abort()
      setOpenList(null)
      setCollectionItems([])
      return
    }
    loadCollection(listId)
    return () => collectionControllerRef.current?.abort()
  }, [listId, collectionAttempt, loadCollection])

  const initialLoading =
    activeTab === 'collections' && listId
      ? collectionLoading
      : activeTab !== 'favorites' && loadedTab !== activeTab

  useRevalidateOnFocus(
    () => {
      if (activeTab === 'favorites') return
      if (activeTab === 'collections' && listId) {
        loadCollection(listId, { silent: true })
        refreshListsSummary()
        return
      }
      loadTab(activeTab, { silent: true })
      if (activeTab !== 'collections') refreshListsSummary()
    },
    { enabled: activeTab !== 'favorites' && !initialLoading && busyKey === null },
  )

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
    const index = TABS.indexOf(activeTab)
    const step = { ArrowRight: index + 1, ArrowLeft: index - 1, Home: 0, End: TABS.length - 1 }[event.key]
    if (step === undefined) return
    event.preventDefault()
    const next = TABS[(step + TABS.length) % TABS.length]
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
    invalidateReads()
    const created = await createUserList(name)
    invalidateReads()
    setLists((prev) => [created, ...(prev ?? [])])
    setCreating(false)
  }

  const handleDeleteCollection = async (list: UserList) => {
    const key = `del-col:${list.id}`
    setBusyKey(key)
    setActionError(null)
    invalidateReads()
    try {
      await deleteUserList(list.id)
      invalidateReads()
      setLists((prev) => (prev ?? []).filter((row) => row.id !== list.id))
      if (listId === list.id) selectTab('collections')
    } catch (err) {
      console.error('Koleksiyon silinemedi', err)
      setActionError({ err, key: 'library.errors.collectionDelete' })
    } finally {
      setBusyKey(null)
      setPendingDelete(null)
    }
  }

  const handleRemoveContinue = async (item: ProgressItem) => {
    const key = `cw:${item.media_id}`
    setBusyKey(key)
    setActionError(null)
    invalidateReads()
    try {
      await deleteProgress(item.media_id)
      invalidateReads()
      setContinueItems((prev) => (prev ?? []).filter((row) => row.media_id !== item.media_id))
    } catch (err) {
      console.error('İlerleme silinemedi', err)
      setActionError({ err, key: 'library.errors.removeContinue' })
    } finally {
      setBusyKey(null)
    }
  }

  const handleRemoveListItem = async (listRef: 'watchlist' | 'watched' | number, mediaId: string) => {
    const key = `list:${listRef}:${mediaId}`
    setBusyKey(key)
    setActionError(null)
    invalidateReads()
    try {
      await removeUserListItem(listRef, mediaId)
      invalidateReads()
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
      setActionError({ err, key: 'library.errors.removeItem' })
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
          error={collectionError ? describeError(collectionError.err, t('library.errors.collectionLoad')) : ''}
          busyKey={busyKey}
          onRetry={() => setCollectionAttempt((value) => value + 1)}
          onRemove={(mediaId) => void handleRemoveListItem(listId, mediaId)}
          onDelete={setPendingDelete}
        />
      )
    }

    if (loadedTab !== activeTab) return <TabSkeleton tab={activeTab} />

    if (loadFailed) {
      return (
        <EmptyState
          role="alert"
          title={t('library.errors.heading')}
          description={t('library.errors.load')}
          action={<Button onClick={() => loadTab(activeTab)}>{t('common.retry')}</Button>}
        />
      )
    }

    if (activeTab === 'continue') {
      if (!continueItems?.length) {
        return (
          <EmptyState
            title={t('library.empty.continueTitle')}
            description={t('library.empty.continueText')}
            action={<DiscoverLink>{t('library.empty.continueAction')}</DiscoverLink>}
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
            title={t('library.empty.watchlistTitle')}
            description={t('library.empty.watchlistText')}
            action={
              <>
                <DiscoverLink>{t('library.empty.watchlistAction')}</DiscoverLink>
                <SettingsButton>{t('library.empty.importAction')}</SettingsButton>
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
          removeLabel={(title) => t('library.remove.watchlist', { title })}
          onRemove={(mediaId) => void handleRemoveListItem('watchlist', mediaId)}
        />
      )
    }

    if (activeTab === 'watched') {
      if (!watchedItems?.length) {
        return (
          <EmptyState
            title={t('library.empty.watchedTitle')}
            description={t('library.empty.watchedText')}
            action={<DiscoverLink>{t('library.empty.watchedAction')}</DiscoverLink>}
          />
        )
      }
      return (
        <ListItemsGrid
          items={watchedItems}
          busyPrefix="list:watched:"
          busyKey={busyKey}
          removeLabel={(title) => t('library.remove.watched', { title })}
          onRemove={(mediaId) => void handleRemoveListItem('watched', mediaId)}
        />
      )
    }

    if (collections.length === 0) {
      return (
        <EmptyState
          title={t('library.empty.collectionsTitle')}
          description={t('library.empty.collectionsText')}
          action={
            <>
              <Button onClick={() => setCreating(true)}>{t('library.collection.new')}</Button>
              <SettingsButton>{t('library.empty.importAction')}</SettingsButton>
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
            {t('library.collection.new')}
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
        <h1 className="page-title">{t('library.title')}</h1>
        <Link
          to="/settings"
          className="inline-flex min-h-11 items-center text-sm text-muted-foreground underline decoration-foreground/25 underline-offset-4 transition-colors hover:text-foreground"
        >
          <span className="max-md:hidden">{t('library.syncLink')}</span>
          <span className="md:hidden">{t('library.syncLinkShort')}</span>
        </Link>
      </div>

      <div
        role="tablist"
        aria-label={t('library.tabsLabel')}
        className="no-scrollbar -mx-[var(--gutter)] mb-8 mt-3 flex gap-6 overflow-x-auto px-[var(--gutter)] md:gap-8"
      >
        {TABS.map((tab) => {
          const active = activeTab === tab
          return (
            <button
              key={tab}
              ref={(node) => {
                tabRefs.current[tab] = node
              }}
              type="button"
              role="tab"
              id={tabId(tab)}
              aria-selected={active}
              aria-controls={PANEL_ID}
              tabIndex={active ? 0 : -1}
              onClick={() => selectTab(tab)}
              onKeyDown={onTabKeyDown}
              className={wordTab(active, 'focus-visible:-outline-offset-2')}
            >
              {t(`library.tabs.${tab}`)}{' '}
              {counts[tab] !== undefined && (
                <span className="font-sans text-sm font-medium tabular-nums text-muted-foreground">{counts[tab]}</span>
              )}
            </button>
          )
        })}
      </div>

      {actionError && (
        <p className="mb-5 text-sm text-destructive" role="alert">
          {describeError(actionError.err, t(actionError.key))}
        </p>
      )}

      <div role="tabpanel" id={PANEL_ID} aria-labelledby={tabId(activeTab)}>
        {renderTab()}
      </div>

      <CreateCollectionDialog open={creating} onClose={() => setCreating(false)} onCreate={handleCreateCollection} />

      <Dialog open={Boolean(pendingDelete)} onOpenChange={(open) => !open && setPendingDelete(null)}>
        <DialogHeader>
          <DialogTitle>{t('library.collection.deleteTitle')}</DialogTitle>
          <DialogDescription>
            {t('library.collection.deleteText', { name: pendingDelete ? listName(pendingDelete, t) : '' })}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setPendingDelete(null)} disabled={busyKey !== null}>
            {t('common.cancel')}
          </Button>
          <Button
            variant="destructive"
            disabled={busyKey !== null}
            onClick={() => pendingDelete && void handleDeleteCollection(pendingDelete)}
          >
            {busyKey !== null ? t('library.collection.deleting') : t('library.collection.delete')}
          </Button>
        </DialogFooter>
      </Dialog>
    </div>
  )
}

