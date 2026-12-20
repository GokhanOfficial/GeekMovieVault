import { useLocation } from 'react-router-dom'
import { useAuth } from '../auth/AuthContext'
import AuthOutageNotice from '../auth/AuthOutageNotice'
import ProjectorScene from '../auth/ProjectorScene'
import Brand from '../components/layout/Brand'
import { Button } from '../components/ui/button'
import { useDocumentTitle } from '../hooks/useDocumentTitle'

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

const callbackErrors: Record<string, string> = {
  cancelled: 'Casdoor girişi iptal edildi. Yeniden deneyebilirsin.',
  expired: 'Giriş isteğinin süresi doldu. Casdoor ile yeniden başla.',
  failed: 'Casdoor girişi tamamlanamadı. Yeniden deneyebilirsin.',
  email: 'İlk giriş için Casdoor’da e-posta adresini doğrula ve tekrar dene.',
  unavailable: 'Giriş şu anda tamamlanamıyor. Biraz sonra yeniden dene.',
}

export default function LoginPage() {
  const location = useLocation()
  const { user, logout } = useAuth()
  const from = (location.state as { from?: string } | null)?.from ?? '/home'
  const result = new URLSearchParams(location.search).get('oidc')
  const error = result && Object.prototype.hasOwnProperty.call(callbackErrors, result) ? callbackErrors[result] : null
  useDocumentTitle('Giriş')

  return (
    <ProjectorScene
      running={false}
      header={<Brand />}
      aside={
        <p className="display-title pointer-events-none mt-12 hidden px-4 text-6xl [@media(min-height:780px)]:block lg:absolute lg:bottom-[8vh] lg:left-[var(--gutter)] lg:mt-0 lg:px-0 lg:text-[clamp(4rem,5.6vw,6.5rem)] lg:[@media(max-width:1179px)]:hidden">
          Kaldığın yerden
          <br />
          devam et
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
          {user?.pending_approval ? 'Onay bekleniyor' : 'Giriş yap'}
        </h1>
        <p className="mt-2 text-muted-foreground">
          {user?.pending_approval
            ? 'Film ve dizilere erişmek için hesabının bir yönetici tarafından onaylanması gerekiyor.'
            : 'Film ve dizilerin seni bekliyor.'}
        </p>
        <AuthOutageNotice className="mt-6" />
        {error && <p role="alert" className="mt-6 text-sm font-semibold text-destructive">{error}</p>}
        {user?.pending_approval ? (
          <div className="mt-7 space-y-3">
            <a href="/home" className={primaryLink}>Onay durumunu kontrol et</a>
            <Button type="button" variant="ghost" className="w-full" onClick={logout}>Çıkış yap</Button>
          </div>
        ) : (
          <a className={primaryLink + ' mt-7'} href={'/api/auth/oidc/start?' + new URLSearchParams({ return_to: from })}>
            Casdoor ile giriş yap
          </a>
        )}
      </div>
    </ProjectorScene>
  )
}
