import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import {
  deleteIntegration,
  deleteIntegrationCredentials,
  getIntegrations,
  pollIntegrationDeviceAuth,
  retryIntegrationOutbox,
  saveIntegration,
  startIntegrationDeviceAuth,
  startIntegrationOAuth,
  startIntegrationSync,
  type DeviceCodeResponse,
  type IntegrationProvider,
  type IntegrationStatus,
  type PlainIntegrationStatus,
} from '../api/tracking'
import { useAuth } from '../auth/AuthContext'
import { IntegrationRow } from '../components/settings/IntegrationRow'
import { LanguageSection } from '../components/settings/LanguageSection'
import { PlaybackSection } from '../components/settings/PlaybackSection'
import {
  PROVIDERS,
  buildCallbackUri,
  shareUnchanged,
  type ProviderFormState,
} from '../components/settings/integrations'
import { SecuritySection } from '../components/settings/SecuritySection'
import { SettingsSection } from '../components/settings/SettingsSection'
import { Switch } from '../components/settings/Switch'
import { useSyncRunner, type SyncOutcome } from '../components/settings/useSyncRunner'
import { readSkipPrefs, writeSkipPrefs, type SkipPrefs } from '../components/media/player/skipSegments'
import { Button } from '../components/ui/button'
import { Skeleton } from '../components/ui/skeleton'
import { useDocumentTitle } from '../hooks/useDocumentTitle'
import { useRevalidateOnFocus } from '../hooks/useRevalidateOnFocus'
import { describeError } from '../lib/apiError'
import { formatDate, serverText, useT, type Translate } from '../i18n'
import { parseDateTime } from '../lib/utils'

export const oauthRedirect = {
  assign(url: string) {
    window.location.assign(url)
  },
}

function defaultStatus(provider: IntegrationProvider): IntegrationStatus {
  return {
    provider,
    configured: false,
    connected: false,
    enabled: true,
    username: '',
    api_key_masked: '',
    has_api_secret: false,
    has_access_token: false,
    has_refresh_token: false,
    access_token_masked: '',
    token_expires_at: null,
    redirect_uri: '',
    last_sync_at: null,
    last_error: '',
    updated_at: null,
    server_credentials: false,
    credential_source: 'none',
    sync: null,
  }
}

function toStatusRecord(list: IntegrationStatus[]): Record<IntegrationProvider, IntegrationStatus> {
  const record: Record<IntegrationProvider, IntegrationStatus> = {
    trakt: defaultStatus('trakt'),
    simkl: defaultStatus('simkl'),
    mdblist: defaultStatus('mdblist'),
  }
  for (const item of list) {
    if (item.provider === 'trakt' || item.provider === 'simkl' || item.provider === 'mdblist') {
      record[item.provider] = item
    }
  }
  return record
}

/**
 * `PUT` and `device-poll` answer without the server's credential flag and the
 * sync state, so those stay as stored.
 */
function mergeStatus(previous: IntegrationStatus, update: PlainIntegrationStatus): IntegrationStatus {
  return { ...previous, ...update }
}

function formEnabledFor(status: Pick<IntegrationStatus, 'configured' | 'enabled'>): boolean {
  return status.configured ? status.enabled : true
}

function emptyForm(enabled = true): ProviderFormState {
  return { api_key: '', api_secret: '', access_token: '', enabled }
}

/** A notice as facts; the sentence is written at render, in whatever the language is by then. */
interface Notice {
  kind: 'ok' | 'err'
  text: (t: Translate) => string
}

const UNSAVED_APP: Notice = { kind: 'err', text: (t: Translate) => t('integrations.notice.saveAppFirst') }

/** Typed into the own-app fields but not saved yet; connecting would silently use another app. */
function hasUnsavedApp(form: ProviderFormState): boolean {
  return Boolean(form.api_key.trim() || form.api_secret.trim())
}

export default function SettingsPage() {
  const t = useT()
  useDocumentTitle(t('settings.documentTitle'))
  const { user } = useAuth()
  const [searchParams, setSearchParams] = useSearchParams()
  const [statuses, setStatuses] = useState<Record<IntegrationProvider, IntegrationStatus>>({
    trakt: defaultStatus('trakt'),
    simkl: defaultStatus('simkl'),
    mdblist: defaultStatus('mdblist'),
  })
  const [forms, setForms] = useState<Record<IntegrationProvider, ProviderFormState>>({
    trakt: emptyForm(true),
    simkl: emptyForm(true),
    mdblist: emptyForm(true),
  })
  const [loading, setLoading] = useState(true)
  const [skipPrefs, setSkipPrefs] = useState<SkipPrefs>(readSkipPrefs)
  const updateSkipPref = (patch: Partial<SkipPrefs>) => {
    const next = { ...skipPrefs, ...patch }
    setSkipPrefs(next)
    writeSkipPrefs(next)
  }
  const [loadFailed, setLoadFailed] = useState(false)

  const [busyAction, setBusyAction] = useState<string | null>(null)
  const [messages, setMessages] = useState<
    Partial<Record<IntegrationProvider, Notice>>
  >({})
  const [setupOpen, setSetupOpen] = useState<Partial<Record<IntegrationProvider, boolean>>>({})
  const [deviceCodes, setDeviceCodes] = useState<Partial<Record<'trakt' | 'simkl', DeviceCodeResponse>>>({})
  const [copiedProvider, setCopiedProvider] = useState<'trakt' | 'simkl' | null>(null)

  const controllerRef = useRef<AbortController | null>(null)
  const refreshRef = useRef<{
    controller: AbortController
    request: Promise<ReturnType<typeof toStatusRecord>>
  } | null>(null)
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  /** Re-reads the statuses without a skeleton or touching the forms, for polling and after an action. */
  const refreshStatuses = useCallback((afterMutation = false) => {
    // Pollers can join an action's refresh. A mutation invalidates older reads.
    const active = refreshRef.current
    if (active && !afterMutation) return active.request
    active?.controller.abort()
    const controller = new AbortController()
    const request = getIntegrations(controller.signal)
      .then((list) => {
        controller.signal.throwIfAborted()
        const record = toStatusRecord(list)
        setStatuses((prev) => shareUnchanged(prev, record))
        return record
      })
      .finally(() => {
        if (refreshRef.current?.controller === controller) refreshRef.current = null
      })
    refreshRef.current = { controller, request }
    return request
  }, [])

  const handleSyncFinished = useCallback((provider: IntegrationProvider, outcome: SyncOutcome) => {
    setMessages((prev) => ({
      ...prev,
      [provider]:
        outcome === 'done'
          ? { kind: 'ok', text: (t: Translate) => t('integrations.notice.syncDone') }
          : { kind: 'err', text: (t: Translate) => t('integrations.notice.syncStillRunning') },
    }))
  }, [])

  const { syncing, cooldowns, watch, startCooldown } = useSyncRunner({
    refresh: refreshStatuses,
    onFinished: handleSyncFinished,
  })

  const load = useCallback(() => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    setLoading(true)
    setLoadFailed(false)

    getIntegrations(controller.signal)
      .then((list) => {
        if (controller.signal.aborted) return
        const nextStatuses = toStatusRecord(list)
        setStatuses(nextStatuses)
        setForms({
          trakt: emptyForm(formEnabledFor(nextStatuses.trakt)),
          simkl: emptyForm(formEnabledFor(nextStatuses.simkl)),
          mdblist: emptyForm(formEnabledFor(nextStatuses.mdblist)),
        })
        // A sync the scheduler or another tab started is followed the same way.
        for (const provider of PROVIDERS) {
          if (nextStatuses[provider].sync?.running) watch(provider)
        }
      })
      .catch((err) => {
        if (controller.signal.aborted) return
        console.error('Entegrasyonlar yüklenemedi', err)
        setLoadFailed(true)
      })
      .finally(() => {
        if (controllerRef.current === controller) {
          setLoading(false)
        }
      })
  }, [watch])

  useEffect(() => {
    load()
    return () => {
      controllerRef.current?.abort()
      refreshRef.current?.controller.abort()
      refreshRef.current = null
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
    }
  }, [load])

  const invalidateStatusRefresh = useCallback(() => {
    refreshRef.current?.controller.abort()
    refreshRef.current = null
  }, [])

  useRevalidateOnFocus(
    () => {
      void refreshStatuses().catch(() => undefined)
    },
    { enabled: !loading && busyAction === null },
  )

  useEffect(() => {
    const providerParam = searchParams.get('integration')
    const statusParam = searchParams.get('status')
    if (providerParam !== 'simkl' && providerParam !== 'trakt') return
    if (statusParam !== 'connected' && statusParam !== 'error') return

    const reasonParam = searchParams.get('reason')
    if (statusParam === 'connected') {
      setMessages((prev) => ({
        ...prev,
        [providerParam]: { kind: 'ok', text: (t: Translate) => t('integrations.notice.connected') },
      }))
      load()
    } else {
      const reasonCode = searchParams.get('reason_code') ?? reasonParam
      setMessages((prev) => ({
        ...prev,
        [providerParam]: {
          kind: 'err',
          text: (t: Translate) =>
            reasonParam
              ? t('integrations.notice.connectFailedReason', { reason: serverText(reasonParam, reasonCode) })
              : t('integrations.notice.connectFailed'),
        },
      }))
      setSetupOpen((prev) => ({ ...prev, [providerParam]: true }))
    }
    setSearchParams({}, { replace: true })
  }, [searchParams, setSearchParams, load])

  const updateForm = (provider: IntegrationProvider, patch: Partial<ProviderFormState>) => {
    setForms((prev) => ({ ...prev, [provider]: { ...prev[provider], ...patch } }))
  }

  const handleCopyCallback = async (provider: 'trakt' | 'simkl', uri: string) => {
    try {
      await navigator.clipboard?.writeText(uri)
      setCopiedProvider(provider)
      if (copyTimerRef.current) clearTimeout(copyTimerRef.current)
      copyTimerRef.current = setTimeout(() => {
        setCopiedProvider((current) => (current === provider ? null : current))
      }, 2000)
    } catch (err) {
      console.error('Callback adresi kopyalanamadı', err)
    }
  }

  const handleStartOAuth = async (provider: 'trakt' | 'simkl') => {
    const form = forms[provider]
    const redirectUri = buildCallbackUri(provider)
    setBusyAction(`${provider}:oauth-start`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      if (hasUnsavedApp(form)) {
        setMessages((prev) => ({ ...prev, [provider]: UNSAVED_APP }))
        return
      }
      // The server resolves the viewer's own app first, then the shared one.
      const resp = await startIntegrationOAuth(provider, { redirect_uri: redirectUri })
      oauthRedirect.assign(resp.authorize_url)
    } catch (err) {
      console.error(`${provider} OAuth2 başlatılamadı`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.authorizeStartFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  const handleSave = async (provider: IntegrationProvider) => {
    const form = forms[provider]
    setBusyAction(`${provider}:save`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      const payload: {
        api_key?: string
        api_secret?: string
        access_token?: string
        enabled: boolean
      } = { enabled: form.enabled }

      // Trakt and SIMKL keys go through `handleSaveOwnApp`, with its own checks.
      if (provider === 'mdblist' && form.api_key.trim()) payload.api_key = form.api_key.trim()
      if (provider !== 'mdblist' && form.access_token.trim()) payload.access_token = form.access_token.trim()

      invalidateStatusRefresh()
      const updated = await saveIntegration(provider, payload)
      invalidateStatusRefresh()
      setStatuses((prev) => ({ ...prev, [provider]: mergeStatus(prev[provider], updated) }))
      setForms((prev) => ({ ...prev, [provider]: emptyForm(formEnabledFor(updated)) }))
      setMessages((prev) => ({ ...prev, [provider]: { kind: 'ok', text: (t: Translate) => t('integrations.notice.saved') } }))
    } catch (err) {
      console.error(`${provider} kaydedilemedi`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.saveFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  /**
   * A stored service takes the switch at once, with nothing else in the body:
   * blank secrets keep their stored value, half-typed ones must not be saved by
   * a switch. A service that is not stored yet has no row to update, so there
   * the choice waits for the first save.
   */
  const handleToggleEnabled = async (provider: IntegrationProvider, enabled: boolean) => {
    updateForm(provider, { enabled })
    if (!statuses[provider].configured) return
    setBusyAction(`${provider}:toggle`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      invalidateStatusRefresh()
      const updated = await saveIntegration(provider, { enabled })
      invalidateStatusRefresh()
      setStatuses((prev) => ({ ...prev, [provider]: mergeStatus(prev[provider], updated) }))
      updateForm(provider, { enabled: formEnabledFor(updated) })
    } catch (err) {
      console.error(`${provider} güncellenemedi`, err)
      updateForm(provider, { enabled: !enabled })
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.updateFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  const handleSync = async (provider: IntegrationProvider) => {
    setBusyAction(`${provider}:sync`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      const result = await startIntegrationSync(provider)
      if (result.kind === 'throttled') {
        startCooldown(provider, result.retryAfter)
      } else {
        watch(provider)
      }
    } catch (err) {
      console.error(`${provider} senkronize edilemedi`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.syncStartFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  const handleRetryDead = async (provider: IntegrationProvider) => {
    setBusyAction(`${provider}:retry`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      const retried = await retryIntegrationOutbox(provider)
      await refreshStatuses(true)
      setMessages((prev) => ({
        ...prev,
        [provider]: {
          kind: 'ok',
          text: (t: Translate) =>
            retried > 0
              ? t('integrations.notice.requeued', { count: retried })
              : t('integrations.notice.nothingToRetry'),
        },
      }))
    } catch (err) {
      console.error(`${provider} işlemler yeniden denenemedi`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.retryFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  /** The server may have dropped the old client's tokens: whatever it says replaces the stored status. */
  const applyAppChange = (
    provider: 'trakt' | 'simkl',
    updated: PlainIntegrationStatus,
    wasConnected: boolean,
    change: 'appSaved' | 'reverted',
  ) => {
    invalidateStatusRefresh()
    setStatuses((prev) => ({ ...prev, [provider]: mergeStatus(prev[provider], updated) }))
    setForms((prev) => ({ ...prev, [provider]: emptyForm(formEnabledFor(updated)) }))
    setDeviceCodes((prev) => ({ ...prev, [provider]: undefined }))
    const dropped = wasConnected && !updated.connected
    setMessages((prev) => ({
      ...prev,
      [provider]: {
        kind: 'ok',
        text: (t: Translate) => t(dropped ? `integrations.notice.${change}Disconnected` : `integrations.notice.${change}`),
      },
    }))
  }

  const handleSaveOwnApp = async (provider: 'trakt' | 'simkl') => {
    const form = forms[provider]
    const wasConnected = statuses[provider].connected
    setBusyAction(`${provider}:save-app`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      // A blank field keeps what is stored (only possible for an app that already is the viewer's own).
      const payload: { api_key?: string; api_secret?: string } = {}
      if (form.api_key.trim()) payload.api_key = form.api_key.trim()
      if (form.api_secret.trim()) payload.api_secret = form.api_secret.trim()
      const updated = await saveIntegration(provider, payload)
      applyAppChange(provider, updated, wasConnected, 'appSaved')
    } catch (err) {
      console.error(`${provider} uygulaması kaydedilemedi`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.appSaveFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  const handleRevertToServer = async (provider: 'trakt' | 'simkl') => {
    const wasConnected = statuses[provider].connected
    setBusyAction(`${provider}:revert-app`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      const updated = await deleteIntegrationCredentials(provider)
      applyAppChange(provider, updated, wasConnected, 'reverted')
    } catch (err) {
      console.error(`${provider} ortak uygulamaya dönülemedi`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.revertFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  const handleDelete = async (provider: IntegrationProvider) => {
    setBusyAction(`${provider}:delete`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      await deleteIntegration(provider)
      // The server keeps a viewer's own Trakt/SIMKL app after a disconnect, so ask it
      // what is left instead of guessing; only a failed read falls back to a blank row.
      try {
        const record = await refreshStatuses(true)
        setForms((prev) => ({ ...prev, [provider]: emptyForm(formEnabledFor(record[provider])) }))
      } catch {
        setStatuses((prev) => ({
          ...prev,
          [provider]: {
            ...defaultStatus(provider),
            server_credentials: prev[provider].server_credentials,
            // Without the server's word on a viewer's own app, only the shared one can be counted on.
            credential_source: prev[provider].server_credentials ? 'server' : 'none',
          },
        }))
        setForms((prev) => ({ ...prev, [provider]: emptyForm(true) }))
      }
      if (provider === 'trakt' || provider === 'simkl') {
        setDeviceCodes((prev) => ({ ...prev, [provider]: undefined }))
      }
      setMessages((prev) => ({ ...prev, [provider]: { kind: 'ok', text: (t: Translate) => t('integrations.notice.removed') } }))
    } catch (err) {
      console.error(`${provider} kaldırılamadı`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.removeFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  const handleStartDeviceAuth = async (provider: 'trakt' | 'simkl') => {
    const form = forms[provider]
    setBusyAction(`${provider}:device-start`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      if (hasUnsavedApp(form)) {
        setMessages((prev) => ({ ...prev, [provider]: UNSAVED_APP }))
        return
      }
      const resp = await startIntegrationDeviceAuth(provider)
      setDeviceCodes((prev) => ({ ...prev, [provider]: resp }))
    } catch (err) {
      console.error(`${provider} cihaz kodu alınamadı`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.codeFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  const handlePollDeviceAuth = async (provider: 'trakt' | 'simkl') => {
    const code = deviceCodes[provider]
    if (!code) return
    setBusyAction(`${provider}:device-poll`)
    setMessages((prev) => ({ ...prev, [provider]: undefined }))
    try {
      const resp = await pollIntegrationDeviceAuth(provider, {
        device_code: code.device_code,
        user_code: code.user_code,
      })
      if (resp.integration) {
        setStatuses((prev) => ({ ...prev, [provider]: mergeStatus(prev[provider], resp.integration!) }))
        void refreshStatuses(true).catch(() => undefined)
        setForms((prev) => ({ ...prev, [provider]: emptyForm(formEnabledFor(resp.integration!)) }))
      }
      if (resp.status === 'pending' || resp.status === 'slow_down') {
        setMessages((prev) => ({
          ...prev,
          [provider]: {
            kind: 'err',
            text: (t: Translate) => (resp.message && serverText(resp.message)) || t('integrations.notice.notApprovedYet'),
          },
        }))
      } else if (resp.status === 'expired' || resp.status === 'denied') {
        setDeviceCodes((prev) => ({ ...prev, [provider]: undefined }))
        setMessages((prev) => ({
          ...prev,
          [provider]: {
            kind: 'err',
            text: (t: Translate) => (resp.message && serverText(resp.message)) || t('integrations.notice.authorizeExpired'),
          },
        }))
      } else {
        setDeviceCodes((prev) => ({ ...prev, [provider]: undefined }))
        setMessages((prev) => ({
          ...prev,
          [provider]: {
            kind: 'ok',
            text: (t: Translate) =>
              resp.username
                ? t('integrations.notice.accountConnectedAs', { username: resp.username })
                : t('integrations.notice.accountConnected'),
          },
        }))
      }
    } catch (err) {
      console.error(`${provider} doğrulama başarısız`, err)
      setMessages((prev) => ({
        ...prev,
        [provider]: { kind: 'err', text: (t: Translate) => describeError(err, t('integrations.notice.verifyFailed')) },
      }))
    } finally {
      setBusyAction(null)
    }
  }

  return (
    <div className="page">
      <h1 className="page-title mb-10 lg:mb-14">{t('settings.title')}</h1>

      <LanguageSection />

      <PlaybackSection />

      <SettingsSection
        id="settings-connections"
        title={t('settings.connections.title')}
        description={t('settings.connections.description')}
      >
        {loading ? (
          <div className="space-y-10" aria-busy="true">
            {PROVIDERS.map((provider) => (
              <div key={provider} className="space-y-3">
                <Skeleton className="h-10 w-36" />
                <Skeleton className="h-5 w-72 max-w-full" />
                <Skeleton className="h-11 w-48 rounded-full" />
              </div>
            ))}
          </div>
        ) : loadFailed ? (
          <div role="alert" className="space-y-4">
            <p className="text-destructive">{t('settings.connections.loadFailed')}</p>
            <Button variant="secondary" onClick={load}>
              {t('common.retry')}
            </Button>
          </div>
        ) : (
          <div className="divide-y divide-border/70">
            {PROVIDERS.map((provider) => {
              const oauthProvider = provider === 'mdblist' ? null : provider
              const message = messages[provider]
              return (
                <IntegrationRow
                  key={provider}
                  provider={provider}
                  status={statuses[provider]}
                  form={forms[provider]}
                  message={message && { kind: message.kind, text: message.text(t) }}
                  deviceCode={oauthProvider ? deviceCodes[oauthProvider] : undefined}
                  copied={copiedProvider === provider}
                  busy={busyAction?.startsWith(`${provider}:`) ? busyAction.slice(provider.length + 1) : null}
                  syncing={Boolean(syncing[provider]) || Boolean(statuses[provider].sync?.running)}
                  cooldown={cooldowns[provider] ?? 0}
                  setupOpen={Boolean(setupOpen[provider])}
                  onSetupOpenChange={(open) => setSetupOpen((prev) => ({ ...prev, [provider]: open }))}
                  onFormChange={(patch) => updateForm(provider, patch)}
                  onToggleEnabled={(enabled) => void handleToggleEnabled(provider, enabled)}
                  onCopyCallback={(uri) => oauthProvider && void handleCopyCallback(oauthProvider, uri)}
                  onStartOAuth={() => oauthProvider && void handleStartOAuth(oauthProvider)}
                  onSave={() => void handleSave(provider)}
                  onSync={() => void handleSync(provider)}
                  onRetryDead={() => void handleRetryDead(provider)}
                  onSaveOwnApp={() => oauthProvider && void handleSaveOwnApp(oauthProvider)}
                  onRevertToServer={() => oauthProvider && void handleRevertToServer(oauthProvider)}
                  onDelete={() => handleDelete(provider)}
                  onStartDeviceAuth={() => oauthProvider && void handleStartDeviceAuth(oauthProvider)}
                  onPollDeviceAuth={() => oauthProvider && void handlePollDeviceAuth(oauthProvider)}
                />
              )
            })}
          </div>
        )}
      </SettingsSection>

      <SettingsSection
        id="settings-skip"
        title={t('settings.skip.title')}
        description={t('settings.skip.description')}
      >
        <ul className="divide-y divide-border/70">
          {(['autoSkipIntro', 'autoSkipRecap', 'autoSkipOutro'] as const).map((key) => (
            <li key={key} className="flex items-center justify-between gap-4 py-2">
              <span>{t(`settings.skip.${key}`)}</span>
              <Switch
                label={t(`settings.skip.${key}`)}
                checked={skipPrefs[key]}
                onCheckedChange={(v) => updateSkipPref({ [key]: v })}
              />
            </li>
          ))}
        </ul>
      </SettingsSection>

      {user && (
        <SettingsSection
          id="settings-account"
          title={t('settings.account.title')}
          description={t('settings.account.description')}
        >
          <dl className="grid gap-x-12 gap-y-6 sm:grid-cols-2">
            <Fact term={t('settings.account.displayName')}>{user.display_name || user.username}</Fact>
            <Fact term={t('settings.account.username')}>@{user.username}</Fact>
            <Fact term={t('settings.account.memberSince')}>{memberSince(user.created_at, t)}</Fact>
          </dl>
        </SettingsSection>
      )}

      <SecuritySection />

      <div className="hidden md:block">
        <SettingsSection id="settings-shortcuts" title={t('settings.shortcuts.title')}>
          <dl className="space-y-4">
            <Shortcut keys={[['/'], ['Ctrl', 'K']]}>{t('settings.shortcuts.openSearch')}</Shortcut>
            <Shortcut keys={[['↑'], ['↓']]}>{t('settings.shortcuts.moveResults')}</Shortcut>
            <Shortcut keys={[['Enter']]}>{t('settings.shortcuts.openResult')}</Shortcut>
            <Shortcut keys={[['Esc']]}>{t('settings.shortcuts.close')}</Shortcut>
          </dl>
        </SettingsSection>
      </div>
    </div>
  )
}

function memberSince(value: string, t: Translate): string {
  const date = parseDateTime(value)
  if (!date) return t('settings.account.memberSinceUnknown')
  return formatDate(date, { day: 'numeric', month: 'long', year: 'numeric' })
}

function Fact({ term, children }: { term: string; children: React.ReactNode }) {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{term}</dt>
      <dd className="mt-0.5 break-words text-lg font-medium">{children}</dd>
    </div>
  )
}

/** `keys` is a list of alternatives, each a list of keys held together. */
function Shortcut({ keys, children }: { keys: string[][]; children: React.ReactNode }) {
  const t = useT()
  return (
    <div className="grid grid-cols-[10rem_minmax(0,1fr)] items-center gap-4">
      <dt className="flex items-center gap-2">
        {keys.map((combo, index) => (
          <span key={combo.join('+')} className="flex items-center gap-1">
            {index > 0 && <span className="mr-1 text-sm text-muted-foreground">{t('settings.shortcuts.or')}</span>}
            {combo.map((key) => (
              <kbd
                key={key}
                className="inline-flex min-h-8 min-w-8 items-center justify-center rounded-sm bg-foreground/10 px-2 font-sans text-sm font-semibold"
              >
                {key}
              </kbd>
            ))}
          </span>
        ))}
      </dt>
      <dd className="text-muted-foreground">{children}</dd>
    </div>
  )
}
