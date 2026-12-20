import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { getMediaDetail, toMediaType, type MediaDetail } from '../api/media'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import DetailSkeleton from '../components/detail/DetailSkeleton'
import MediaDetailView from '../components/detail/MediaDetailView'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useTouchIntegrations } from '../hooks/useTouchIntegrations'

const MEDIA_ID_PATTERN = /^tmdb:(movie|serie|anime):[1-9]\d{0,9}$/

function parseMediaId(raw: string | undefined): string | null {
  if (!raw || !MEDIA_ID_PATTERN.test(raw)) return null
  return raw
}

/** Why a title is not on screen. The three need different words and different ways out. */
type Failure = 'missing' | 'busy' | 'server' | 'network'

function failureOf(err: unknown): Failure {
  const status = (err as { response?: { status?: number } } | null)?.response?.status
  // A 400 here is an id the catalogue refuses, which retrying cannot change.
  if (status === 404 || status === 400) return 'missing'
  if (status === 429) return 'busy'
  return status == null ? 'network' : 'server'
}

const FAILURE_COPY: Record<Exclude<Failure, 'missing'>, string> = {
  busy: 'Kısa sürede çok fazla istek gönderildi. Birkaç dakika bekleyip tekrar dene.',
  server: 'Sunucu bu yapımın bilgilerini şu anda veremiyor. Birazdan tekrar dene.',
  network: 'Sunucuya ulaşılamadı. Bağlantını kontrol edip tekrar dene.',
}

type Result = { key: string; data: MediaDetail } | { key: string; failure: Failure }

export default function MediaDetailPage() {
  const { mediaId } = useParams<{ mediaId: string }>()
  const [searchParams] = useSearchParams()
  const navigate = useNavigate()
  const type = toMediaType(searchParams.get('type'))
  const wantedSeason = Number(searchParams.get('season') ?? 0)
  const wantedEpisode = Number(searchParams.get('ep') ?? 0)
  const mediaIdValue = useMemo(() => parseMediaId(mediaId), [mediaId])
  useTouchIntegrations(mediaIdValue === null ? null : `detail:${mediaIdValue}`)

  // A result is tagged with the title it answers, so the previous title can
  // never be drawn, or asked for sources, under the next one's address.
  const key = `${mediaIdValue}|${type}`
  const [result, setResult] = useState<Result | null>(null)
  const [attempt, setAttempt] = useState(0)
  const current = result?.key === key ? result : null

  useEffect(() => {
    if (mediaIdValue === null) return
    const controller = new AbortController()
    setResult(null)
    getMediaDetail(mediaIdValue, type, controller.signal)
      .then((res) => {
        if (!controller.signal.aborted) setResult({ key, data: res.data })
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        console.error('İçerik yüklenemedi', err)
        setResult({ key, failure: failureOf(err) })
      })
    return () => controller.abort()
  }, [attempt, key, mediaIdValue, type])

  const failure = mediaIdValue === null ? 'missing' : current != null && 'failure' in current ? current.failure : null
  useDocumentTitle(failure === null ? null : failure === 'missing' ? 'İçerik bulunamadı' : 'İçerik yüklenemedi')

  const back = (
    <Button variant="secondary" onClick={() => navigate(-1)}>
      Geri dön
    </Button>
  )
  const discover = (
    <Link
      to="/discover"
      className="inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-semibold text-primary-foreground"
    >
      Keşfet'e git
    </Link>
  )

  if (mediaIdValue === null) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          role="alert"
          title="Geçersiz içerik bağlantısı"
          description="Bu adres arşivdeki bir yapımı göstermiyor. Adresi kontrol edip tekrar dene ya da aramayı kullan."
          action={
            <>
              {discover}
              {back}
            </>
          }
        />
      </div>
    )
  }

  if (current == null) return <DetailSkeleton />

  if ('failure' in current) {
    const missing = current.failure === 'missing'
    return (
      <div className="page">
        <EmptyState
          as="h1"
          role="alert"
          title={missing ? 'İçerik bulunamadı' : 'İçerik yüklenemedi'}
          description={
            current.failure === 'missing'
              ? 'Bu yapım arşivden kaldırılmış ya da hiç eklenmemiş olabilir.'
              : FAILURE_COPY[current.failure]
          }
          action={
            <>
              {missing ? discover : <Button onClick={() => setAttempt((n) => n + 1)}>Tekrar dene</Button>}
              {back}
            </>
          }
        />
      </div>
    )
  }

  return (
    <MediaDetailView
      key={key}
      data={current.data}
      type={type}
      wantedSeason={wantedSeason}
      wantedEpisode={wantedEpisode}
    />
  )
}
