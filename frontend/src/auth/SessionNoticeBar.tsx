import { useEffect, useSyncExternalStore } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { X } from 'lucide-react'
import { Button } from '../components/ui/button'
import { useT } from '../i18n'
import { useAuth } from './AuthContext'
import { getSessionNotice, setSessionNotice, subscribeSessionNotice } from './sessionNotice'

/** Says that the session ended or the server is away, without leaving the page. */
export default function SessionNoticeBar() {
  const notice = useSyncExternalStore(subscribeSessionNotice, getSessionNotice)
  const { setUser } = useAuth()
  const navigate = useNavigate()
  const location = useLocation()
  const t = useT()

  // A failure from before this shell was on screen is not news for this viewer.
  useEffect(() => () => setSessionNotice(null), [])

  if (!notice) return null

  const signIn = () => {
    setUser(null)
    navigate('/login', { state: { from: location.pathname + location.search } })
  }

  return (
    <div
      role="alert"
      className="fixed inset-x-4 bottom-[calc(5rem+env(safe-area-inset-bottom))] z-header mx-auto flex max-w-xl flex-wrap items-center gap-x-4 gap-y-2 rounded-lg bg-popover p-3 pl-5 shadow-panel md:bottom-6"
    >
      <p className="min-w-0 flex-1 basis-56 text-sm">{t(`auth.session.${notice}`)}</p>
      {notice === 'expired' && (
        <Button size="sm" onClick={signIn}>
          {t('auth.session.signIn')}
        </Button>
      )}
      <Button variant="ghost" size="icon" aria-label={t('auth.session.dismiss')} onClick={() => setSessionNotice(null)}>
        <X className="h-4 w-4" aria-hidden="true" />
      </Button>
    </div>
  )
}
