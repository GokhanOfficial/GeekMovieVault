import { useEffect } from 'react'
import { Routes, Route, Navigate } from 'react-router-dom'
import { AuthProvider, useAuth } from './auth/AuthContext'
import { I18nProvider } from './i18n'
import AppLayout from './components/layout/AppLayout'
import ErrorBoundary from './components/layout/ErrorBoundary'
import RouteLoading from './components/layout/RouteLoading'
import { lazyRoute } from './lib/lazyRoute'
import LoginPage from './pages/LoginPage'
import HomePage from './pages/HomePage'
import NotFoundPage from './pages/NotFoundPage'

// Out of the first download, so the sign-in and home pages do not wait for them;
// RoutePreloader fetches them right after.
const SearchPage = lazyRoute(() => import('./pages/SearchPage'))
const BrowsePage = lazyRoute(() => import('./pages/BrowsePage'))
const MediaDetailPage = lazyRoute(() => import('./pages/MediaDetailPage'))
const LibraryPage = lazyRoute(() => import('./pages/LibraryPage'))
const AddonPage = lazyRoute(() => import('./pages/AddonPage'))
const SettingsPage = lazyRoute(() => import('./pages/SettingsPage'))
const LivePage = lazyRoute(() => import('./pages/LivePage'))
const AdminLayout = lazyRoute(() => import('./pages/admin/AdminLayout'))
const AdminOverviewPage = lazyRoute(() => import('./pages/admin/AdminOverviewPage'), <RouteLoading nested />)
const AdminUsersPage = lazyRoute(() => import('./pages/admin/AccountsPage'), <RouteLoading nested />)
const ManifestsPage = lazyRoute(() => import('./pages/admin/ManifestsPage'), <RouteLoading nested />)

const VIEWER_ROUTES = [MediaDetailPage, BrowsePage, SearchPage, LibraryPage, SettingsPage, AddonPage, LivePage]
const ADMIN_ROUTES = [AdminLayout, AdminOverviewPage, AdminUsersPage, ManifestsPage]

/** Asks for the pages' code before the shelves ask for their artwork, so a click never waits behind it. */
function RoutePreloader() {
  const { user } = useAuth()
  const viewer = user !== null && !user.pending_approval
  const admin = viewer && user.is_admin

  useEffect(() => {
    if (viewer) VIEWER_ROUTES.forEach((route) => void route.preload())
  }, [viewer])
  useEffect(() => {
    if (admin) ADMIN_ROUTES.forEach((route) => void route.preload())
  }, [admin])

  return null
}

function App() {
  return (
    <ErrorBoundary>
      <I18nProvider>
        <AuthProvider>
          <RoutePreloader />
          <Routes>
            <Route path="/login" element={<LoginPage />} />
            <Route element={<AppLayout />}>
              <Route path="/" element={<Navigate to="/home" replace />} />
              <Route path="/home" element={<HomePage />} />
              <Route path="/search" element={<SearchPage />} />
              <Route path="/discover" element={<BrowsePage />} />
              <Route path="/library" element={<LibraryPage />} />
              {/* Favourites are a shelf of the library; old links still land there. */}
              <Route path="/favorites" element={<Navigate to="/library?tab=favorites" replace />} />
              <Route path="/settings" element={<SettingsPage />} />
              <Route path="/media/:mediaId" element={<MediaDetailPage />} />
              {/* An addon card's id is not a media id, so it cannot go to /media/:id.
                  This route resolves the card's signed token and continues to the
                  detail page; see pages/AddonPage.tsx. */}
              <Route path="/addon/:token" element={<AddonPage />} />
              <Route path="/live/:token" element={<LivePage />} />
              <Route path="/admin" element={<AdminLayout />}>
                {/* No catch-all here: an unknown admin path is a not-found page, not
                    the overview under the wrong address. */}
                <Route path="users" element={<AdminUsersPage />} />
                <Route path="manifests" element={<ManifestsPage />} />
                <Route index element={<AdminOverviewPage />} />
              </Route>
              <Route path="*" element={<NotFoundPage />} />
            </Route>
          </Routes>
        </AuthProvider>
      </I18nProvider>
    </ErrorBoundary>
  )
}

export default App
