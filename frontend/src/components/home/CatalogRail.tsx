import { useCallback, useEffect, useRef, useState } from 'react'
import { Search } from 'lucide-react'
import type { AddonCatalogMeta, Genre } from '../../api/media'
import { useT } from '../../i18n'
import { catalogKey } from './catalogGroups'
import CatalogPicker from './CatalogPicker'
import { stripEmoji } from './text'

/** Past this the rail stops being a glance; the picker has the rest. */
const RAIL_LIMIT = 24

interface CatalogRailProps {
  catalogs: AddonCatalogMeta[]
  genres: Genre[]
  selected: AddonCatalogMeta | null
  onSelect: (cat: AddonCatalogMeta | null) => void
}

/** Dozens of catalogues on one line, and the whole index one tap away. */
export default function CatalogRail({ catalogs, genres, selected, onSelect }: CatalogRailProps) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const railRef = useRef<HTMLUListElement>(null)
  const close = useCallback(() => setOpen(false), [])
  const selectedKey = selected ? catalogKey(selected) : ''

  const head = catalogs.slice(0, RAIL_LIMIT)
  // A catalogue chosen in the picker has to be visible here as the choice.
  const visible = selected && !head.some((cat) => catalogKey(cat) === selectedKey) ? [selected, ...head] : head

  useEffect(() => {
    if (!selectedKey) return
    railRef.current?.querySelector('[aria-pressed="true"]')?.scrollIntoView({ block: 'nearest', inline: 'center' })
  }, [selectedKey])

  return (
    <section aria-label={t('home.catalogs.title')} className="flex items-center pl-[var(--gutter)]">
      <button
        type="button"
        onClick={() => setOpen(true)}
        aria-haspopup="dialog"
        aria-label={t('home.catalogs.all')}
        className="chip min-h-11 shrink-0 bg-transparent shadow-[inset_0_0_0_1px_hsl(var(--foreground)/0.25)]"
      >
        <Search className="h-4 w-4" aria-hidden="true" />
        {t('home.catalogs.title')}
      </button>
      <ul
        ref={railRef}
        className="no-scrollbar flex min-w-0 flex-1 gap-2 overflow-x-auto overscroll-x-contain py-1 pl-2 pr-[var(--gutter)] [mask-image:linear-gradient(to_right,transparent,black_0.4rem,black_calc(100%-3rem),transparent)]"
      >
        {visible.map((cat) => {
          const active = catalogKey(cat) === selectedKey
          return (
            <li key={catalogKey(cat)} className="shrink-0">
              <button
                type="button"
                aria-pressed={active}
                onClick={() => onSelect(active ? null : cat)}
                className="chip min-h-11 whitespace-nowrap"
              >
                {stripEmoji(cat.name)}
              </button>
            </li>
          )
        })}
      </ul>
      {open && (
        <CatalogPicker
          catalogs={catalogs}
          genres={genres}
          selectedKey={selectedKey}
          onClose={close}
          onSelect={(cat) => {
            setOpen(false)
            onSelect(cat)
          }}
        />
      )}
    </section>
  )
}
