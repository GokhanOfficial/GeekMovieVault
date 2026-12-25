import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { getMediaDetail, toMediaType, type MediaDetail } from '../api/media'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import DetailSkeleton from '../components/detail/DetailSkeleton'
import MediaDetailView from '../components/detail/MediaDetailView'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useTouchIntegrations } from '../hooks/useTouchIntegrations'
import { useT } from '../i18n'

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

/** A season or episode number from the link; null when it names none. 0 is the specials. */
function parseNumber(raw: string | null): number | null {
  return raw && /^\d+$/.test(raw) ? Number(raw) : null
}

type Result = { key: string; data: MediaDetail } | { key: string; failure: Failure }

export default function MediaDetailPage() {
  const t = useT()
  const { mediaId } = useParams<{ mediaId: string }>()
  const [searchParams] = useSearchParams()
  const navigate = useNavigate()
  const type = toMediaType(searchParams.get('type'))
  const wantedSeason = parseNumber(searchParams.get('season'))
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
  useDocumentTitle(
    failure === null ? null : failure === 'missing' ? t('detail.page.notFoundTitle') : t('detail.page.loadFailedTitle'),
  )

  const back = (
    <Button variant="secondary" onClick={() => navigate(-1)}>
      {t('detail.page.back')}
    </Button>
  )
  const discover = (
    <Link
      to="/discover"
      className="inline-flex min-h-11 items-center rounded-full bg-primary px-5 text-sm font-semibold text-primary-foreground"
    >
      {t('detail.page.goDiscover')}
    </Link>
  )

  if (mediaIdValue === null) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          role="alert"
          title={t('detail.page.invalidTitle')}
          description={t('detail.page.invalidDescription')}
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
          title={missing ? t('detail.page.notFoundTitle') : t('detail.page.loadFailedTitle')}
          description={
            current.failure === 'missing'
              ? t('detail.page.missing')
              : t(`detail.page.${current.failure}`)
          }
          action={
            <>
              {missing ? discover : <Button onClick={() => setAttempt((n) => n + 1)}>{t('common.retry')}</Button>}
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
