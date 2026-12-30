import { useEffect, useRef, useState, type MouseEvent } from 'react'
import { languageHeader } from '../api/languageHeader'
import { bodyText } from '../i18n/errors'
import { useT } from '../i18n/react'
import { downloadUrl, type DirectTarget, type DownloadSubtitle } from '../lib/stream'

type Format = 'mkv' | 'mp4'
type State =
  | { phase: 'preparing' }
  | { phase: 'failed'; message: string; retryWithout?: Format }

/** Wait for the first bytes before giving the browser a one-use link. Never buffer the video here. */
export function useDownload(target: DirectTarget, subtitle?: DownloadSubtitle) {
  const t = useT()
  const [state, setState] = useState<State | null>(null)
  const pending = useRef<AbortController | null>(null)

  // Both links have the same source, episode and subtitle. Changing one of them
  // also invalidates a pending ticket or a previous offer to try without subtitles.
  useEffect(() => {
    setState(null)
    return () => {
      pending.current?.abort()
      pending.current = null
    }
  }, [target.mediaId, target.sourceId, target.type, target.season, target.episode, subtitle?.id, subtitle?.offset])

  async function prepare(format: Format, track?: DownloadSubtitle) {
    if (pending.current) return
    const controller = new AbortController()
    pending.current = controller
    setState({ phase: 'preparing' })
    const fallback = t('errors.download_start_failed')
    try {
      const response = await fetch(`${downloadUrl(target, format, track)}&prepare=1`, {
        headers: languageHeader(),
        credentials: 'same-origin',
        cache: 'no-store',
        signal: controller.signal,
      })
      // An older server may ignore prepare=1 and start streaming the whole file.
      if (response.headers.get('Content-Type')?.split(';')[0].trim().toLowerCase() !== 'application/json') {
        void response.body?.cancel()
        throw new Error('Expected a download ticket')
      }
      const body = await response.json()
      if (controller.signal.aborted) return
      if (response.status !== 200 || typeof body?.ticket !== 'string' || !body.ticket.trim()) {
        setState({
          phase: 'failed',
          message: bodyText(body, fallback),
          retryWithout: track && body?.code === 'download_subtitle_failed' ? format : undefined,
        })
        return
      }
      const link = document.createElement('a')
      link.href = `/api/stream/download?ticket=${encodeURIComponent(body.ticket)}`
      link.download = ''
      link.click()
      setState(null)
    } catch {
      if (!controller.signal.aborted) setState({ phase: 'failed', message: fallback })
    } finally {
      if (pending.current === controller) pending.current = null
    }
  }

  const linkProps = (format: Format) => ({
    href: downloadUrl(target, format, subtitle),
    download: true,
    'aria-disabled': state?.phase === 'preparing',
    onClick(event: MouseEvent<HTMLAnchorElement>) {
      event.preventDefault()
      void prepare(format, subtitle)
    },
  })

  let feedback = null
  if (state?.phase === 'failed') {
    const { message, retryWithout } = state
    feedback = (
      <div className="flex flex-wrap items-center gap-x-3 text-sm" role="alert">
        <span className="text-destructive">{message}</span>
        {retryWithout && (
          <button
            type="button"
            onClick={() => void prepare(retryWithout)}
            className="min-h-11 font-semibold text-foreground underline decoration-primary underline-offset-4"
          >
            {t('sources.download.without')}
          </button>
        )}
      </div>
    )
  } else if (state?.phase === 'preparing' || subtitle) {
    feedback = (
      <p className="text-sm text-muted-foreground" role="status">
        {state ? t('sources.download.preparing') : t('sources.download.includesSubtitle')}
      </p>
    )
  }
  return { linkProps, feedback }
}
