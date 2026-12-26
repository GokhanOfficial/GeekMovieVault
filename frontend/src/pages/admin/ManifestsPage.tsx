import { useCallback, useEffect, useRef, useState } from 'react'
import { Plus } from 'lucide-react'
import {
  approveManifestHashes,
  createManifest,
  deleteManifest,
  listManifests,
  setManifestCatalogsEnabled,
  setManifestProviderEnabled,
  syncManifest,
  updateManifest,
  type Manifest,
  type ManifestCreate,
  type ManifestProvider,
} from '../../api/admin'
import { HashMismatchBanner } from '../../components/admin/HashMismatchBanner'
import { ManifestSection } from '../../components/admin/ManifestSection'
import { hostOf } from '../../components/admin/format'
import { Button } from '../../components/ui/button'
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '../../components/ui/dialog'
import { EmptyState } from '../../components/ui/empty-state'
import { Input } from '../../components/ui/input'
import { Skeleton } from '../../components/ui/skeleton'
import { useDocumentTitle } from '../../hooks/useDocumentTitle'
import { useRevalidateOnFocus } from '../../hooks/useRevalidateOnFocus'
import { describeError } from '../../lib/apiError'
import { formatNumber, useT } from '../../i18n'
import { withNode } from '../../components/settings/withNode'

/** Outcomes as facts; the sentences are written at render. */
type ActionError = { cause: unknown } | { name: string; syncError: string }
interface Approval {
  name: string
  loaded: number
  total: number
}

/**
 * The manifest panel: the list of Stremio-style manifests this vault reads, and
 * the operators who manage them.
 *
 * Deleting removes the manifest row and its cached providers permanently,
 * which is why the confirm dialog says so rather than asking a bare "Emin
 * misiniz?". A sync that fails still returns the row's previous providers, and
 * that is what makes the error line safe to show beside the counts: the
 * providers are not gone, only the last attempt failed.
 */
export default function ManifestsPage() {
  const t = useT()
  useDocumentTitle(t('admin.manifests.documentTitle'))
  const [manifests, setManifests] = useState<Manifest[]>([])
  // `loading` is the first paint; `refreshing` is a background reload, kept
  // separate so a sync does not tear the table down (same split as UsersPage).
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  // Two error slots, because the two kinds of failure have different scopes. A
  // LIST-LOAD failure may own the page when there is nothing to show. An ACTION
  // failure (create/update/sync/delete) may not: on a fresh deployment the list is
  // empty, and replacing the page with an alert would take the add form away in the
  // exact state the operator needs it — the one where a rejected add has to be
  // corrected. So they are separate, and only loadError drives the full-page branch.
  const [loadFailed, setLoadFailed] = useState(false)
  const [actionError, setActionError] = useState<ActionError | null>(null)
  const [approval, setApproval] = useState<Approval | null>(null)
  const [busyId, setBusyId] = useState<string | 'create' | null>(null)
  const [approvingId, setApprovingId] = useState<string | null>(null)
  const [busyProviderKey, setBusyProviderKey] = useState<string | null>(null)
  const [pendingDelete, setPendingDelete] = useState<Manifest | null>(null)
  const [form, setForm] = useState<ManifestCreate>({ url: '', label: '' })
  const [syncingId, setSyncingId] = useState<string | null>(null)
  // null until the operator decides: the form is open exactly when there is nothing else to show.
  const [addOpen, setAddOpen] = useState<boolean | null>(null)
  const followUpTimersRef = useRef<Array<ReturnType<typeof setTimeout>>>([])
  const followUpControllerRef = useRef<AbortController | null>(null)
  const requestSeqRef = useRef(0)

  const invalidateReads = useCallback(() => {
    requestSeqRef.current += 1
    followUpControllerRef.current?.abort()
    followUpControllerRef.current = null
  }, [])

  const clearFollowUps = useCallback(() => {
    for (const timer of followUpTimersRef.current) clearTimeout(timer)
    followUpTimersRef.current = []
    followUpControllerRef.current?.abort()
    followUpControllerRef.current = null
  }, [])

  const fetchManifests = useCallback(async (signal?: AbortSignal, options: { background?: boolean } = {}) => {
    const seq = ++requestSeqRef.current
    if (options.background) setRefreshing(true)
    else setLoading(true)
    try {
      const next = await listManifests(signal, options.background ? { background: true } : undefined)
      if (signal?.aborted || requestSeqRef.current !== seq) return
      setManifests(next)
      setLoadFailed(false)
      return next
    } catch (err) {
      if (signal?.aborted || requestSeqRef.current !== seq) return
      console.error('Manifestler yüklenemedi', err)
      if (!options.background) setLoadFailed(true)
    } finally {
      if (!signal?.aborted && requestSeqRef.current === seq) {
        setLoading(false)
        setRefreshing(false)
      }
    }
  }, [])

  // Manifest edits trigger an asynchronous backend fetch/sidecar push; re-read
  // shortly afterwards so newly synced providers and load results appear on screen.
  const scheduleFollowUpRefresh = useCallback(() => {
    clearFollowUps()
    const delays = [2_500, 6_000]
    for (const delay of delays) {
      const timer = setTimeout(() => {
        followUpControllerRef.current?.abort()
        const controller = new AbortController()
        followUpControllerRef.current = controller
        void fetchManifests(controller.signal, { background: true }).then((rows) => {
          if (!rows || controller.signal.aborted) return
          const settled = rows.every(
            (m) =>
              !m.enabled ||
              (m.last_checked_at !== null &&
                m.providers.every((p) => p.enabled === false || p.loaded || Boolean(p.load_error))),
          )
          if (settled) clearFollowUps()
        })
      }, delay)
      followUpTimersRef.current.push(timer)
    }
  }, [clearFollowUps, fetchManifests])

  useEffect(() => {
    const controller = new AbortController()
    void fetchManifests(controller.signal)
    return () => {
      controller.abort()
      clearFollowUps()
    }
  }, [clearFollowUps, fetchManifests])

  useRevalidateOnFocus(
    () => {
      followUpControllerRef.current?.abort()
      const controller = new AbortController()
      followUpControllerRef.current = controller
      void fetchManifests(controller.signal, { background: true })
    },
    { enabled: !loading && busyId === null && busyProviderKey === null },
  )

  const handleCreate = async () => {
    if (!form.url.trim()) return
    setBusyId('create')
    setAddOpen(true)
    setActionError(null)
    setApproval(null)
    invalidateReads()
    try {
      await createManifest({ url: form.url.trim(), label: form.label?.trim() || undefined })
      invalidateReads()
      setForm({ url: '', label: '' })
      await fetchManifests(undefined, { background: true })
      scheduleFollowUpRefresh()
      return true
    } catch (err) {
      console.error('Manifest eklenemedi', err)
      setActionError({ cause: err })
      return false
    } finally {
      setBusyId(null)
    }
  }

  const handleToggle = async (manifest: Manifest, enabled: boolean) => {
    setBusyId(manifest.id)
    setActionError(null)
    setApproval(null)
    invalidateReads()
    try {
      await updateManifest(manifest.id, {
        label: manifest.label,
        enabled,
        sort_order: manifest.sort_order,
        auto_approve_hashes: Boolean(manifest.auto_approve_hashes),
      })
      invalidateReads()
      await fetchManifests(undefined, { background: true })
      if (enabled) scheduleFollowUpRefresh()
    } catch (err) {
      console.error('Manifest güncellenemedi', err)
      setActionError({ cause: err })
    } finally {
      setBusyId(null)
    }
  }

  const handleToggleAutoApprove = async (manifest: Manifest, autoApproveHashes: boolean) => {
    setBusyId(manifest.id)
    setActionError(null)
    setApproval(null)
    invalidateReads()
    try {
      const updated = await updateManifest(manifest.id, {
        label: manifest.label,
        enabled: manifest.enabled,
        sort_order: manifest.sort_order,
        auto_approve_hashes: autoApproveHashes,
      })
      invalidateReads()
      setManifests((current) => current.map((row) => (row.id === updated.id ? updated : row)))
    } catch (err) {
      console.error('Manifest otomatik güncelleme ayarı güncellenemedi', err)
      setActionError({ cause: err })
    } finally {
      setBusyId(null)
    }
  }

  /**
   * Sync replaces the row in place from the response.
   *
   * The response carries the post-sync row AND its providers, so the list keeps
   * rendering on the returned data even when `error` is set — the failed
   * manifest still has its previous providers, and clearing the list here would
   * read as "the manifest has no providers" rather than "the last attempt
   * failed".
   */
  const handleSync = async (manifest: Manifest) => {
    setBusyId(manifest.id)
    setSyncingId(manifest.id)
    setActionError(null)
    setApproval(null)
    invalidateReads()
    try {
      const result = await syncManifest(manifest.id)
      invalidateReads()
      // A non-object body is narrowed to an empty row by the API module; keeping the
      // existing row is better than replacing it with a blank one.
      const updated = result.manifest.id ? result.manifest : manifest
      setManifests((current) => current.map((row) => (row.id === updated.id ? updated : row)))
      setActionError(result.error ? { name: manifest.label || manifest.url, syncError: result.error } : null)
      if (!result.error) scheduleFollowUpRefresh()
    } catch (err) {
      console.error('Manifest senkronize edilemedi', err)
      setActionError({ cause: err })
    } finally {
      setBusyId(null)
      setSyncingId(null)
    }
  }

  const handleApproveHashes = async (manifest: Manifest) => {
    setBusyId(manifest.id)
    setApprovingId(manifest.id)
    setActionError(null)
    setApproval(null)
    invalidateReads()
    try {
      const updated = await approveManifestHashes(manifest.id)
      invalidateReads()
      setManifests((current) => current.map((row) => (row.id === updated.id ? updated : row)))
      const total = updated.providers.length
      const loadedCount = updated.providers.filter((p) => p.loaded).length
      const name = updated.label || updated.url
      setApproval({ name, loaded: loadedCount, total })
    } catch (err) {
      console.error('Özetler onaylanamadı', err)
      setActionError({ cause: err })
    } finally {
      setBusyId(null)
      setApprovingId(null)
    }
  }

  const handleToggleCatalogs = async (manifest: Manifest, enabled: boolean) => {
    setBusyId(manifest.id)
    setActionError(null)
    setApproval(null)
    invalidateReads()
    try {
      const updated = await setManifestCatalogsEnabled(manifest.id, enabled)
      invalidateReads()
      setManifests((current) => current.map((row) => (row.id === updated.id ? updated : row)))
    } catch (err) {
      console.error('Katalog durumu güncellenemedi', err)
      setActionError({ cause: err })
    } finally {
      setBusyId(null)
    }
  }

  const handleToggleProvider = async (manifest: Manifest, provider: ManifestProvider, enabled: boolean) => {
    const key = `${manifest.id}:${provider.id}`
    setBusyProviderKey(key)
    setActionError(null)
    setApproval(null)
    invalidateReads()
    try {
      const updated = await setManifestProviderEnabled(manifest.id, provider.id, enabled)
      invalidateReads()
      setManifests((current) => current.map((row) => (row.id === updated.id ? updated : row)))
      if (enabled) scheduleFollowUpRefresh()
    } catch (err) {
      console.error('Sağlayıcı durumu güncellenemedi', err)
      setActionError({ cause: err })
    } finally {
      setBusyProviderKey((current) => (current === key ? null : current))
    }
  }

  const confirmDelete = async () => {
    if (!pendingDelete) return
    setBusyId(pendingDelete.id)
    setActionError(null)
    setApproval(null)
    clearFollowUps()
    invalidateReads()
    try {
      await deleteManifest(pendingDelete.id)
      invalidateReads()
      setPendingDelete(null)
      await fetchManifests(undefined, { background: true })
    } catch (err) {
      console.error('Manifest silinemedi', err)
      setActionError({ cause: err })
    } finally {
      setBusyId(null)
    }
  }

  const loadError = loadFailed ? t('admin.manifests.loadFailed') : null
  const actionErrorText =
    actionError &&
    ('cause' in actionError
      ? describeError(actionError.cause, t('admin.manifests.actionFailed'))
      : t('admin.manifests.syncFailed', { name: actionError.name, error: actionError.syncError }))
  const approvalText =
    approval &&
    (approval.total > 0
      ? t('admin.manifests.loadedProviders', { name: approval.name, loaded: formatNumber(approval.loaded), count: approval.total })
      : t('admin.manifests.approvedAndReloaded', { name: approval.name }))

  if (loading) {
    return (
      <div aria-busy="true">
        <Skeleton className="h-9 w-40" />
        <div className="mt-8 divide-y divide-border/60">
          {Array.from({ length: 5 }, (_, index) => (
            <div key={index} className="space-y-3 py-6">
              <Skeleton className="h-8 w-52" />
              <Skeleton className="h-5 w-80 max-w-full" />
            </div>
          ))}
        </div>
      </div>
    )
  }

  // Only a LIST-LOAD failure may own the page, and only when there is nothing to
  // show. An action failure is rendered inline below, always beside the form.
  if (loadError && manifests.length === 0) {
    return (
      <EmptyState
        role="alert"
        title={loadError}
        description={t('admin.manifests.loadFailedHint')}
        action={<Button onClick={() => void fetchManifests()}>{t('common.retry')}</Button>}
      />
    )
  }

  const hashErrors = manifests
    .map((manifest) => ({
      manifest,
      errorCount: manifest.providers.filter((p) => Boolean(p.load_error)).length,
    }))
    .filter((entry) => entry.errorCount > 0)
  const providerCount = manifests.reduce((sum, m) => sum + m.providers.length, 0)
  const catalogCount = manifests.reduce((sum, m) => sum + m.catalogs.length, 0)
  const formOpen = addOpen ?? manifests.length === 0

  return (
    <div className="space-y-8">
      <div className="flex flex-wrap items-end justify-between gap-x-8 gap-y-4">
        <div>
          <h2 className="section-title">{t('admin.manifests.heading', { count: manifests.length })}</h2>
          {manifests.length > 0 && (
            <p className="mt-2 text-muted-foreground">
              {t('admin.manifests.offerSummary', {
                providers: t('admin.manifests.providerCount', { count: providerCount }),
                catalogs: t('admin.manifests.catalogCount', { count: catalogCount }),
              })}
            </p>
          )}
        </div>
        {manifests.length > 0 && (
          <Button
            variant={formOpen ? 'secondary' : 'default'}
            aria-expanded={formOpen}
            aria-controls="manifest-add"
            onClick={() => setAddOpen(!formOpen)}
          >
            {!formOpen && <Plus className="mr-2 h-4 w-4" aria-hidden="true" />}
            {formOpen ? t('admin.manifests.closeForm') : t('admin.manifests.add')}
          </Button>
        )}
      </div>

      {/* One alert element, not two: `findByRole('alert')` must stay unambiguous,
          and both messages belong in the same place — above the form. */}
      {(actionError || loadError) && (
        <div className="max-w-[90ch] space-y-1 break-words font-medium text-destructive" role="alert">
          {actionErrorText && <p>{actionErrorText}</p>}
          {loadError && <p>{loadError}</p>}
        </div>
      )}

      {approvalText && (
        <p className="font-medium text-positive" role="status">
          {approvalText}
        </p>
      )}

      <form
        id="manifest-add"
        hidden={!formOpen}
        className="space-y-4"
        onSubmit={(event) => {
          event.preventDefault()
          void handleCreate()
        }}
      >
        <div className="grid gap-x-4 gap-y-4 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_auto] md:items-end">
          <div className="space-y-1.5">
            <label htmlFor="manifest-url" className="text-sm text-muted-foreground">
              {t('admin.manifests.urlLabel')}
            </label>
            <Input
              id="manifest-url"
              type="url"
              autoComplete="off"
              aria-describedby="manifest-url-hint"
              placeholder="https://addon.example/manifest.json"
              value={form.url}
              onChange={(event) => setForm({ ...form, url: event.target.value })}
            />
          </div>
          <div className="space-y-1.5">
            <label htmlFor="manifest-label" className="text-sm text-muted-foreground">
              {t('admin.manifests.nameLabel')}
            </label>
            <Input
              id="manifest-label"
              autoComplete="off"
              value={form.label}
              onChange={(event) => setForm({ ...form, label: event.target.value })}
            />
          </div>
          <Button type="submit" disabled={busyId === 'create' || !form.url.trim()}>
            {busyId === 'create' ? t('admin.manifests.submitting') : t('admin.manifests.submit')}
          </Button>
        </div>
        <p id="manifest-url-hint" className="max-w-[80ch] text-sm text-muted-foreground">
          {t('admin.manifests.urlHint')}
        </p>
      </form>

      {hashErrors.length > 0 && (
        <HashMismatchBanner
          entries={hashErrors}
          busyId={busyId}
          approvingId={approvingId}
          onApprove={(manifest) => void handleApproveHashes(manifest)}
        />
      )}

      <div aria-busy={refreshing}>
        {refreshing && (
          <p className="sr-only" role="status">
            {t('admin.manifests.refreshing')}
          </p>
        )}

        {manifests.length === 0 ? (
          <p className="py-8 text-muted-foreground">
            {t('admin.manifests.empty')}
          </p>
        ) : (
          <ul aria-label={t('admin.manifests.listLabel')}>
            {manifests.map((manifest) => (
              <ManifestSection
                key={manifest.id}
                manifest={manifest}
                busy={busyId === manifest.id}
                syncing={syncingId === manifest.id}
                approving={approvingId === manifest.id}
                busyProviderKey={busyProviderKey}
                onToggle={(enabled) => void handleToggle(manifest, enabled)}
                onToggleAutoApprove={(enabled) => void handleToggleAutoApprove(manifest, enabled)}
                onToggleCatalogs={(enabled) => void handleToggleCatalogs(manifest, enabled)}
                onToggleProvider={(provider, enabled) =>
                  void handleToggleProvider(manifest, provider, enabled)
                }
                onSync={() => void handleSync(manifest)}
                onApprove={() => void handleApproveHashes(manifest)}
                onDelete={() => setPendingDelete(manifest)}
              />
            ))}
          </ul>
        )}
      </div>

      <Dialog open={pendingDelete !== null} onOpenChange={(open) => !open && setPendingDelete(null)}>
        <DialogHeader className="text-left">
          <DialogTitle>{t('admin.manifests.deleteTitle')}</DialogTitle>
          <DialogDescription>
            {withNode(
              (name) => t('admin.manifests.deleteDescription', { name }),
              <span className="break-words text-foreground">
                {pendingDelete?.label || (pendingDelete && hostOf(pendingDelete.url))}
              </span>,
            )}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setPendingDelete(null)}>
            {t('common.cancel')}
          </Button>
          <Button
            variant="destructive"
            disabled={busyId === pendingDelete?.id}
            onClick={() => void confirmDelete()}
          >
            {t('admin.manifests.deleteConfirm')}
          </Button>
        </DialogFooter>
      </Dialog>
    </div>
  )
}
