import { useId, useMemo, useState } from 'react'
import { Copy, Download, Ellipsis, Play, X } from 'lucide-react'
import { Button } from '../ui/button'
import { cn } from '../../lib/utils'
import { emptySourcesMessage, partialSourcesMessage, sourceLabel } from '../../lib/sourceCopy'
import { parseSourceQuality } from '../../lib/sourceQuality'
import { directUrl, type DownloadSubtitle } from '../../lib/stream'
import { useDownload } from '../../hooks/useDownload'
import { languageHeader } from '../../api/languageHeader'
import { bodyText } from '../../i18n/errors'
import { formatNumber } from '../../i18n/format'
import { useT } from '../../i18n/react'
import { sourceLangLabel } from '../../lib/sourceLang'
import { t as translate } from '../../i18n/core'
import type { SourceStreamState } from '../../hooks/useSourceStream'
import type { EmbeddedTrack, MediaType, SourceInfo, StreamSource } from '../../api/media'

/**
 * What the rows belong to. Every link the panel builds needs it, and the panel
 * cannot derive it: a source id says WHICH stream, never which title or episode.
 */
export interface SourcesTarget {
  mediaId: string
  type: MediaType
  season?: number
  episode?: number
}

export interface SourcesPanelProps {
  /**
   * What the rows are for, so the panel can say it ("2. sezon 5. bölüm").
   *
   * Empty for a film, where the page heading above already names the title and
   * repeating it here would print it twice on a page a screen reader reads.
   */
  subtitle: string
  state: SourceStreamState
  onSelect: (source: StreamSource) => void
  onRetry: () => void
  /** True while the previous selection is still playing here, to mark its row. */
  activeSourceId?: string | null
  downloadSubtitle?: DownloadSubtitle
  /**
   * Whether a session exists. Idle means two different things to two viewers —
   * "sign in" and "choose an episode" — and the panel cannot tell them apart
   * without being told.
   */
  signedIn: boolean
  /** The identity every row's links are built for. */
  target: SourcesTarget
  /** Optional collapse callback when embedded in a closable sheet. */
  onCollapse?: () => void
  className?: string
}

/** Below this a filter is longer than the list it filters. */
const FILTER_FROM = 5
/** How many providers still being asked are named before they become a count. */
const NAMED_PROVIDERS = 6

/**
 * The progressive source list.
 *
 * Three invariants preserved:
 *  - Arrival order is the contract (never re-sort while rows stream in). The
 *    filters hide rows; they never move one.
 *  - Providers that answered with nothing disappear once resolved.
 *  - Failures render as an error alert with retry, never as an empty list.
 */
export default function SourcesPanel({
  subtitle,
  state,
  onSelect,
  onRetry,
  activeSourceId,
  downloadSubtitle,
  signedIn,
  target,
  onCollapse,
  className,
}: SourcesPanelProps) {
  const t = useT()
  const [filters, setFilters] = useState<string[]>([])
  const sources = state.sources
  const searching = state.providers.filter((p) => p.state !== 'ready')
  const running = state.status === 'waiting' || state.status === 'streaming'
  const empty = state.status === 'done' && sources.length === 0 && state.providers.length === 0
  const partialWithResults = state.status === 'done' && sources.length > 0 && state.partial
  const canRetry = state.status === 'error' || empty || partialWithResults
  const answered = state.providers.length - searching.length

  const options = useMemo(() => filterOptions(sources), [sources])
  // A filter whose last row belonged to the previous episode must not hide this one's.
  const active = filters.filter((key) => options.some((o) => o.key === key))
  const visible = active.length === 0 ? sources : sources.filter((s) => matches(s, active))

  return (
    <section className={cn('flex min-h-0 flex-1 flex-col', className)} aria-labelledby="sources-panel-title">
      <div className="px-5 pt-5 md:px-7 md:pt-7">
        <div className="flex items-start justify-between gap-4">
          <div className="min-w-0">
            <h2 id="sources-panel-title" className="font-display text-4xl font-bold leading-none">
              {t('sources.panel.title')}
            </h2>
            {subtitle !== '' && <p className="mt-1.5 text-muted-foreground">{subtitle}</p>}
          </div>
          {onCollapse && (
            <Button
              variant="secondary"
              size="icon"
              className="-mr-1 -mt-1 shrink-0"
              onClick={onCollapse}
              aria-label={t('sources.panel.hide')}
            >
              <X className="h-5 w-5" aria-hidden="true" />
            </Button>
          )}
        </div>

        {/* Fixed height whether searching or finished, so the last answer does not
            pull the rows out from under a pointer that is about to press one. */}
        {(running || state.status === 'done') && !empty && (
          <div className="mt-4 text-sm text-muted-foreground" aria-live="polite">
            {running ? (
              <p>{t('sources.panel.searching')}</p>
            ) : (
              <p>
                {active.length > 0
                  ? t('sources.panel.filtered', { total: sources.length, count: visible.length })
                  : t('sources.panel.found', { count: sources.length })}
              </p>
            )}
            <div className="mt-1.5 flex h-5 items-center gap-3">
              <div aria-hidden="true" className="h-[3px] flex-1 overflow-hidden rounded-full bg-foreground/10">
                <div
                  className={cn('h-full rounded-full transition-[width] duration-300', running ? 'bg-primary' : 'bg-foreground/25')}
                  style={{
                    width: running
                      ? `${state.providers.length > 0 ? Math.max(4, (answered / state.providers.length) * 100) : 4}%`
                      : '100%',
                  }}
                />
              </div>
              {running && state.providers.length > 0 && (
                <span className="shrink-0 tabular-nums">
                  {t('sources.panel.answered', { answered: formatNumber(answered), count: state.providers.length })}
                </span>
              )}
            </div>
          </div>
        )}

        {/* The row keeps its place from the first answer on, for the same reason. */}
        {(sources.length > 0 || running) && (
          <div className="no-scrollbar -mx-5 mt-2 flex min-h-11 items-center overflow-x-auto px-5 md:-mx-7 md:px-7">
            {sources.length >= FILTER_FROM && options.length > 1 && (
              <div role="group" aria-label={t('sources.panel.filters')} className="flex gap-1.5">
                {options.map((option) => {
                  const pressed = active.includes(option.key)
                  return (
                    <button
                      key={option.key}
                      type="button"
                      aria-pressed={pressed}
                      onClick={() =>
                        setFilters(pressed ? active.filter((key) => key !== option.key) : [...active, option.key])
                      }
                      className="chip shrink-0 px-3.5"
                    >
                      {option.message ? t(option.message) : option.tier}
                    </button>
                  )
                })}
              </div>
            )}
          </div>
        )}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pb-[calc(1.5rem+env(safe-area-inset-bottom))] pt-3 md:px-7">
        {state.status === 'idle' && (
          <p className="text-muted-foreground">
            {signedIn ? t('sources.panel.pickEpisode') : t('sources.panel.signIn')}
          </p>
        )}

        {state.status === 'error' && (
          <p className="mt-2 rounded-lg bg-destructive/10 p-4 text-destructive" role="alert">
            {state.error}
          </p>
        )}

        {empty && (
          <p className="text-muted-foreground">
            {emptySourcesMessage({ partial: state.partial, missing_providers: state.missing })}
          </p>
        )}

        {partialWithResults && (
          <p className="mb-3 text-sm text-muted-foreground" role="status">
            {partialSourcesMessage({ partial: true, missing_providers: state.missing })}
          </p>
        )}

        {visible.length > 0 && (
          <ul className="-mx-3" aria-label={t('sources.panel.list')}>
            {visible.map((source) => (
              <li key={source.id}>
                <SourceRow
                  source={source}
                  target={target}
                  downloadSubtitle={downloadSubtitle}
                  active={activeSourceId != null && activeSourceId === source.id}
                  onSelect={() => onSelect(source)}
                />
              </li>
            ))}
          </ul>
        )}

        {active.length > 0 && visible.length === 0 && (
          <div className="flex flex-wrap items-center gap-x-3 text-sm text-muted-foreground">
            <p>{t('sources.panel.noMatch')}</p>
            <button
              type="button"
              onClick={() => setFilters([])}
              className="inline-flex min-h-11 items-center font-semibold text-foreground underline decoration-primary underline-offset-4"
            >
              {t('sources.panel.clearFilter')}
            </button>
          </div>
        )}

        {running && searching.length > 0 && (
          <ul className="mt-4 flex flex-wrap gap-x-4 gap-y-1 text-sm text-muted-foreground/80" aria-label={t('sources.panel.pendingList')}>
            <li aria-hidden="true" className="w-full">
              {t('sources.panel.pending')}
            </li>
            {searching.slice(0, NAMED_PROVIDERS).map((provider) => (
              <li key={provider.key} className="flex items-center gap-1.5">
                <span aria-hidden="true" className="h-1 w-1 animate-pulse rounded-full bg-primary" />
                <span>{provider.display || provider.key}</span>
                <span className="sr-only">{t('sources.panel.pendingOne')}</span>
              </li>
            ))}
            {searching.length > NAMED_PROVIDERS && <li>{t('sources.panel.morePending', { count: searching.length - NAMED_PROVIDERS })}</li>}
          </ul>
        )}

        {canRetry && !running && (
          <div className="mt-5">
            <Button variant="outline" onClick={onRetry}>
              {t('common.retry')}
            </Button>
          </div>
        )}

        {sources.some((source) => source.headers) && (
          <p className="mt-6 text-xs text-muted-foreground">
            {t('sources.panel.headerNote')}
          </p>
        )}
      </div>
    </section>
  )
}

/** A language filter is named by a message, a quality filter by its tier. */
interface FilterOption {
  key: string
  message?: 'sources.filter.dub' | 'sources.filter.sub'
  tier?: string
}

/** What a provider's free-text language tag promises, as far as it says. */
function languageKinds(lang: string): string[] {
  // Provider text, matched with ASCII-only patterns: no UI locale involved.
  const value = lang.toLowerCase()
  const kinds: string[] = []
  if (/dubla?j|dub\b/.test(value)) kinds.push('dub')
  if (/altyaz|sub\b/.test(value)) kinds.push('sub')
  return kinds
}

function filterOptions(sources: StreamSource[]): FilterOption[] {
  const kinds = new Set(sources.flatMap((s) => languageKinds(s.lang)))
  const languages: FilterOption[] = []
  if (kinds.has('dub')) languages.push({ key: 'lang:dub', message: 'sources.filter.dub' })
  if (kinds.has('sub')) languages.push({ key: 'lang:sub', message: 'sources.filter.sub' })

  const qualityByTier = new Map<string, number>()
  for (const s of sources) {
    const { tier, rank } = parseSourceQuality(s.quality)
    if (!tier) continue
    const prev = qualityByTier.get(tier)
    if (prev == null || rank > prev) qualityByTier.set(tier, rank)
  }
  const qualities = [...qualityByTier.entries()]
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([tier]) => tier)

  return [...languages, ...(qualities.length > 1 ? qualities.map((q) => ({ key: `quality:${q}`, tier: q })) : [])]
}

/** Within a group the choices widen the list, across groups they narrow it. */
function matches(source: StreamSource, active: string[]): boolean {
  const languages = active.filter((key) => key.startsWith('lang:'))
  const qualities = active.filter((key) => key.startsWith('quality:'))
  const kinds = languageKinds(source.lang)
  const { tier } = parseSourceQuality(source.quality)
  return (
    (languages.length === 0 || languages.some((key) => kinds.includes(key.slice(5)))) &&
    (qualities.length === 0 || (tier !== '' && qualities.includes(`quality:${tier}`)))
  )
}

/** More pixels, more light: the quality is read by brightness before it is read. */
function qualityTone(rank: number): string {
  if (rank >= 2160) return 'text-primary'
  if (rank >= 1080) return 'text-foreground'
  if (rank >= 720) return 'text-foreground/75'
  return 'text-muted-foreground'
}

/** What went wrong is kept as facts and worded at render. */
type CopyFailure = { body: unknown } | { noUrl: true } | { message: string }
type CopyState = { state: 'idle' | 'ok' } | { state: 'error'; failure: CopyFailure }

function copyFailureText(failure: CopyFailure): string {
  if ('noUrl' in failure) return translate('sources.copy.emptyLink')
  if ('body' in failure) return bodyText(failure.body, translate('sources.copy.noLink'))
  return failure.message || translate('sources.copy.noLink')
}

const UNKNOWN_TRACK_TAGS = new Set([
  'und',
  'unk',
  'unknown',
  'none',
  'null',
  'na',
  'n/a',
  'n-a',
  'zxx',
  'untitled',
])

const TRACK_LANG_CODES: Record<string, string> = {
  tr: 'TR',
  tur: 'TR',
  en: 'EN',
  eng: 'EN',
  de: 'DE',
  deu: 'DE',
  ger: 'DE',
  fr: 'FR',
  fra: 'FR',
  fre: 'FR',
  es: 'ES',
  spa: 'ES',
  it: 'IT',
  ita: 'IT',
  ru: 'RU',
  rus: 'RU',
  ja: 'JA',
  jpn: 'JA',
  ko: 'KO',
  kor: 'KO',
  ar: 'AR',
  ara: 'AR',
  pt: 'PT',
  por: 'PT',
  zh: 'ZH',
  zho: 'ZH',
  chi: 'ZH',
  nl: 'NL',
  nld: 'NL',
  dut: 'NL',
  pl: 'PL',
  pol: 'PL',
}

function normalizeTrackLanguage(language?: string): string {
  const raw = language?.trim().toLowerCase() ?? ''
  if (!raw || UNKNOWN_TRACK_TAGS.has(raw)) return ''
  const primary = raw.split(/[-_]/)[0]
  if (!primary || UNKNOWN_TRACK_TAGS.has(primary)) return ''
  return TRACK_LANG_CODES[primary] ?? primary.toUpperCase()
}

function normalizeTrackTitle(title?: string): string {
  const raw = title?.trim() ?? ''
  if (!raw || UNKNOWN_TRACK_TAGS.has(raw.toLowerCase())) return ''
  return raw
}

function formatTrackBadge(tracks: EmbeddedTrack[], kind: 'audio' | 'subtitle'): string {
  const labels = tracks.map(({ language, codec, channels, title }) => {
    const lang = normalizeTrackLanguage(language)
    const layout = channels === 6 ? '5.1' : channels === 8 ? '7.1' : ''
    const cleanCodec = codec?.trim()
    const codecLabel = cleanCodec && !UNKNOWN_TRACK_TAGS.has(cleanCodec.toLowerCase()) ? cleanCodec.toUpperCase() : ''
    return lang || [codecLabel, layout].filter(Boolean).join(' ') || normalizeTrackTitle(title)
  })
  const unique = [...new Set(labels.filter(Boolean))]
  if (!unique.length) {
    return translate(kind === 'audio' ? 'sources.row.audioCount' : 'sources.row.subtitleCount', { count: tracks.length })
  }
  const summary = unique.slice(0, 3).join(', ') + (unique.length > 3 ? ` +${unique.length - 3}` : '')
  return translate(kind === 'audio' ? 'sources.row.audioSummary' : 'sources.row.subtitleSummary', { summary })
}

function SourceBadges({ info, extras = [] }: { info?: SourceInfo; extras?: string[] }) {
  const t = useT()
  const pill = 'max-w-full truncate rounded bg-foreground/10 px-1.5 py-0.5'
  return (
    <span className="mt-1 flex flex-wrap gap-1 text-2xs font-medium text-muted-foreground empty:hidden">
      {info?.bitrateMbps != null && info.bitrateMbps > 0 && (
        <span className={pill}>{info.bitrateMbps.toFixed(1)} Mbps</span>
      )}
      {extras.map((tag) => (
        <span key={tag} className={pill}>
          {tag}
        </span>
      ))}
      {!!info?.audioTracks?.length && <span className={pill}>{formatTrackBadge(info.audioTracks, 'audio')}</span>}
      {!!info?.subtitleTracks?.length && (
        <span className={pill}>{formatTrackBadge(info.subtitleTracks, 'subtitle')}</span>
      )}
      {info?.directPlayable && <span className="rounded bg-primary/15 px-1.5 py-0.5 text-primary">{t('sources.row.direct')}</span>}
    </span>
  )
}

function SourceRow({
  source,
  target,
  downloadSubtitle,
  active,
  onSelect,
}: {
  source: StreamSource
  target: SourcesTarget
  downloadSubtitle?: DownloadSubtitle
  active: boolean
  onSelect: () => void
}) {
  const [copied, setCopied] = useState<CopyState>({ state: 'idle' })
  const [moreOpen, setMoreOpen] = useState(false)
  const moreId = useId()
  const t = useT()
  const shownLang = sourceLangLabel(source.lang, t)
  const label = sourceLabel({ ...source, lang: shownLang })
  const parsedQuality = parseSourceQuality(source.quality)

  const playTarget = {
    sourceId: source.id,
    mediaId: target.mediaId,
    type: target.type,
    season: target.season,
    episode: target.episode,
  }
  const download = useDownload(playTarget, downloadSubtitle)

  const copyDirect = async () => {
    try {
      const res = await fetch(directUrl(playTarget, { as: 'json' }), {
        credentials: 'same-origin',
        headers: languageHeader(),
      })
      let body: { url?: string; error?: string } = {}
      try {
        body = (await res.json()) as typeof body
      } catch {
        // Non-JSON body; status error message handled below.
      }
      if (!res.ok) {
        setCopied({ state: 'error', failure: { body } })
        return
      }
      if (typeof body.url !== 'string' || body.url === '') {
        setCopied({ state: 'error', failure: { noUrl: true } })
        return
      }
      await navigator.clipboard.writeText(body.url)
      setCopied({ state: 'ok' })
    } catch (err) {
      setCopied({ state: 'error', failure: { message: err instanceof Error ? err.message : '' } })
    }
  }

  const quiet =
    'inline-flex min-h-11 items-center gap-2 rounded-full px-3 text-sm font-medium text-foreground/80 transition-colors hover:bg-foreground/10 hover:text-foreground'

  return (
    <div
      data-active={active || undefined}
      className={cn('group rounded-lg transition-colors hover:bg-foreground/[0.06]', active && 'bg-primary/10')}
    >
      <div className="flex items-center gap-1 pr-1">
        <button
          type="button"
          onClick={onSelect}
          aria-current={active ? 'true' : undefined}
          className="flex min-h-[4.25rem] min-w-0 flex-1 items-center gap-3 sm:gap-4 rounded-lg px-3 py-2 text-left"
          aria-label={t('sources.row.play', { source: label })}
        >
          <span
            className={cn(
              'flex h-10 w-10 shrink-0 items-center justify-center rounded-full transition-colors',
              active
                ? 'bg-primary text-primary-foreground'
                : 'bg-foreground/10 group-hover:bg-primary group-hover:text-primary-foreground',
            )}
          >
            <Play className="h-4 w-4 translate-x-px fill-current" aria-hidden="true" />
          </span>
          <span
            className={cn(
              'w-[4.25rem] shrink-0 overflow-hidden text-ellipsis whitespace-nowrap font-display text-[1.75rem] font-bold leading-none sm:w-[5rem] sm:text-[2.125rem]',
              qualityTone(parsedQuality.rank),
            )}
          >
            {parsedQuality.tier || t('sources.autoShort')}
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate font-semibold leading-snug">{source.display || source.provider}</span>
            <span className="flex flex-wrap gap-x-3 text-xs text-muted-foreground sm:text-sm">
              {active && <span className="shrink-0 font-semibold text-primary">{t('sources.row.playing')}</span>}
              {shownLang && <span>{shownLang}</span>}
              <span className="shrink-0">{source.format === 'mp4' ? 'MP4' : 'HLS'}</span>
            </span>
            {(source.info || parsedQuality.extras.length > 0) && (
              <SourceBadges info={source.info} extras={parsedQuality.extras} />
            )}
          </span>
        </button>

        <button
          type="button"
          onClick={() => setMoreOpen((value) => !value)}
          aria-expanded={moreOpen}
          aria-controls={moreId}
          aria-label={t('sources.row.more', { source: label })}
          className="flex h-11 w-11 shrink-0 items-center justify-center rounded-full text-muted-foreground transition-colors hover:bg-foreground/10 hover:text-foreground"
        >
          <Ellipsis className="h-5 w-5" aria-hidden="true" />
        </button>
      </div>

      {moreOpen && (
        <div id={moreId} className="flex flex-wrap items-center gap-x-1 pb-2 pl-[3.75rem] pr-2">
          <a
            {...download.linkProps('mkv')}
            className={quiet}
            aria-label={t('sources.row.downloadMkv', { source: label })}
            title={t('sources.row.downloadMkvTitle')}
          >
            <Download className="h-4 w-4" aria-hidden="true" /> MKV
          </a>
          <a {...download.linkProps('mp4')} className={quiet} aria-label={t('sources.row.downloadMp4', { source: label })}>
            <Download className="h-4 w-4" aria-hidden="true" /> MP4
          </a>
          <button
            type="button"
            onClick={() => void copyDirect()}
            className={quiet}
            aria-label={t('sources.row.copyAria', { source: label })}
          >
            <Copy className="h-4 w-4" aria-hidden="true" /> {t('sources.row.copy')}
          </button>
          {download.feedback && <div className="w-full px-3 pb-1">{download.feedback}</div>}
          {copied.state !== 'idle' && (
            <span role="status" className="w-full px-3 pb-1 text-sm text-muted-foreground">
              {copied.state === 'error'
                ? t('sources.copy.failed', { reason: copyFailureText(copied.failure) })
                : t('sources.copy.done')}
            </span>
          )}
        </div>
      )}
    </div>
  )
}
