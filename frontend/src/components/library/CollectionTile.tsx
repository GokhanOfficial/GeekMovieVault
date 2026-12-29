import { Link } from 'react-router-dom'
import { Trash2 } from 'lucide-react'
import type { UserList } from '../../api/tracking'
import { tmdbSize } from '../../lib/image'
import { useT, type Translate } from '../../i18n'
import CardImage from '../media/CardImage'

const SERVICE_NAMES: Record<Exclude<UserList['source'], 'local'>, string> = {
  trakt: 'Trakt',
  simkl: 'SIMKL',
  mdblist: 'MDBList',
}

/** Where a list lives. */
export function sourceLabel(source: UserList['source'], t: Translate): string {
  return source === 'local' ? t('library.localSource') : (SERVICE_NAMES[source] ?? source)
}

/** Back to front: each print behind is smaller and set further right. */
const STACK = [
  'left-[46%] top-[12%] h-[76%] brightness-[0.6]',
  'left-[26%] top-[6%] h-[88%] brightness-[0.8]',
  'left-0 top-0 h-full',
]

/** A collection as a small stack of prints: the first three posters in it. */
export default function CollectionTile({
  list,
  posters,
  to,
  onDelete,
  deleting,
}: {
  list: UserList
  /** Undefined while unknown; the stack then shows blank prints. */
  posters?: string[]
  to: string
  onDelete?: () => void
  deleting?: boolean
}) {
  const t = useT()
  const empty = list.item_count === 0
  const prints = STACK.map((place, index) => ({
    place,
    src: empty ? undefined : posters?.[STACK.length - 1 - index],
  }))

  return (
    <div className="group relative">
      <Link to={to} className="group/link block focus-visible:outline-none" aria-label={t('library.collection.tileLabel', { name: list.name, count: list.item_count })}>
        <div className="relative aspect-[11/10]">
          {prints.map(({ place, src }) => (
            <div
              key={place}
              className={`absolute aspect-poster overflow-hidden rounded-art bg-secondary shadow-[0_0_0_1px_hsl(var(--background)),0_8px_24px_-8px_rgb(0_0_0/0.6)] ${place}`}
            >
              {src && (
                <CardImage
                  src={tmdbSize(src, 'w342')}
                  alt=""
                  width={342}
                  height={513}
                  className="h-full w-full object-cover"
                />
              )}
              <div className="absolute inset-0 rounded-art shadow-[inset_0_0_0_1px_hsl(var(--foreground)/0.1)]" />
            </div>
          ))}
          <div className="pointer-events-none absolute left-0 top-0 aspect-poster h-full rounded-art group-focus-visible/link:shadow-[inset_0_0_0_3px_hsl(var(--ring)),inset_0_0_0_5px_hsl(var(--background))]" />
        </div>
        <div className="pt-3 font-display text-2xl font-bold leading-none transition-colors group-hover:text-primary group-focus-visible/link:text-primary">
          <span className="line-clamp-2 pb-px">{list.name}</span>
        </div>
        <div className="mt-1.5 flex gap-2 text-sm text-muted-foreground">
          <span>{empty ? t('library.collection.emptyTile') : t('library.collection.itemCount', { count: list.item_count })}</span>
          <span>{sourceLabel(list.source, t)}</span>
        </div>
      </Link>
      {onDelete && (
        <button
          type="button"
          onClick={onDelete}
          disabled={deleting}
          aria-label={t('library.collection.deleteNamed', { name: list.name })}
          className="absolute -bottom-[11px] right-0 flex h-11 w-11 items-center justify-center rounded-full text-muted-foreground transition hover:bg-foreground/10 hover:text-destructive focus-visible:opacity-100 disabled:opacity-50 md:opacity-0 md:group-focus-within:opacity-100 md:group-hover:opacity-100 [@media(hover:none)]:opacity-100"
        >
          <Trash2 className="h-4 w-4" aria-hidden="true" />
        </button>
      )}
    </div>
  )
}
