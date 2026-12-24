import type { ReactNode } from 'react'
import { ChevronLeft, Play } from 'lucide-react'
import type { MediaDetail, MediaType } from '../../api/media'
import { tmdbSize } from '../../lib/image'
import { cn } from '../../lib/utils'
import { titleSizeClass } from './detailCopy'
import type { PrimaryAction } from './primaryAction'
import Synopsis from './Synopsis'
import TitleMeta from './TitleMeta'
import { useT } from '../../i18n'
import { cancelUnfinishedImage } from '../../lib/cancelImage'

interface DetailStageProps {
  data: MediaDetail
  type: MediaType
  action: PrimaryAction
  onPlay: () => void
  onBack: () => void
  /** What the film's source search is up to. */
  hint?: ReactNode
  libraryActions?: ReactNode
}

/** The curtain: the film's own frame from the top of the window, title low on it. */
export default function DetailStage({ data, type, action, onPlay, onBack, hint, libraryActions }: DetailStageProps) {
  const t = useT()
  const hasOriginal = Boolean(data.original_title) && data.original_title !== data.title

  return (
    <section className="relative" aria-label={t('detail.stage.label')}>
      {data.backdrop && (
        <div
          aria-hidden="true"
          className="absolute inset-x-0 top-0 h-[56svh] overflow-hidden [mask-image:linear-gradient(to_bottom,black_52%,transparent)] md:h-full md:[mask-image:linear-gradient(to_bottom,black_42%,transparent_98%)]"
        >
          <img
            ref={cancelUnfinishedImage}
            src={tmdbSize(data.backdrop, 'w1280')}
            srcSet={
              /image\.tmdb\.org/.test(data.backdrop)
                ? `${tmdbSize(data.backdrop, 'w780')} 780w, ${tmdbSize(data.backdrop, 'w1280')} 1280w, ${tmdbSize(data.backdrop, 'w1920_and_h1080_bestv2')} 1920w`
                : undefined
            }
            // A tall window crops the frame, so its width follows the stage's height.
            sizes="(max-width: 767px) max(100vw, 100svh), max(100vw, 153svh)"
            alt=""
            width={1280}
            height={720}
            {...{ fetchpriority: 'high' }}
            decoding="async"
            className="h-full w-full object-cover object-[50%_18%]"
          />
          <div className="absolute inset-0 bg-[linear-gradient(to_top,hsl(var(--background)/0.96),hsl(var(--background)/0.72)_38%,transparent_74%)] md:bg-[linear-gradient(to_top,hsl(var(--background)/0.9),hsl(var(--background)/0.55)_35%,transparent_68%)]" />
        </div>
      )}
      {/* No frame to project, but there is a print: hang it on the wall whole. */}
      {!data.backdrop && data.poster && (
        <img
          ref={cancelUnfinishedImage}
          src={data.poster}
          alt=""
          width={352}
          height={528}
          decoding="async"
          className="absolute right-[var(--gutter)] top-[calc(var(--header-h)+1.5rem)] hidden aspect-poster w-[22rem] rounded-art object-cover lg:block"
        />
      )}

      <div
        className={cn(
          'gutter relative flex flex-col justify-end pb-10 pt-[calc(var(--header-h)+1rem)] md:pb-14',
          data.backdrop ? 'min-h-[86svh]' : data.poster ? 'min-h-[max(64svh,38rem)] lg:pr-[calc(var(--gutter)+25rem)]' : 'min-h-[64svh]',
        )}
      >
        <button
          type="button"
          onClick={onBack}
          aria-label={t('detail.stage.back')}
          className="mb-auto flex h-11 w-11 items-center justify-center self-start rounded-full bg-background/50 backdrop-blur-md transition-colors hover:bg-background/75"
        >
          <ChevronLeft className="h-6 w-6" aria-hidden="true" />
        </button>

        <h1
          className={cn(
            'display-title max-w-[24ch] [overflow-wrap:anywhere]',
            data.backdrop ? 'mt-24 [text-shadow:0_2px_24px_hsl(var(--background)/0.7)]' : 'mt-10',
            titleSizeClass(data.title),
          )}
        >
          {data.title}
        </h1>
        {hasOriginal && <p className="mt-2 text-lg text-foreground/75">{data.original_title}</p>}

        <div
          className={cn(
            'mt-5 grid gap-x-16 gap-y-5 md:mt-6',
            data.backdrop && 'xl:grid-cols-[max-content_minmax(0,36rem)] xl:items-end xl:justify-between',
          )}
        >
          <div className="min-w-0">
            {/* Zero-width on purpose: the buttons, not a long genre list, decide the column. */}
            <TitleMeta data={data} type={type} className="mb-5 xl:w-0 xl:min-w-full" />
            <div className="flex flex-col gap-3 md:flex-row md:flex-wrap md:items-center md:gap-4 xl:flex-nowrap">
              <button
                type="button"
                onClick={onPlay}
                disabled={action.disabled}
                className="flex min-h-[3.25rem] items-center justify-center gap-2.5 whitespace-nowrap rounded-full bg-primary px-8 text-base font-bold text-primary-foreground transition-colors hover:bg-[hsl(37_100%_79%)] disabled:cursor-default disabled:bg-foreground/[0.12] disabled:text-foreground/80 disabled:hover:bg-foreground/[0.12] md:min-w-44"
              >
                {!action.disabled && <Play className="h-5 w-5 fill-current" aria-hidden="true" />}
                {action.label}
              </button>
              {libraryActions}
            </div>
            {/* Always takes its line: the stage is bottom-aligned, so a line that came
                and went would nudge the title every time. */}
            <div className="mt-3 flex flex-wrap items-center gap-x-6 gap-y-1 empty:hidden md:min-h-6 md:empty:flex">
              {action.progress && (
                <div className="flex w-full max-w-xs items-center gap-3">
                  <div
                    role="progressbar"
                    aria-label={t('detail.stage.progress')}
                    aria-valuenow={action.progress.percent}
                    aria-valuemin={0}
                    aria-valuemax={100}
                    className="h-[3px] flex-1 overflow-hidden rounded-full bg-foreground/20"
                  >
                    <div className="h-full min-w-1 bg-primary" style={{ width: `${action.progress.percent}%` }} />
                  </div>
                  {action.progress.remaining && (
                    <span className="text-sm text-foreground/75">{action.progress.remaining}</span>
                  )}
                </div>
              )}
              {hint}
            </div>
          </div>

          {(data.tagline || data.overview) && (
            <div className={cn('max-w-[40rem]', data.backdrop && 'xl:pb-9')}>
              {data.tagline && (
                <p className="mb-2 font-display text-2xl font-semibold leading-tight md:text-3xl">{data.tagline}</p>
              )}
              <Synopsis text={data.overview} />
            </div>
          )}
        </div>
      </div>
    </section>
  )
}
