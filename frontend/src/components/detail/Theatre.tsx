import { forwardRef, type ReactNode } from 'react'
import { Copy, Download, ListVideo, SkipBack, SkipForward } from 'lucide-react'
import type { StreamSource } from '../../api/media'
import { useDownload } from '../../hooks/useDownload'
import type { DirectTarget, DownloadSubtitle } from '../../lib/stream'
import { sourceLangLabel } from '../../lib/sourceLang'
import { parseSourceQuality } from '../../lib/sourceQuality'
import { cn } from '../../lib/utils'
import { useT } from '../../i18n'

interface TheatreProps {
  title: string
  episode?: string
  source: StreamSource
  /** How many sources are known for what is playing; 0 hides the number. */
  sourceCount: number
  onChangeSource: () => void
  target: DirectTarget
  downloadSubtitle?: DownloadSubtitle
  onCopyLink: () => void
  copyPending: boolean
  /** Present for a series, disabled at its ends. */
  episodes?: { onPrevious?: () => void; onNext?: () => void }
  /** Only while the player itself cannot offer a way out. */
  onLeave?: () => void
  linkError?: string
  children: ReactNode
}

const QUIET =
  'inline-flex min-h-11 items-center justify-center gap-2 whitespace-nowrap rounded-full px-3 text-sm font-medium text-foreground/80 transition-colors hover:bg-foreground/10 hover:text-foreground disabled:pointer-events-none disabled:opacity-40'

/** Lights down: the picture takes the width of the room, one slim bar under it. */
const Theatre = forwardRef<HTMLElement, TheatreProps>(function Theatre(
  {
    title,
    episode,
    source,
    sourceCount,
    onChangeSource,
    target,
    downloadSubtitle,
    onCopyLink,
    copyPending,
    episodes,
    onLeave,
    linkError,
    children,
  },
  ref,
) {
  const t = useT()
  const download = useDownload(target, downloadSubtitle)
  return (
    <section
      ref={ref}
      id="theater-player-stage"
      tabIndex={-1}
      aria-label={t('detail.theatre.label')}
      className="bg-black pt-[var(--header-h)] outline-none"
    >
      <div
        className="mx-auto aspect-video"
        // 16:9, as wide as the window allows while the bar below stays on screen.
        style={{ width: 'min(100%, calc((100dvh - var(--header-h) - 4.75rem) * 16 / 9))' }}
      >
        {children}
      </div>

      <div className="gutter flex min-h-[4.75rem] flex-col justify-center gap-x-6 gap-y-2 bg-background/95 py-3 lg:flex-row lg:items-center lg:justify-between">
        <div className="flex min-w-0 items-center justify-between gap-4">
          <div className="min-w-0">
            <h1 className="truncate font-display text-2xl font-bold leading-tight">{title}</h1>
            {episode && <p className="truncate text-sm text-muted-foreground">{episode}</p>}
          </div>
          {/* The player has its own pair, but on a small screen they hide until a tap. */}
          {episodes && (
            <div className="flex shrink-0 lg:hidden">
              <button
                type="button"
                disabled={!episodes.onPrevious}
                onClick={episodes.onPrevious}
                aria-label={t('detail.theatre.previous')}
                className={cn(QUIET, 'h-11 w-11 px-0')}
              >
                <SkipBack className="h-5 w-5" aria-hidden="true" />
              </button>
              <button
                type="button"
                disabled={!episodes.onNext}
                onClick={episodes.onNext}
                aria-label={t('detail.theatre.next')}
                className={cn(QUIET, 'h-11 w-11 px-0')}
              >
                <SkipForward className="h-5 w-5" aria-hidden="true" />
              </button>
            </div>
          )}
        </div>

        <div className="flex min-w-0 flex-wrap items-center gap-x-1 gap-y-2 lg:flex-nowrap">
          {onLeave && (
            <button type="button" onClick={onLeave} className={QUIET}>
              {t('detail.theatre.backToDetails')}
            </button>
          )}
          <p className="w-full min-w-0 truncate text-sm sm:mr-3 sm:w-auto">
            <span className="font-semibold">{source.display || source.provider}</span>
            <span className="ml-2.5 font-display text-xl font-bold leading-none">
              {parseSourceQuality(source.quality).tier || source.quality}
            </span>
            {source.lang && <span className="ml-2.5 text-muted-foreground">{sourceLangLabel(source.lang, t)}</span>}
          </p>
          <button
            type="button"
            onClick={onChangeSource}
            className={cn(QUIET, 'w-full bg-foreground/10 text-foreground hover:bg-foreground/15 sm:w-auto')}
          >
            <ListVideo className="h-4 w-4" aria-hidden="true" />
            {sourceCount > 0
              ? t('detail.theatre.changeSourceCount', { total: sourceCount })
              : t('detail.theatre.changeSource')}
          </button>
          <a {...download.linkProps('mkv')} className={cn(QUIET, 'flex-1 lg:flex-none')} aria-label={t('detail.theatre.downloadMkv')} title={t('detail.theatre.mkvHint')}>
            <Download className="h-4 w-4" aria-hidden="true" /> MKV
          </a>
          <a {...download.linkProps('mp4')} className={cn(QUIET, 'flex-1 lg:flex-none')} aria-label={t('detail.theatre.downloadMp4')}>
            <Download className="h-4 w-4" aria-hidden="true" /> MP4
          </a>
          <button
            type="button"
            onClick={onCopyLink}
            disabled={copyPending}
            className={cn(QUIET, 'flex-1 lg:flex-none')}
            title={t('detail.theatre.linkHint')}
            aria-label={t('detail.theatre.linkLabel', { title })}
          >
            <Copy className="h-4 w-4 shrink-0" aria-hidden="true" />
            <span className="hidden sm:inline">{t('detail.theatre.link')}</span>
            <span className="sm:hidden">{t('detail.theatre.linkShort')}</span>
          </button>
        </div>
      </div>

      {download.feedback && <div className="gutter bg-background pb-3">{download.feedback}</div>}
      {linkError && (
        <p className="gutter bg-background pb-3 text-sm text-destructive" role="alert">
          {linkError}
        </p>
      )}
    </section>
  )
})

export default Theatre
