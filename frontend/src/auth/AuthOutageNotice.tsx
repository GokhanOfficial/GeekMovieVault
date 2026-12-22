import { useAuth } from './AuthContext'
import { Button } from '../components/ui/button'
import { cn } from '../lib/utils'
import { useT } from '../i18n'

/**
 * Shared notice for a session bootstrap outage.
 *
 * Shown in two places — the login page and the app shell — because the shell
 * must not redirect to /login on a bootstrapError: that outage is not a
 * "not logged in" state, and bouncing the user to a form they cannot use (or
 * rendering `null` for them) is the two ends of the same bug. One component
 * keeps the wording and the retry affordance identical in both.
 */
export default function AuthOutageNotice({ className }: { className?: string }) {
  const { bootstrapError, retryBootstrap, loading } = useAuth()
  const t = useT()
  if (!bootstrapError) return null

  return (
    <div
      role="alert"
      className={cn(
        'rounded-lg bg-destructive/10 p-5 shadow-[inset_0_0_0_1px_hsl(var(--destructive)/0.35)]',
        className,
      )}
    >
      <h2 className="font-display text-3xl font-bold leading-none text-destructive">
        {bootstrapError.title}
      </h2>
      <p className="mt-3 text-sm">
        {bootstrapError.detail}
      </p>
      <p className="mt-1 text-sm text-muted-foreground">
        {t('auth.outage.errorCode')} <strong>{bootstrapError.status ?? t('auth.outage.noConnection')}</strong>
        {bootstrapError.retryAfter ? t('auth.outage.retryAfter', { count: bootstrapError.retryAfter }) : ''}
      </p>
      <Button variant="secondary" size="sm" onClick={retryBootstrap} disabled={loading} className="mt-4">
        {loading ? t('auth.outage.retrying') : t('common.retry')}
      </Button>
    </div>
  )
}
