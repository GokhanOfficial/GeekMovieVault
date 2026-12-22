import { useSyncExternalStore } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import { useAuth } from '../auth/AuthContext'
import AuthOutageNotice from '../auth/AuthOutageNotice'
import LoginForm, { FormErrors } from '../auth/LoginForm'
import ProjectorScene from '../auth/ProjectorScene'
import { getSessionNotice, subscribeSessionNotice } from '../auth/sessionNotice'
import Brand from '../components/layout/Brand'
import { Button } from '../components/ui/button'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useT } from '../i18n'

const LIT_TOKENS = {
  '--background': '36 60% 97%',
  '--foreground': '272 45% 11%',
  '--primary': '272 45% 13%',
  '--primary-foreground': '36 70% 95%',
  '--muted-foreground': '285 18% 31%',
  '--input': '278 14% 48%',
  '--ring': '272 60% 30%',
  '--destructive': '350 78% 35%',
} as React.CSSProperties

const primaryLink = 'inline-flex min-h-11 w-full items-center justify-center rounded-full bg-primary px-5 py-2 text-sm font-semibold text-primary-foreground hover:bg-primary/90'

export default function LoginPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const { user, loading, bootstrapError, logout } = useAuth()
  const notice = useSyncExternalStore(subscribeSessionNotice, getSessionNotice)
  const from = (location.state as { from?: string } | null)?.from ?? '/home'
  // The security settings send a signed-in viewer here to confirm who they are.
  const reauthenticate = new URLSearchParams(location.search).get('refresh') === '1'
  const t = useT()
  useDocumentTitle(t('auth.login.documentTitle'))

  if (user && !user.pending_approval && !reauthenticate) return <Navigate to={from} replace />

  return (
    <ProjectorScene
      running={false}
      header={<Brand />}
      aside={
        <p className="display-title pointer-events-none mt-12 hidden px-4 text-6xl [@media(min-height:780px)]:block lg:absolute lg:bottom-[8vh] lg:left-[var(--gutter)] lg:mt-0 lg:px-0 lg:text-[clamp(4rem,5.6vw,6.5rem)] lg:[@media(max-width:1179px)]:hidden">
          {t('auth.login.sloganTop')}
          <br />
          {t('auth.login.sloganBottom')}
        </p>
      }
    >
      <div
        className="rounded-art p-6 text-foreground [color-scheme:light] sm:p-9 lg:p-10"
        style={{
          ...LIT_TOKENS,
          background:
            'radial-gradient(120% 120% at 45% 40%, hsl(38 90% 93%), hsl(35 62% 84%) 62%, hsl(30 48% 74%))',
          boxShadow: '0 0 140px 12px hsl(34 92% 62% / 0.34)',
        }}
      >
        <h1 className="display-title text-[clamp(3rem,7vw,4.25rem)]">
          {t(user?.pending_approval ? 'auth.login.pendingTitle' : 'auth.login.title')}
        </h1>
        <p className="mt-2 text-muted-foreground">
          {t(user?.pending_approval ? 'auth.login.pendingText' : 'auth.login.text')}
        </p>
        <AuthOutageNotice className="mt-6" />
        {user?.pending_approval ? (
          <div className="mt-7 space-y-3">
            {notice === 'logoutFailed' && <FormErrors errors={['auth.session.logoutFailed']} />}
            <a href="/home" className={primaryLink}>{t('auth.login.checkApproval')}</a>
            <Button type="button" variant="ghost" className="w-full" onClick={() => void logout()}>{t('auth.logout')}</Button>
          </div>
        ) : (
          !loading && !bootstrapError && (
            <LoginForm reauthenticate={reauthenticate} onSignedIn={() => navigate(from, { replace: true })} />
          )
        )}
      </div>
    </ProjectorScene>
  )
}
