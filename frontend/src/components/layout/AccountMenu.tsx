import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { KeyRound, LogOut } from 'lucide-react'
import type { User } from '../../api/auth'
import { useAuthConfig } from '../../hooks/useAuthConfig'
import { accountItemsFor } from '../../lib/nav'
import { upper, useT } from '../../i18n'

export default function AccountMenu({ user, onLogout }: { user: User; onLogout: () => void }) {
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const buttonRef = useRef<HTMLButtonElement>(null)
  const location = useLocation()
  const t = useT()
  const portal = useAuthConfig()?.portal_settings_url
  const name = user.display_name || user.username

  useEffect(() => setOpen(false), [location.pathname])

  useEffect(() => {
    if (!open) return
    const onPointer = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setOpen(false)
      buttonRef.current?.focus()
    }
    document.addEventListener('pointerdown', onPointer)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('pointerdown', onPointer)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  return (
    <div ref={rootRef} className="relative">
      <button
        ref={buttonRef}
        type="button"
        onClick={() => setOpen((value) => !value)}
        aria-expanded={open}
        aria-controls="account-menu"
        aria-label={t('nav.accountMenu', { name })}
        className="flex h-11 w-11 items-center justify-center rounded-full bg-background/60 font-display text-xl font-bold shadow-[inset_0_0_0_1px_hsl(var(--foreground)/0.14)] backdrop-blur-md transition-colors hover:bg-background/80"
      >
        {upper(name.charAt(0))}
      </button>

      {open && (
        <div
          id="account-menu"
          className="absolute right-0 top-full mt-2 w-60 animate-fade-in rounded-lg bg-popover p-2 shadow-panel"
        >
          <p className="truncate px-3 pb-2 pt-1.5 text-sm text-muted-foreground">{name}</p>
          <nav aria-label={t('nav.account')} className="flex flex-col">
            {accountItemsFor(Boolean(user.is_admin)).map((item) => {
              const Icon = item.icon
              return (
                <Link
                  key={item.path}
                  to={item.path}
                  className="flex min-h-11 items-center gap-3 rounded-md px-3 text-sm font-medium hover:bg-accent"
                >
                  <Icon className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
                  {item.label}
                </Link>
              )
            })}
            {portal && (
              <a
                href={portal}
                className="flex min-h-11 items-center gap-3 rounded-md px-3 text-sm font-medium hover:bg-accent"
              >
                <KeyRound className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
                {t('auth.security.open')}
              </a>
            )}
            <button
              type="button"
              onClick={onLogout}
              className="flex min-h-11 items-center gap-3 rounded-md px-3 text-left text-sm font-medium hover:bg-accent"
            >
              <LogOut className="h-4 w-4 text-muted-foreground" aria-hidden="true" />
              {t('auth.logout')}
            </button>
          </nav>
        </div>
      )}
    </div>
  )
}
