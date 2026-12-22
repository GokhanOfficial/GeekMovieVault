import { useLocation } from 'react-router-dom'
import { useAuth } from '../auth/AuthContext'
import AuthOutageNotice from '../auth/AuthOutageNotice'
import ProjectorScene from '../auth/ProjectorScene'
import Brand from '../components/layout/Brand'
import { Button } from '../components/ui/button'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { translateDynamic, useT, type MessageKey } from '../i18n'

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

const callbackErrors: Record<string, MessageKey> = {
  cancelled: 'auth.callback.cancelled',
  expired: 'auth.callback.expired',
  failed: 'auth.callback.failed',
  email: 'auth.callback.email',
  unavailable: 'auth.callback.unavailable',
}

export default function LoginPage() {
  const location = useLocation()
  const { user, logout } = useAuth()
  const from = (location.state as { from?: string } | null)?.from ?? '/home'
  const result = new URLSearchParams(location.search).get('oidc')
  const t = useT()
  const error = result && Object.prototype.hasOwnProperty.call(callbackErrors, result) ? translateDynamic(callbackErrors[result]) : null
  useDocumentTitle(t('auth.login.documentTitle'))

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
        {error && <p role="alert" className="mt-6 text-sm font-semibold text-destructive">{error}</p>}
        {user?.pending_approval ? (
          <div className="mt-7 space-y-3">
            <a href="/home" className={primaryLink}>{t('auth.login.checkApproval')}</a>
            <Button type="button" variant="ghost" className="w-full" onClick={logout}>{t('auth.logout')}</Button>
          </div>
        ) : (
          <a className={primaryLink + ' mt-7'} href={'/api/auth/oidc/start?' + new URLSearchParams({ return_to: from })}>
            {t('auth.login.withCasdoor')}
          </a>
        )}
      </div>
    </ProjectorScene>
  )
}
