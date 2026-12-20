import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { Loader2 } from 'lucide-react'
import { getAddonTarget } from '../api/media'
import { Button } from '../components/ui/button'
import { EmptyState } from '../components/ui/empty-state'
import { useDocumentTitle } from '../hooks/useDocumentTitle'

/**
 * `/addon/:token` — resolve one addon card and continue to its detail page.
 *
 * This route exists because an addon's card id is not a media id. The alternative —
 * rendering the card as a normal MediaCard and linking straight to
 * `/media/{addon id}` — produces a detail page that 404s, and a card that goes
 * nowhere is exactly the failure this route prevents.
 *
 * Four outcomes, and all four are rendered:
 *   - resolved   → replace-navigate to the detail page, so Back returns to the home
 *                  page rather than bouncing through this route again;
 *   - live       → replace-navigate to `/live/:token`, the player for a live-TV
 *                  channel, which has no TMDB title at all;
 *   - unresolved → a small page saying so, with a way back. It must NOT silently
 *                  redirect to /home: the viewer clicked a specific title and is
 *                  owed an answer about THAT title;
 *   - failed     → the server's or the network's reason, also with a way back.
 */
export default function AddonPage() {
  const { token = '' } = useParams<{ token: string }>()
  const navigate = useNavigate()
  const [error, setError] = useState('')
  const [notFound, setNotFound] = useState(false)
  const [attempt, setAttempt] = useState(0)
  useDocumentTitle(notFound ? 'Başlık bulunamadı' : error ? 'Başlık açılamadı' : 'Başlık aranıyor')

  useEffect(() => {
    if (!token) {
      setNotFound(true)
      return
    }
    const controller = new AbortController()

    getAddonTarget(token, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        if (res.data?.live) {
          // A live-TV channel has no TMDB page to open: it plays from its own route,
          // identified by the same signed token. `replace` for the same reason as below.
          navigate(`/live/${encodeURIComponent(token)}`, {
            replace: true,
            state: { title: res.data.title ?? '' },
          })
          return
        }
        const mediaId = res.data?.media_id
        if (!mediaId) {
          // A 200 with no id is not a success. Treating it as one would navigate to
          // `/media/undefined`, which is the "goes nowhere" case in a different dress.
          setError('Eklenti bu kart için bir başlık göstermedi.')
          return
        }
        const type = res.data?.type
        // `replace: true` so the back button returns to the shelf, not to this
        // transient route.
        navigate(type ? `/media/${mediaId}?type=${type}` : `/media/${mediaId}`, { replace: true })
      })
      .catch((err) => {
        if (controller.signal.aborted) return
        const status = err?.response?.status
        if (status === 404) {
          setNotFound(true)
          return
        }
        console.error('Addon kartı çözümlenemedi', err)
        setError('Karta karşılık gelen başlığa şu anda ulaşılamıyor. Bağlantını kontrol edip tekrar dene.')
      })

    return () => controller.abort()
  }, [token, navigate, attempt])

  if (notFound) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          title="TMDB'de bulunamadı"
          description="Bu kartın gösterdiği başlık TMDB kataloğunda yok. Eklenti, başlığı başka bir kaynaktan getiriyor olabilir."
          action={<BackLink />}
        />
      </div>
    )
  }

  if (error) {
    return (
      <div className="page">
        <EmptyState
          as="h1"
          role="alert"
          title="Başlık açılamadı"
          description={error}
          action={
            <>
              <Button
                onClick={() => {
                  setError('')
                  setAttempt((n) => n + 1)
                }}
              >
                Tekrar dene
              </Button>
              <BackLink />
            </>
          }
        />
      </div>
    )
  }

  return (
    <div className="page" aria-busy="true">
      <EmptyState
        as="h1"
        role="status"
        title="Başlık açılıyor"
        description={
          <span className="flex items-center gap-3">
            <Loader2 className="h-5 w-5 shrink-0 animate-spin text-primary" aria-hidden="true" />
            Eklentideki kart TMDB kataloğuyla eşleştiriliyor.
          </span>
        }
      />
    </div>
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
