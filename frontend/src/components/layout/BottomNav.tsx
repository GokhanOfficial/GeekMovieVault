import { Link, useLocation } from 'react-router-dom'
import { cn } from '../../lib/utils'
import { PRIMARY_NAV, isActivePath } from '../../lib/nav'
import { useT } from '../../i18n'

export default function BottomNav() {
  const location = useLocation()
  const t = useT()

  return (
    <nav
      aria-label={t('nav.bottom')}
      className="fixed inset-x-0 bottom-0 z-bottom-nav bg-background/90 px-2 pb-[env(safe-area-inset-bottom)] backdrop-blur-xl md:hidden"
    >
      {/* `min-w-0` on the row and each item keeps the Turkish labels from
          pushing the last tab off a 320px phone. */}
      <div className="mx-auto flex min-w-0 max-w-md items-stretch justify-around">
        {PRIMARY_NAV.map((item) => {
          const Icon = item.icon
          const active = isActivePath(location.pathname, item.path)
          return (
            <Link
              key={item.path}
              to={item.path}
              className={cn(
                'flex min-h-16 min-w-0 flex-1 flex-col items-center justify-center gap-1 break-words rounded-md text-center text-2xs font-medium',
                active ? 'text-primary' : 'text-muted-foreground',
              )}
              aria-current={active ? 'page' : undefined}
            >
              <Icon size={22} strokeWidth={active ? 2.4 : 1.8} aria-hidden="true" />
              {item.label}
            </Link>
          )
        })}
      </div>
    </nav>
  )
}
