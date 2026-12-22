import { ArrowLeft } from 'lucide-react'
import { Link, NavLink, Navigate, Outlet, useLocation } from 'react-router-dom'
import { useAuth } from '../../auth/AuthContext'
import AuthOutageNotice from '../../auth/AuthOutageNotice'
import { useDocumentTitle } from '../../hooks/useDocumentTitle'
import { cn } from '../../lib/utils'
import { useT } from '../../i18n'

/** The panel's tabs. Kept here so the nav and the routes in App.tsx stay one edit apart. */
const ADMIN_TABS = [
  { to: '/admin', id: 'overview', end: true },
  { to: '/admin/users', id: 'users', end: false },
  { to: '/admin/manifests', id: 'manifests', end: false },
] as const

export default function AdminLayout() {
  const { user, loading, bootstrapError } = useAuth()
  const location = useLocation()
  const t = useT()
  const authorized = Boolean(!loading && !bootstrapError && user && !user.pending_approval && user.is_admin)
  const forbidden = Boolean(!loading && !bootstrapError && user && !user.pending_approval && !user.is_admin)

  useDocumentTitle(forbidden ? t('admin.layout.forbiddenDocumentTitle') : t('admin.layout.title'), !authorized)

  if (loading) {
    return <p role="status" className="page">{t('admin.layout.loading')}</p>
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
          <h1 className="page-title">{t('admin.layout.forbiddenTitle')}</h1>
          <p role="alert" className="mt-4 text-muted-foreground">
            {t('admin.layout.forbiddenDescription')}
          </p>
          <div className="mt-6">
            <Link
              to="/home"
              className="inline-flex min-h-11 items-center gap-2 rounded-full bg-primary px-5 py-2 text-sm font-semibold text-primary-foreground transition-colors hover:bg-primary/90"
            >
              <ArrowLeft className="h-4 w-4" aria-hidden="true" />
              {t('admin.layout.home')}
            </Link>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="page">
      <h1 className="page-title">{t('admin.layout.title')}</h1>

      <nav
        aria-label={t('admin.layout.tabsLabel')}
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
            {t(`admin.layout.tabs.${tab.id}`)}
          </NavLink>
        ))}
      </nav>

      <Outlet />
    </div>
  )
}
