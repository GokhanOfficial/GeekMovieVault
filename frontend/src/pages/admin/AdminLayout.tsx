import { ArrowLeft } from 'lucide-react'
import { Link, NavLink, Navigate, Outlet, useLocation } from 'react-router-dom'
import { useAuth } from '../../auth/AuthContext'
import AuthOutageNotice from '../../auth/AuthOutageNotice'
import { useDocumentTitle } from '../../hooks/useDocumentTitle'
import { cn } from '../../lib/utils'

/** The panel's tabs. Kept here so the nav and the routes in App.tsx stay one edit apart. */
const ADMIN_TABS = [
  { to: '/admin', label: 'Genel bakış', end: true },
  { to: '/admin/users', label: 'Kullanıcılar', end: false },
  { to: '/admin/manifests', label: 'Manifestler', end: false },
]

export default function AdminLayout() {
  const { user, loading, bootstrapError } = useAuth()
  const location = useLocation()
  const authorized = Boolean(!loading && !bootstrapError && user && !user.pending_approval && user.is_admin)
  const forbidden = Boolean(!loading && !bootstrapError && user && !user.pending_approval && !user.is_admin)

  useDocumentTitle(forbidden ? 'Yetkisiz erişim' : 'Yönetim', !authorized)

  if (loading) {
    return <p role="status" className="page">Yönetim oturumu yükleniyor…</p>
  }

  if (bootstrapError) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-background p-4">
        <div className="w-full max-w-md">
          <AuthOutageNotice />
        </div>
      </div>
    )
  }

  if (!user || user.pending_approval) {
    return <Navigate to="/login" replace state={{ from: location.pathname + location.search }} />
  }

  if (!user.is_admin) {
    return (
      <div className="page">
        <div className="mx-auto max-w-md py-12">
          <h1 className="page-title">Yönetici yetkisi gerekiyor</h1>
          <p role="alert" className="mt-4 text-muted-foreground">
            Bu alana yalnızca yetkili yöneticiler erişebilir.
          </p>
          <div className="mt-6">
            <Link
              to="/home"
              className="inline-flex min-h-11 items-center gap-2 rounded-full bg-primary px-5 py-2 text-sm font-semibold text-primary-foreground transition-colors hover:bg-primary/90"
            >
              <ArrowLeft className="h-4 w-4" aria-hidden="true" />
              Anasayfaya dön
            </Link>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <h1 className="page-title">Yönetim</h1>

      <nav
        aria-label="Yönetim sekmeleri"
        className="mb-10 mt-6 flex gap-5 border-b border-border/70 sm:gap-8 lg:mb-12"
      >
        {ADMIN_TABS.map((tab) => (
          <NavLink
            key={tab.to}
            to={tab.to}
            end={tab.end}
            className={({ isActive }) =>
              cn(
                '-mb-px flex min-h-12 items-center whitespace-nowrap border-b-2 font-display text-2xl font-bold leading-none transition-colors sm:text-3xl',
                isActive
                  ? 'border-primary text-foreground'
                  : 'border-transparent text-muted-foreground hover:text-foreground',
              )
            }
          >
            {tab.label}
          </NavLink>
        ))}
      </nav>

      <Outlet />
    </div>
  )
}
