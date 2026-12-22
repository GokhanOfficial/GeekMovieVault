import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { ChevronLeft, Trash2 } from 'lucide-react'
import type { MediaItem } from '../../api/media'
import type { UserList, UserListItem } from '../../api/tracking'
import PosterGridSkeleton from '../browse/PosterGridSkeleton'
import Ambient from '../layout/Ambient'
import { sourceLabel } from './CollectionTile'
import RemoveButton from './RemoveButton'
import MediaCard, { RatingBadge, TypeBadge } from '../media/MediaCard'
import { Button } from '../ui/button'
import { Dialog, DialogFooter, DialogHeader, DialogTitle } from '../ui/dialog'
import { EmptyState } from '../ui/empty-state'
import { Input } from '../ui/input'
import { Skeleton } from '../ui/skeleton'
import { describeError } from '../../lib/apiError'
import { useT, type Translate } from '../../i18n'

export type LibraryTab = 'continue' | 'watchlist' | 'watched' | 'collections' | 'favorites'

/** The built-in lists are stored under Turkish names; theirs follow the UI language. */
export function listName(list: UserList, t: Translate): string {
  if (list.source === 'local' && (list.slug === 'watchlist' || list.slug === 'watched')) {
    return t(`library.defaultList.${list.slug}`)
  }
  return list.name
}

export function listItemToMediaItem(item: UserListItem): MediaItem {
  return {
    id: item.media_id,
    title: item.title || item.media_id,
    type: item.media_type,
    year: item.year || '',
    poster: item.poster || '',
    backdrop: '',
    overview: '',
    vote_average: item.vote_average || 0,
    release_date: '',
    original_title: '',
    genre_ids: [],
    genres: [],
    runtime: 0,
  }
}

const PILL = 'inline-flex min-h-11 items-center rounded-full px-5 text-sm font-semibold transition-colors'

export function DiscoverLink({ children }: { children: ReactNode }) {
  return (
    <Link to="/discover" className={`${PILL} bg-primary text-primary-foreground hover:bg-[hsl(37_100%_79%)]`}>
      {children}
    </Link>
  )
}

export function SettingsButton({ children }: { children: ReactNode }) {
  return (
    <Link to="/settings" className={`${PILL} bg-foreground/10 hover:bg-foreground/[0.17]`}>
      {children}
    </Link>
  )
}

export function TabSkeleton({ tab }: { tab: LibraryTab }) {
  if (tab === 'continue') {
    return (
      <div className="wide-grid" aria-busy="true">
        {Array.from({ length: 8 }, (_, index) => (
          <div key={index}>
            <Skeleton className="aspect-backdrop w-full" />
            <Skeleton className="mt-3 h-4 w-2/3" />
            <Skeleton className="mt-2 h-3.5 w-1/3" />
          </div>
        ))}
      </div>
    )
  }
  if (tab === 'collections') {
    return (
      <div
        className="grid grid-cols-2 gap-x-4 gap-y-10 md:grid-cols-[repeat(auto-fill,minmax(15rem,1fr))] md:gap-x-8"
        aria-busy="true"
      >
        {Array.from({ length: 4 }, (_, index) => (
          <div key={index}>
            <Skeleton className="aspect-[11/10] w-full" />
            <Skeleton className="mt-3 h-5 w-2/3" />
          </div>
        ))}
      </div>
    )
  }
  return <PosterGridSkeleton count={14} />
}

/** One open collection: its own heading, and the way back to the shelf. */
export function CollectionView({
  list,
  items,
  loading,
  error,
  busyKey,
  onRetry,
  onRemove,
  onDelete,
}: {
  list: UserList | null
  items: UserListItem[]
  loading: boolean
  error: string
  busyKey: string | null
  onRetry: () => void
  onRemove: (mediaId: string) => void
  onDelete: (list: UserList) => void
}) {
  const t = useT()
  const local = list?.source === 'local'
  return (
    <>
      <Link
        to="/library?tab=collections"
        className="-ml-1 inline-flex min-h-11 items-center gap-1 text-sm font-semibold text-foreground/75 transition-colors hover:text-foreground"
      >
        <ChevronLeft className="h-4 w-4" aria-hidden="true" />
        {t('library.collection.all')}
      </Link>

      {list && (
        <div className="mb-6 mt-1 flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
          <div>
            <h2 className="display-title text-5xl">{listName(list, t)}</h2>
            {!loading && !error && (
              <p className="mt-2 flex gap-3 text-sm text-muted-foreground">
                <span>{t('library.collection.itemCount', { count: items.length })}</span>
                <span>{sourceLabel(list.source, t)}</span>
              </p>
            )}
          </div>
          {local && (
            <Button variant="ghost" className="-mr-5 text-muted-foreground max-md:-ml-5" onClick={() => onDelete(list)}>
              <Trash2 className="mr-2 h-4 w-4" aria-hidden="true" />
              {t('library.collection.delete')}
            </Button>
          )}
        </div>
      )}

      {loading ? (
        <PosterGridSkeleton count={7} />
      ) : error ? (
        <EmptyState
          role="alert"
          title={t('library.collection.openFailed')}
          description={error}
          action={<Button onClick={onRetry}>{t('common.retry')}</Button>}
        />
      ) : items.length === 0 ? (
        <EmptyState
          title={t('library.collection.emptyTitle')}
          description={t('library.collection.emptyText')}
          action={<DiscoverLink>{t('library.collection.emptyAction')}</DiscoverLink>}
        />
      ) : (
        <ListItemsGrid
          items={items}
          busyPrefix={`list:${list?.id}:`}
          busyKey={busyKey}
          removeLabel={(title) => t('library.remove.collection', { title, name: list ? listName(list, t) : '' })}
          // A synced list belongs to its service: removing a row here would
          // only come back with the next sync.
          onRemove={local ? onRemove : undefined}
        />
      )}
    </>
  )
}

export function ListItemsGrid({
  items,
  busyPrefix,
  busyKey,
  removeLabel,
  onRemove,
}: {
  items: UserListItem[]
  busyPrefix: string
  busyKey: string | null
  /** The remove button's accessible name for one title. */
  removeLabel: (title: string) => string
  onRemove?: (mediaId: string) => void
}) {
  return (
    <>
      <Ambient src={items[0]?.poster} strength={0.28} />
      <div className="poster-grid">
        {items.map((row) => {
          const media = listItemToMediaItem(row)
          return (
            <MediaCard
              key={row.media_id}
              item={media}
              badge={
                <>
                  <TypeBadge type={media.type} />
                  <RatingBadge value={media.vote_average} />
                </>
              }
              actions={
                onRemove && (
                  <RemoveButton
                    label={removeLabel(media.title)}
                    disabled={busyKey === `${busyPrefix}${row.media_id}`}
                    onClick={() => onRemove(row.media_id)}
                  />
                )
              }
            />
          )
        })}
      </div>
    </>
  )
}

export function CreateCollectionDialog({
  open,
  onClose,
  onCreate,
}: {
  open: boolean
  onClose: () => void
  onCreate: (name: string) => Promise<void>
}) {
  const t = useT()
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<{ err: unknown } | null>(null)
  const error = failure ? describeError(failure.err, t('library.errors.collectionCreate')) : ''
  const inputRef = useRef<HTMLInputElement>(null)

  // Runs after the dialog's own effect, which focuses its panel.
  useEffect(() => {
    if (!open) return
    setName('')
    setFailure(null)
    inputRef.current?.focus()
  }, [open])

  const submit = async (event: React.FormEvent) => {
    event.preventDefault()
    const trimmed = name.trim()
    if (!trimmed || busy) return
    setBusy(true)
    setFailure(null)
    try {
      await onCreate(trimmed)
    } catch (err) {
      console.error('Koleksiyon oluşturulamadı', err)
      setFailure({ err })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <form onSubmit={(event) => void submit(event)}>
        <DialogHeader>
          <DialogTitle>{t('library.collection.new')}</DialogTitle>
        </DialogHeader>
        <label htmlFor="new-collection-name" className="mb-1.5 mt-5 block text-sm text-muted-foreground">
          {t('library.collection.nameLabel')}
        </label>
        <Input
          ref={inputRef}
          id="new-collection-name"
          placeholder={t('library.collection.namePlaceholder')}
          value={name}
          onChange={(event) => setName(event.target.value)}
          aria-invalid={Boolean(error)}
          disabled={busy}
        />
        {error && (
          <p className="mt-2 text-sm text-destructive" role="alert">
            {error}
          </p>
        )}
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={onClose} disabled={busy}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" disabled={busy || !name.trim()}>
            {busy ? t('library.collection.creating') : t('library.collection.create')}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  )
}
