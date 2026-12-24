import { Fragment, Suspense, useEffect, useState } from 'react'
import { Link, Outlet, useLocation, useNavigate, useNavigationType } from 'react-router-dom'
import { Search } from 'lucide-react'
import { useAuth } from '../../auth/AuthContext'
import { useTouchIntegrations } from '../../hooks/useTouchIntegrations'
import AuthOutageNotice from '../../auth/AuthOutageNotice'
import SessionNoticeBar from '../../auth/SessionNoticeBar'
import { cn } from '../../lib/utils'
import { PRIMARY_NAV, isActivePath } from '../../lib/nav'
import AccountMenu from './AccountMenu'
import BottomNav from './BottomNav'
import Brand from './Brand'
import ErrorBoundary from './ErrorBoundary'
import SearchPalette from './SearchPalette'
import { useLanguage, useT } from '../../i18n'

const HEADER_NAV = PRIMARY_NAV.filter((item) => item.path !== '/search')

function isTyping(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName))
}

export default function AppLayout() {
  const { user, loading, bootstrapError, logout } = useAuth()
  const location = useLocation()
  const navigate = useNavigate()
  const t = useT()
  const language = useLanguage()
  // Once the viewer is signed in and approved; the server decides if a sync is due.
  useTouchIntegrations(user && !user.pending_approval ? 'app' : null)
  const navigationType = useNavigationType()
  const [scrolled, setScrolled] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)

  useEffect(() => {
    if (loading || bootstrapError) return
    if ((!user || user.pending_approval) && location.pathname !== '/login') {
      // Remember what was asked for, so signing in continues there.
      navigate('/login', { state: { from: location.pathname + location.search } })
    }
  }, [user, loading, bootstrapError, location.pathname, location.search, navigate])

  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 24)
    onScroll()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

  // A new page starts at its top. Back/forward (POP) keeps the browser's own
  // restored offset.
  useEffect(() => {
    if (navigationType !== 'POP') window.scrollTo({ top: 0, behavior: 'instant' })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [location.pathname])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const combo = (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k'
      if (combo || (event.key === '/' && !isTyping(event.target))) {
        event.preventDefault()
        setSearchOpen(true)
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  if (loading) {
    return (
      <div className="flex h-dvh items-center justify-center bg-background" role="status" aria-label={t('common.loading')}>
        <div className="h-9 w-9 animate-spin rounded-full border-[3px] border-primary border-t-transparent" />
      </div>
    )
  }

  // A server that cannot answer /auth/me is not the same as a signed-out user.
  // Redirecting here would drop the user on a login form they cannot use, and
  // returning null for them left a white page; both are what the outage notice
  // and its retry button exist to replace.
  if (bootstrapError) {
    return (
      <div className="flex min-h-dvh items-center justify-center bg-background p-4">
        <div className="w-full max-w-md">
          <AuthOutageNotice />
        </div>
      </div>
    )
  }

  if (!user || user.pending_approval) return null

  return (
    <div className="isolate min-h-dvh text-foreground">
      <a
        href="#main"
        className="sr-only z-skip-link focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:rounded-lg focus:bg-primary focus:px-4 focus:py-2 focus:text-sm focus:font-semibold focus:text-primary-foreground"
      >
        {t('nav.skipToContent')}
      </a>

      <header
        className={cn(
          'gutter fixed inset-x-0 top-0 z-header flex h-[var(--header-h)] items-center gap-4 transition-[background-color,backdrop-filter] duration-300 md:gap-8',
          scrolled ? 'bg-background/80 backdrop-blur-xl' : 'before:pointer-events-none before:absolute before:inset-x-0 before:top-0 before:-z-10 before:h-24 before:bg-gradient-to-b before:from-background/90 before:via-background/55 before:to-transparent',
        )}
      >
        <Link to="/home" className="rounded-md" aria-label={t('nav.homeLink')}>
          <Brand />
        </Link>

        <nav aria-label={t('nav.main')} className="hidden items-center gap-1 md:flex">
          {HEADER_NAV.map((item) => {
            const active = isActivePath(location.pathname, item.path)
            return (
              <Link
                key={item.path}
                to={item.path}
                aria-current={active ? 'page' : undefined}
                className={cn(
                  'flex min-h-11 items-center rounded-md px-3 font-medium transition-colors',
                  active ? 'text-primary' : 'text-foreground/85 hover:text-foreground',
                )}
              >
                {item.label}
              </Link>
            )
          })}
        </nav>

        <div className="ml-auto flex items-center gap-3">
          <button
            type="button"
            onClick={() => setSearchOpen(true)}
            className="flex h-11 w-11 items-center justify-center gap-3 rounded-full bg-background/60 text-sm text-foreground/85 shadow-[inset_0_0_0_1px_hsl(var(--foreground)/0.14)] backdrop-blur-md transition-colors hover:bg-background/80 hover:text-foreground lg:w-72 lg:justify-start lg:px-4"
            aria-label={t('search.archive')}
            aria-haspopup="dialog"
            aria-keyshortcuts="/ Control+K"
          >
            <Search className="h-4 w-4 shrink-0" aria-hidden="true" />
            <span className="hidden min-w-0 truncate lg:inline">{t('nav.searchButton')}</span>
            <kbd className="ml-auto hidden rounded-sm bg-foreground/10 px-1.5 font-sans text-xs lg:inline" aria-hidden="true">
              /
            </kbd>
          </button>
          <AccountMenu user={user} onLogout={() => void logout()} />
        </div>
      </header>

      <main id="main" className="flex min-h-dvh flex-col pb-[calc(4.5rem+env(safe-area-inset-bottom))] md:pb-0">
        <ErrorBoundary resetKey={location.pathname}>
          <Suspense fallback={<div className="page py-12 text-muted-foreground" role="status">{t('common.loadingEllipsis')}</div>}>
            {/* A page fetched in the old language is mounted again: a slow dictionary or
                a rolled-back save can switch after the viewer has left the settings.
                The settings page itself stays, so the picker keeps focus. */}
            <Fragment key={location.pathname === '/settings' ? 'settings' : language}>
              <Outlet />
            </Fragment>
          </Suspense>
        </ErrorBoundary>
      </main>

      <SessionNoticeBar />
      <BottomNav />
      <SearchPalette open={searchOpen} onClose={() => setSearchOpen(false)} />
    </div>
  )
}
