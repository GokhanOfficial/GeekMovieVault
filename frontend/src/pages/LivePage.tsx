import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { Loader2 } from 'lucide-react'
import { getLiveSources, type StreamSource } from '../api/media'
import VideoPlayer from '../components/media/VideoPlayer'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { livePlayUrl } from '../lib/stream'
import { cn } from '../lib/utils'

/**
 * `/live/:token` — play one live-TV channel from an addon shelf.
 *
 * A channel card has no TMDB identity, so there is no detail page, no resume point
 * and no download: the signed card token IS the identity, and the server resolves it
 * against the bundle that listed the card. `AddonPage` sends the viewer here when the
 * card is a channel.
 *
 * The server lists a channel's streams best-first, and live URLs are routinely
 * re-issued or dead, so the first source plays by itself and a source that fails
 * hands over to the next one rather than leaving the viewer on an error. Only when
 * every source has failed does the page say so, and then it offers the list again.
 */
export default function LivePage() {
  const { token = '' } = useParams<{ token: string }>()
  const location = useLocation()
  const navigate = useNavigate()
  const stateTitle = (location.state as { title?: string } | null)?.title ?? ''

  const [sources, setSources] = useState<StreamSource[] | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [selected, setSelected] = useState('')
  const [failed, setFailed] = useState<ReadonlySet<string>>(() => new Set())

  const title = stateTitle || 'Canlı TV'
  useDocumentTitle(sources === null && !error ? 'Kanal açılıyor' : title)

  useEffect(() => {
    const controller = new AbortController()
    getLiveSources(token, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        const list = res.data?.sources ?? []
        setSources(list)
        setFailed(new Set())
        setSelected(list[0]?.id ?? '')
      })
      .catch((err) => {
        if (controller.signal.aborted) return
        console.error('Canlı kanal kaynakları alınamadı', err)
        setError(
          err?.response?.status === 404
            ? 'Bu bağlantı geçerli bir canlı kanala ait değil.'
            : 'Kanal yayınına şu anda ulaşılamıyor. Bağlantını kontrol edip tekrar dene.',
        )
      })
    return () => controller.abort()
  }, [token, attempt])

  const retry = useCallback(() => {
    setError('')
    setSources(null)
    setAttempt((n) => n + 1)
  }, [])

  const current = useMemo(() => sources?.find((s) => s.id === selected), [sources, selected])

  /** The player gave up on the current source: move to the next one that has not failed. */
  const handleSourceError = useCallback(() => {
    if (!sources || !selected) return
    const nextFailed = new Set(failed).add(selected)
    setFailed(nextFailed)
    const next = sources.find((s) => !nextFailed.has(s.id))
    if (next) setSelected(next.id)
  }, [sources, selected, failed])

  if (error) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          role="alert"
          title="Kanal açılamadı"
          description={error}
          action={
            <>
              <Button onClick={retry}>Tekrar dene</Button>
              <BackLink />
            </>
          }
        />
      </div>
    )
  }

  if (sources === null) {
    return (
      <div className="page" aria-busy="true">
        <EmptyState
          as="h1"
          role="status"
          title="Kanal açılıyor"
          description={
            <span className="flex items-center gap-3">
              <Loader2 className="h-5 w-5 shrink-0 animate-spin text-primary" aria-hidden="true" />
              {title} için yayın kaynakları aranıyor.
            </span>
          }
        />
      </div>
    )
  }

  if (sources.length === 0) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          title="Yayın bulunamadı"
          description="Bu kanal için şu anda oynatılabilir bir kaynak yok. Yayınlar sık değişir; biraz sonra tekrar deneyebilirsin."
          action={
            <>
              <Button onClick={retry}>Tekrar dene</Button>
              <BackLink />
            </>
          }
        />
      </div>
    )
  }

  const allFailed = sources.every((s) => failed.has(s.id))

  return (
    <section aria-label="Canlı yayın" className="bg-black pt-[var(--header-h)]">
      <div
        className="mx-auto aspect-video"
        // 16:9, as wide as the window allows while the bar below stays on screen.
        style={{ width: 'min(100%, calc((100dvh - var(--header-h) - 8rem) * 16 / 9))' }}
      >
        {current && !allFailed ? (
          <VideoPlayer
            // A new source is a new player: the previous one's HLS session must not
            // be reused for a different stream.
            key={current.id}
            src={livePlayUrl(token, current.id)}
            format={current.format}
            title={title}
            subtitle="Canlı yayın"
            onClose={() => navigate('/home')}
            onError={handleSourceError}
          />
        ) : (
          <div role="alert" className="flex h-full flex-col items-center justify-center gap-4 p-6 text-center">
            <p className="font-display text-2xl font-bold">Hiçbir kaynak oynatılamadı</p>
            <p className="max-w-[50ch] text-muted-foreground">
              Bu kanalın yayını şu anda açılmıyor. Kaynak listesini yenileyip tekrar deneyebilirsin.
            </p>
            <Button onClick={retry}>Kaynakları yenile</Button>
          </div>
        )}
      </div>

      <div className="gutter flex flex-col gap-3 bg-background/95 py-4">
        <div className="flex min-w-0 items-baseline justify-between gap-4">
          <h1 className="truncate font-display text-2xl font-bold leading-tight">{title}</h1>
          <span className="shrink-0 rounded-full bg-destructive/15 px-3 py-1 text-xs font-semibold uppercase tracking-wide text-destructive">
            Canlı
          </span>
        </div>

        {sources.length > 1 && (
          <div role="group" aria-label="Yayın kaynakları" className="flex flex-wrap gap-2">
            {sources.map((source) => {
              const isCurrent = source.id === selected && !allFailed
              const isFailed = failed.has(source.id)
              return (
                <button
                  key={source.id}
                  type="button"
                  aria-pressed={isCurrent}
                  onClick={() => {
                    // Picking a source by hand is an explicit retry of it.
                    setFailed((prev) => {
                      const next = new Set(prev)
                      next.delete(source.id)
                      return next
                    })
                    setSelected(source.id)
                  }}
                  className={cn(
                    'inline-flex min-h-11 items-center gap-2 rounded-full px-4 text-sm font-medium transition-colors',
                    isCurrent
                      ? 'bg-foreground text-background'
                      : 'bg-foreground/10 text-foreground hover:bg-foreground/15',
                    isFailed && !isCurrent && 'opacity-50',
                  )}
                >
                  <span className="font-semibold">{source.display || source.provider}</span>
                  {source.quality && <span>{source.quality}</span>}
                  {isFailed && <span className="text-xs">açılmadı</span>}
                </button>
              )
            })}
          </div>
        )}
      </div>
    </section>
  )
}

function BackLink() {
  return (
    <Link
      to="/home"
      className="inline-flex min-h-11 items-center rounded-full bg-foreground/10 px-5 text-sm font-semibold transition-colors hover:bg-foreground/[0.17]"
    >
      Ana sayfaya dön
    </Link>
  )
}
