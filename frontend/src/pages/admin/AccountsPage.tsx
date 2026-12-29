import { useCallback, useEffect, useRef, useState } from 'react'
import { listAccounts, setAccountApproval, type Account } from '../../api/admin'
import { useAuth } from '../../auth/AuthContext'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { useDocumentTitle } from '../../hooks/useDocumentTitle'
import { useRevalidateOnFocus } from '../../hooks/useRevalidateOnFocus'
import { describeError } from '../../lib/apiError'
import { useT } from '../../i18n'

export default function AccountsPage() {
  const { user } = useAuth()
  const [accounts, setAccounts] = useState<Account[]>([])
  const [loading, setLoading] = useState(true)
  const [updating, setUpdating] = useState<number | null>(null)
  // What went wrong, as facts: the sentence is written at render.
  const [error, setError] = useState<{ key: 'loadFailed' } | { key: 'updateFailed'; cause: unknown } | null>(null)
  const t = useT()
  useDocumentTitle(t('admin.users.documentTitle'))
  const errorText =
    error &&
    (error.key === 'loadFailed'
      ? t('admin.users.loadFailed')
      : describeError(error.cause, t('admin.users.updateFailed')))

  const controllerRef = useRef<AbortController | null>(null)
  const requestSeqRef = useRef(0)

  const invalidateReads = useCallback(() => {
    requestSeqRef.current += 1
    controllerRef.current?.abort()
    controllerRef.current = null
  }, [])

  const load = useCallback((silent: boolean) => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    const seq = ++requestSeqRef.current
    listAccounts(controller.signal, silent ? { background: true } : undefined)
      .then(({ data }) => {
        if (!controller.signal.aborted && controllerRef.current === controller && requestSeqRef.current === seq) {
          setAccounts(data)
        }
      })
      .catch(() => {
        if (!silent && !controller.signal.aborted && controllerRef.current === controller && requestSeqRef.current === seq) {
          setError({ key: 'loadFailed' })
        }
      })
      .finally(() => {
        if (!controller.signal.aborted && controllerRef.current === controller && requestSeqRef.current === seq) {
          setLoading(false)
        }
      })
  }, [])

  useEffect(() => {
    load(false)
    return () => controllerRef.current?.abort()
  }, [load])

  useRevalidateOnFocus(() => load(true), { enabled: !loading && updating === null })

  async function changeApproval(id: number, approved: boolean) {
    setUpdating(id)
    setError(null)
    invalidateReads()
    try {
      await setAccountApproval(id, approved)
      invalidateReads()
      setAccounts((current) => current.map((account) => account.id === id ? { ...account, approved } : account))
    } catch (err) {
      setError({ key: 'updateFailed', cause: err })
    } finally {
      setUpdating(null)
    }
  }

  return (
    <section aria-labelledby="accounts-title">
      <h2 id="accounts-title" className="text-xl font-semibold">{t('admin.users.title')}</h2>
      {loading && <p role="status" className="mt-4">{t('admin.users.loading')}</p>}
      {error && <p role="alert" className="mt-4">{errorText}</p>}
      {!loading && !error && accounts.length === 0 && <p className="mt-4">{t('admin.users.empty')}</p>}
      <ul className="mt-4 divide-y divide-border">
        {accounts.map(({ id, email, username, approved, is_admin }) => {
          const isSelf = user !== null && user.id === id
          return (
            <li key={id} className="flex flex-wrap items-center justify-between gap-3 py-3">
              <div className="min-w-0 break-words">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="font-medium">{email ?? username}</p>
                  {is_admin && <Badge variant="secondary">{t('admin.users.admin')}</Badge>}
                  {isSelf && <Badge variant="outline">{t('admin.users.you')}</Badge>}
                </div>
                <p className="text-sm text-muted-foreground">
                  {approved === null
                    ? t('admin.users.noLink')
                    : approved
                      ? t('admin.users.approved')
                      : t('admin.users.pending')}
                </p>
              </div>
              {approved !== null && (
                <Button
                  type="button"
                  variant="outline"
                  disabled={updating !== null || (isSelf && approved)}
                  title={isSelf && approved ? t('admin.users.selfRevoke') : undefined}
                  onClick={() => void changeApproval(id, !approved)}
                >
                  {approved ? t('admin.users.revoke') : t('admin.users.approve')}
                </Button>
              )}
            </li>
          )
        })}
      </ul>
    </section>
  )
}
