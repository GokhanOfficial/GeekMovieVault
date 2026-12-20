import { Bookmark, Compass, Home, Search, Settings, SlidersHorizontal } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

export interface NavItem {
  path: string
  label: string
  icon: LucideIcon
}

/**
 * The four places a viewer goes. Favourites are a shelf inside the library, not
 * a fifth destination. The header shows search as a field instead of a tab; the
 * bottom bar shows all four.
 */
export const PRIMARY_NAV: NavItem[] = [
  { path: '/home', label: 'Anasayfa', icon: Home },
  { path: '/search', label: 'Ara', icon: Search },
  { path: '/discover', label: 'Keşfet', icon: Compass },
  { path: '/library', label: 'Kütüphane', icon: Bookmark },
]

export const SETTINGS_NAV: NavItem = { path: '/settings', label: 'Ayarlar', icon: SlidersHorizontal }
export const ADMIN_NAV: NavItem = { path: '/admin', label: 'Yönetim', icon: Settings }

/** What the account menu offers; the panel is only listed for admins. */
export function accountItemsFor(isAdmin: boolean): NavItem[] {
  return isAdmin ? [SETTINGS_NAV, ADMIN_NAV] : [SETTINGS_NAV]
}

export function isActivePath(pathname: string, path: string): boolean {
  if (path === '/home') return pathname === '/home' || pathname === '/'
  if (path === '/library' && (pathname === '/favorites' || pathname.startsWith('/favorites/'))) return true
  return pathname === path || pathname.startsWith(`${path}/`)
}
