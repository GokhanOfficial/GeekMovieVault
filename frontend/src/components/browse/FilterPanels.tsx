import { useEffect, useState } from 'react'
import { Check, Star } from 'lucide-react'
import type { BrowseSort, Genre } from '../../api/media'
import { genreLabel } from '../../lib/genres'
import { cn } from '../../lib/utils'

export interface GenreGroup {
  group: string
  label: string
  entries: Genre[]
}

export function GenrePanel({
  groups,
  failed,
  selected,
  onToggle,
  onClear,
}: {
  groups: GenreGroup[]
  failed: boolean
  selected: string[]
  onToggle: (key: string) => void
  onClear: () => void
}) {
  if (failed) {
    return <p className="text-sm text-muted-foreground">Tür listesi yüklenemedi. Diğer filtreleri kullanabilirsin.</p>
  }
  if (groups.length === 0) return <p className="text-sm text-muted-foreground">Tür listesi yükleniyor</p>

  return (
    <>
      <div className="gap-x-6 sm:columns-2 lg:columns-4">
        {groups.map((group) => (
          // The heading is what is seen, the aria-label what is announced:
          // without it a group of toggles is entered and left with no name.
          <div key={group.group} role="group" aria-label={group.label} className="mb-4 break-inside-avoid md:mb-5">
            <h3 className="mb-1 text-xs text-muted-foreground">{group.label}</h3>
            <div className="flex flex-wrap gap-2 md:block">
              {group.entries.map((genre) => {
                const active = selected.includes(genre.key)
                const label = genreLabel(genre.key, genre.label_tr)
                return (
                  <button
                    key={genre.key}
                    type="button"
                    onClick={() => onToggle(genre.key)}
                    aria-pressed={active}
                    aria-label={`${label} türünü aç/kapat`}
                    className={cn(
                      'inline-flex min-h-11 items-center gap-2 rounded-full px-4 text-sm font-semibold transition-colors',
                      'md:-mx-2 md:flex md:min-h-9 md:w-[calc(100%+1rem)] md:rounded-md md:px-2 md:text-base md:font-medium',
                      active
                        ? 'bg-foreground text-background md:bg-transparent md:text-primary md:hover:bg-foreground/[0.07]'
                        : 'bg-foreground/[0.07] hover:bg-foreground/[0.14] md:bg-transparent md:hover:bg-foreground/[0.07]',
                    )}
                  >
                    {label}
                    {active && <Check className="h-4 w-4 shrink-0" aria-hidden="true" />}
                  </button>
                )
              })}
            </div>
          </div>
        ))}
      </div>
      <div className="flex min-h-11 items-center justify-between gap-4 text-sm">
        <span className="text-muted-foreground" aria-live="polite">
          {selected.length > 0 ? `${selected.length} tür seçili` : 'Birden fazla tür seçersen hepsini taşıyanlar listelenir.'}
        </span>
        <button
          type="button"
          onClick={onClear}
          disabled={selected.length === 0}
          className="min-h-11 shrink-0 rounded-full px-3 font-semibold hover:text-primary disabled:hidden"
        >
          Temizle
        </button>
      </div>
    </>
  )
}

export function ScorePanel({
  value,
  max,
  step,
  onChange,
}: {
  value: number
  max: number
  step: number
  onChange: (value: number) => void
}) {
  return (
    <>
      <label htmlFor="min-vote" className="text-sm text-muted-foreground max-md:sr-only">
        Minimum puan
      </label>
      <div className="mb-3 mt-1 flex min-h-12 items-baseline gap-2" aria-hidden="true">
        {value > 0 ? (
          <>
            <Star className="h-6 w-6 fill-primary text-primary" />
            <span className="font-display text-5xl font-bold leading-none tabular-nums">{value.toFixed(1)}</span>
            <span className="text-muted-foreground">ve üzeri</span>
          </>
        ) : (
          <span className="font-display text-5xl font-bold leading-none">Hepsi</span>
        )}
      </div>
      <input
        id="min-vote"
        data-autofocus
        type="range"
        min={0}
        max={max}
        step={step}
        value={value}
        onChange={(event) => onChange(Number(event.target.value))}
        className="w-full rounded-full"
        aria-valuetext={value > 0 ? `${value} ve üzeri` : 'Puan filtresi yok'}
      />
      <div className="mt-1 flex justify-between px-1 text-xs tabular-nums text-muted-foreground" aria-hidden="true">
        {[0, 2, 4, 6, 8, 10].map((tick) => (
          <span key={tick} className="w-4 text-center">{tick}</span>
        ))}
      </div>
      <p className="sr-only" aria-live="polite">
        {value > 0 ? `${value} ve üzeri` : 'Puan filtresi yok'}
      </p>
    </>
  )
}

/**
 * A year you type. A list of a hundred years is a long scroll on a desktop and a
 * longer wheel on a phone; four digits are neither. An unfinished or out-of-range
 * year is never sent, and leaving the field puts the applied one back.
 */
function YearField({
  id,
  label,
  placeholder,
  value,
  lower,
  upper,
  onCommit,
  initialFocus = false,
}: {
  id: string
  label: string
  placeholder: string
  value: number
  lower: number
  upper: number
  onCommit: (value: number) => void
  initialFocus?: boolean
}) {
  const applied = value > 0 ? String(value) : ''
  const [draft, setDraft] = useState(applied)
  useEffect(() => setDraft(applied), [applied])

  const year = Number(draft)
  const invalid = draft.length === 4 && (year < lower || year > upper)

  const change = (next: string) => {
    const digits = next.replace(/\D/g, '').slice(0, 4)
    setDraft(digits)
    if (digits === '') {
      if (value > 0) onCommit(0)
      return
    }
    const parsed = Number(digits)
    if (digits.length === 4 && parsed >= lower && parsed <= upper && parsed !== value) onCommit(parsed)
  }

  return (
    <div className="min-w-0 flex-1">
      <label htmlFor={id} className="block text-sm text-muted-foreground">
        {label}
      </label>
      <input
        id={id}
        type="text"
        inputMode="numeric"
        autoComplete="off"
        data-autofocus={initialFocus ? '' : undefined}
        value={draft}
        placeholder={placeholder}
        onChange={(event) => change(event.target.value)}
        onBlur={() => setDraft(applied)}
        aria-invalid={invalid || undefined}
        aria-describedby={invalid ? `${id}-hint` : undefined}
        className={cn(
          'w-full rounded-none border-b-2 border-input bg-transparent pb-1 pt-0.5 font-display text-5xl font-bold leading-none outline-none transition-colors',
          'placeholder:text-muted-foreground/60 hover:border-foreground/40 focus-visible:border-primary focus-visible:outline-none',
          invalid && 'border-destructive text-destructive focus-visible:border-destructive',
        )}
      />
      {invalid && (
        <p id={`${id}-hint`} role="status" className="mt-1 text-xs text-destructive">
          {lower} ile {upper} arasında olmalı
        </p>
      )}
    </div>
  )
}

/** "2010'lar", "90'lar": the vowel of the suffix follows the spoken number. */
const DECADES: Array<{ label: string; from: number }> = [
  { label: "2020'ler", from: 2020 },
  { label: "2010'lar", from: 2010 },
  { label: "2000'ler", from: 2000 },
  { label: "90'lar", from: 1990 },
  { label: "80'ler", from: 1980 },
  { label: "70'ler", from: 1970 },
]

export function YearPanel({
  min,
  max,
  options,
  onMin,
  onMax,
  onRange,
}: {
  min: number
  max: number
  options: number[]
  onMin: (value: number) => void
  onMax: (value: number) => void
  onRange: (min: number, max: number) => void
}) {
  const latest = options[0]
  const earliest = options[options.length - 1]
  return (
    <>
      <div className="flex items-start gap-4">
        <YearField
          id="year-min"
          label="En eski yıl"
          placeholder="İlk film"
          value={min}
          lower={earliest}
          upper={max > 0 ? max : latest}
          onCommit={onMin}
          initialFocus
        />
        <span className="pt-8 font-display text-4xl leading-none text-muted-foreground" aria-hidden="true">
          –
        </span>
        <YearField
          id="year-max"
          label="En yeni yıl"
          placeholder="Bugün"
          value={max}
          lower={min > 0 ? min : earliest}
          upper={latest}
          onCommit={onMax}
        />
      </div>

      <div className="mt-4 grid grid-cols-3 gap-2" role="group" aria-label="On yıla göre">
        {DECADES.map((decade) => {
          const to = Math.min(decade.from + 9, latest)
          const active = min === decade.from && max === to
          return (
            <button
              key={decade.from}
              type="button"
              aria-pressed={active}
              onClick={() => (active ? onRange(0, 0) : onRange(decade.from, to))}
              className="chip justify-center px-2 max-md:min-h-11"
            >
              {decade.label}
            </button>
          )
        })}
      </div>

      {(min > 0 || max > 0) && (
        <p className="mt-4 text-sm text-muted-foreground" aria-live="polite">
          {/* An unset side is genuinely unbounded, not clamped to the select's
              first/last option: printing a year there would claim a filter that
              is not being applied. */}
          {yearEcho(min, max)}
        </p>
      )}
    </>
  )
}

/** The range in words, with an unset side left open. */
export function yearEcho(min: number, max: number): string {
  if (min > 0 && max > 0) return min === max ? `Yalnızca ${min}` : `${min} ve ${max} arası`
  if (min > 0) return `${min} ve sonrası, günümüze kadar`
  return `${max} ve öncesi`
}

/** The same range, short enough for a chip. */
export function yearChip(min: number, max: number): string {
  if (min > 0 && max > 0) return min === max ? String(min) : `${min}–${max}`
  return min > 0 ? `${min} ve sonrası` : `${max} ve öncesi`
}

/**
 * `year` is the same order as `newest` on the server, so it is not offered
 * twice; a link that still carries it keeps working under the same name.
 */
const SORT_LABELS: Record<BrowseSort, string> = {
  newest: 'En yeni',
  rating: 'En yüksek puan',
  year: 'En yeni',
  title: 'A’dan Z’ye',
}

const SORT_CHOICES: BrowseSort[] = ['newest', 'rating', 'title']

export function sortLabel(sort: BrowseSort): string {
  return SORT_LABELS[sort]
}

export function SortMenu({ value, onSelect }: { value: BrowseSort; onSelect: (value: BrowseSort) => void }) {
  return (
    <>
      {SORT_CHOICES.map((key) => {
        const active = key === value || (key === 'newest' && value === 'year')
        return (
          <button
            key={key}
            type="button"
            role="menuitemradio"
            aria-checked={active}
            data-autofocus={active || undefined}
            onClick={() => onSelect(key)}
            className={cn(
              'flex min-h-11 w-full items-center justify-between gap-4 rounded-md px-3 text-left font-medium hover:bg-foreground/[0.08]',
              active && 'text-primary',
            )}
          >
            {SORT_LABELS[key]}
            {active && <Check className="h-4 w-4 shrink-0" aria-hidden="true" />}
          </button>
        )
      })}
    </>
  )
}
