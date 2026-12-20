import { useState } from 'react'
import { Bookmark, CircleCheck, Heart } from 'lucide-react'
import { cn } from '../../lib/utils'
import { Button } from '../ui/button'
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/dialog'
import CollectionMenu from './CollectionMenu'
import type { TitleLibrary } from './useTitleLibrary'

const ITEM =
  'flex min-h-[3.25rem] flex-col items-center justify-center gap-1 rounded-[1.25rem] px-1.5 py-2 text-center text-2xs font-medium leading-tight transition-colors hover:bg-foreground/10 disabled:opacity-50 md:flex-row md:gap-2 md:rounded-full md:px-4 md:py-0 md:text-left md:text-sm'

/** One strip, four marks: what this title is to you. */
export default function LibraryActions({
  library,
  className,
}: {
  library: TitleLibrary
  className?: string
}) {
  // A series is hundreds of marks at once, so it asks first; a film is one mark and does not.
  const [confirming, setConfirming] = useState(false)
  const unmarking = library.isWatched
  const confirm = () => {
    setConfirming(false)
    void library.markWatched({ action: unmarking ? 'unmark' : 'mark', scope: 'show' })
  }

  return (
    <>
      <div
        className={cn(
          'relative grid grid-cols-4 rounded-[1.75rem] bg-foreground/[0.08] md:inline-flex md:rounded-full',
          className,
        )}
      >
        <button
          type="button"
          onClick={() => void library.toggleFavorite()}
          disabled={library.favLoading}
          aria-pressed={library.isFavorite}
          aria-label={library.isFavorite ? 'Favorilerden kaldır' : 'Favorilere ekle'}
          className={ITEM}
        >
          <Heart
            className={cn('h-5 w-5', library.isFavorite && 'fill-velvet text-velvet')}
            aria-hidden="true"
          />
          <span>Favori</span>
        </button>

        <button
          type="button"
          onClick={() => void library.toggleWatchlist()}
          disabled={library.busy === 'watchlist'}
          aria-pressed={library.inWatchlist}
          className={cn(ITEM, library.inWatchlist && 'text-primary')}
        >
          <Bookmark className={cn('h-5 w-5', library.inWatchlist && 'fill-current')} aria-hidden="true" />
          <span>Daha sonra izle</span>
        </button>

        <button
          type="button"
          onClick={() => (library.isSeries ? setConfirming(true) : void library.toggleWatched())}
          disabled={library.busy === 'watched'}
            aria-pressed={library.isWatched}
          className={cn(ITEM, library.isWatched && 'text-primary')}
        >
          <CircleCheck
            className={cn('h-5 w-5', library.isWatched && 'fill-primary text-primary-foreground')}
            aria-hidden="true"
          />
          <span>İzlendi</span>
        </button>

        <CollectionMenu library={library} buttonClassName={ITEM} />
      </div>

      <Dialog open={confirming} onOpenChange={setConfirming}>
        <DialogHeader>
          <DialogTitle>
            {unmarking ? 'İzlendi işareti kaldırılsın mı?' : 'Tüm bölümler izlendi olsun mu?'}
          </DialogTitle>
          <DialogDescription>
            {unmarking
              ? 'Bu dizideki tüm bölümlerin izlendi işareti kaldırılacak.'
              : 'Yayınlanmış tüm bölümler izlendi olarak işaretlenecek. Sonra bölüm bölüm geri alabilirsin.'}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setConfirming(false)}>
            Vazgeç
          </Button>
          <Button onClick={confirm}>{unmarking ? 'İzlenmedi yap' : 'Tümünü işaretle'}</Button>
        </DialogFooter>
      </Dialog>
    </>
  )
}
