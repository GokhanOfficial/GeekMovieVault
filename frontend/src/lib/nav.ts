import { Bookmark, Compass, Home, Search, Settings, SlidersHorizontal } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { translateDynamic, type MessageKey } from '../i18n'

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
/** `label` is read on access, so it follows the language of the render reading it. */
function item(path: string, key: MessageKey, icon: LucideIcon): NavItem {
  return {
    path,
    icon,
    get label() {
      return translateDynamic(key) ?? key
    },
  }
}

export const PRIMARY_NAV: NavItem[] = [
  item('/home', 'nav.home', Home),
  item('/search', 'nav.search', Search),
  item('/discover', 'nav.discover', Compass),
  item('/library', 'nav.library', Bookmark),
]

export const SETTINGS_NAV: NavItem = item('/settings', 'nav.settings', SlidersHorizontal)
export const ADMIN_NAV: NavItem = item('/admin', 'nav.admin', Settings)

/** What the account menu offers; the panel is only listed for admins. */
export function accountItemsFor(isAdmin: boolean): NavItem[] {
  return isAdmin ? [SETTINGS_NAV, ADMIN_NAV] : [SETTINGS_NAV]
}

export function isActivePath(pathname: string, path: string): boolean {
  if (path === '/home') return pathname === '/home' || pathname === '/'
  if (path === '/library' && (pathname === '/favorites' || pathname.startsWith('/favorites/'))) return true
  return pathname === path || pathname.startsWith(`${path}/`)
}
