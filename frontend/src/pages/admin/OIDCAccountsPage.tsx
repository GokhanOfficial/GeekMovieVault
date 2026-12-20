import { useEffect, useState } from 'react'
import { listOIDCAccounts, setOIDCApproval, type OIDCAccount } from '../../api/admin'
import { useAuth } from '../../auth/AuthContext'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { useDocumentTitle } from '../../hooks/useDocumentTitle'
import { describeError } from '../../lib/apiError'

export default function OIDCAccountsPage() {
  const { user } = useAuth()
  const [accounts, setAccounts] = useState<OIDCAccount[]>([])
  const [loading, setLoading] = useState(true)
  const [updating, setUpdating] = useState<number | null>(null)
  const [error, setError] = useState('')
  useDocumentTitle('Kullanıcılar')

  useEffect(() => {
    const controller = new AbortController()
    listOIDCAccounts(controller.signal)
      .then(({ data }) => { if (!controller.signal.aborted) setAccounts(data) })
      .catch(() => { if (!controller.signal.aborted) setError('Hesaplar yüklenemedi.') })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [])

  async function changeApproval(id: number, approved: boolean) {
    setUpdating(id)
    setError('')
    try {
      await setOIDCApproval(id, approved)
      setAccounts((current) => current.map((account) => account.id === id ? { ...account, approved } : account))
    } catch (err) {
      setError(describeError(err, 'Onay durumu güncellenemedi.'))
    } finally {
      setUpdating(null)
    }
  }

  return (
    <section aria-labelledby="oidc-accounts-title">
      <h2 id="oidc-accounts-title" className="text-xl font-semibold">Casdoor hesapları</h2>
      {loading && <p role="status" className="mt-4">Hesaplar yükleniyor…</p>}
      {error && <p role="alert" className="mt-4">{error}</p>}
      {!loading && !error && accounts.length === 0 && <p className="mt-4">Henüz hesap yok.</p>}
      <ul className="mt-4 divide-y divide-border">
        {accounts.map(({ id, email, username, approved, is_admin }) => {
          const isSelf = user !== null && user.id === id
          return (
            <li key={id} className="flex flex-wrap items-center justify-between gap-3 py-3">
              <div className="min-w-0 break-words">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="font-medium">{email ?? username}</p>
                  {is_admin && <Badge variant="secondary">Yönetici</Badge>}
                  {isSelf && <Badge variant="outline">Sen</Badge>}
                </div>
                <p className="text-sm text-muted-foreground">
                  {approved === null ? 'Casdoor bağlantısı yok' : approved ? 'Onaylı' : 'Onay bekliyor'}
                </p>
              </div>
              {approved !== null && (
                <Button
                  type="button"
                  variant="outline"
                  disabled={updating !== null || (isSelf && approved)}
                  title={isSelf && approved ? 'Kendi hesabınızın onayını kaldıramazsınız' : undefined}
                  onClick={() => void changeApproval(id, !approved)}
                >
                  {approved ? 'Erişimi kaldır' : 'Onayla'}
                </Button>
              )}
            </li>
          )
        })}
      </ul>
    </section>
  )
}
