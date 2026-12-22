import { useState } from 'react'
import { ChevronDown, ExternalLink, Loader2 } from 'lucide-react'
import type { DeviceCodeResponse, IntegrationProvider, IntegrationStatus } from '../../api/tracking'
import { cn, formatDateTime, formatRelative } from '../../lib/utils'
import { Button, type ButtonProps } from '../ui/button'
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/dialog'
import { Input } from '../ui/input'
import { PROVIDER_META, type ProviderFormState } from './integrations'
import { OwnAppSection } from './OwnAppSection'
import { Switch } from './Switch'
import { SyncStatusCard } from './SyncStatusCard'
import { withNode } from './withNode'
import { serverText, useT, type Translate } from '../../i18n'

export interface IntegrationRowProps {
  provider: IntegrationProvider
  status: IntegrationStatus
  form: ProviderFormState
  message?: { kind: 'ok' | 'err'; text: string }
  deviceCode?: DeviceCodeResponse
  copied: boolean
  /** The running action's verb, or null when this service is idle. */
  busy: string | null
  /** A background sync is under way (started here, or reported by the server). */
  syncing: boolean
  /** Seconds until a new manual sync is allowed; 0 when it is. */
  cooldown: number
  setupOpen: boolean
  onSetupOpenChange: (open: boolean) => void
  onFormChange: (patch: Partial<ProviderFormState>) => void
  onToggleEnabled: (enabled: boolean) => void
  onCopyCallback: (uri: string) => void
  onStartOAuth: () => void
  onSave: () => void
  onSync: () => void
  onRetryDead: () => void
  onSaveOwnApp: () => void
  onRevertToServer: () => void
  onDelete: () => Promise<void>
  onStartDeviceAuth: () => void
  onPollDeviceAuth: () => void
}

function BusyButton({ busy, children, ...props }: ButtonProps & { busy: boolean }) {
  return (
    <Button {...props}>
      {busy && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
      {children}
    </Button>
  )
}

function Step({ number, title, children }: { number: number; title: string; children: React.ReactNode }) {
  return (
    <li className="grid grid-cols-[2rem_minmax(0,1fr)] gap-x-3 sm:grid-cols-[2.75rem_minmax(0,1fr)]">
      <span aria-hidden="true" className="font-display text-4xl font-extrabold leading-none text-primary">
        {number}
      </span>
      <div className="space-y-3">
        <h4 className="pt-1 text-base font-semibold">{title}</h4>
        {children}
      </div>
    </li>
  )
}

function ConsoleLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="inline-flex min-h-11 items-center gap-2 rounded-md text-sm font-semibold text-primary underline-offset-4 hover:underline"
    >
      {children}
      <ExternalLink className="h-4 w-4" aria-hidden="true" />
    </a>
  )
}

function statusSentence(status: IntegrationStatus, t: Translate): React.ReactNode {
  if (status.connected) {
    if (!status.username) {
      return status.enabled ? t('integrations.row.connected') : t('integrations.row.connectedPaused')
    }
    const key = status.enabled ? 'integrations.row.connectedAs' : 'integrations.row.connectedAsPaused'
    return withNode(
      (account) => t(key, { account }),
      <span className="font-semibold text-foreground">@{status.username}</span>,
    )
  }
  return status.configured ? t('integrations.row.configured') : t('integrations.row.notConnected')
}

export function IntegrationRow(props: IntegrationRowProps) {
  const { provider, status, message, busy, setupOpen, syncing, cooldown } = props
  const t = useT()
  const meta = PROVIDER_META[provider]
  const isOAuth = provider !== 'mdblist'
  const [confirmRemove, setConfirmRemove] = useState(false)
  const locked = busy !== null
  const setupId = `${provider}-setup`
  // With neither the operator's app nor one of the viewer's own there is nothing to connect with.
  const noApp = isOAuth && status.credential_source === 'none'
  const cooldownId = `${provider}-sync-cooldown`
  const syncBlocked = locked || syncing || cooldown > 0

  return (
    <article data-testid={`integration-card-${provider}`} className="py-8 first:pt-0 last:pb-0">
      <div className="flex items-center justify-between gap-6">
        <h3 className="font-display text-[2.75rem] font-extrabold leading-none">{meta.title}</h3>
        {/* Nothing to switch on until there is an account behind it; until then the choice lives in the setup. */}
        {(status.connected || (isOAuth && status.configured)) && <EnabledSwitch {...props} />}
      </div>
      <p className="mt-2 flex gap-2.5 text-base text-muted-foreground">
        <span
          aria-hidden="true"
          className={cn(
            'mt-[0.5rem] h-2.5 w-2.5 shrink-0 rounded-full',
            status.connected && status.enabled
              ? 'bg-positive'
              : 'shadow-[inset_0_0_0_2px_hsl(var(--muted-foreground))]',
          )}
        />
        <span>{statusSentence(status, t)}</span>
      </p>
      <p className="mt-1 max-w-[60ch] text-sm text-muted-foreground">
        {status.connected ? (
          <>
            {/* The status card below carries the times once the server reports them. */}
            {!status.sync &&
              (status.last_sync_at
                ? withNode(
                    (time) => t('integrations.row.lastSync', { time }),
                    <span title={formatDateTime(status.last_sync_at)}>{formatRelative(status.last_sync_at)}</span>,
                  )
                : t('integrations.row.lastSyncNever'))}
            {status.has_refresh_token && status.token_expires_at && (
              <>
                {!status.sync && ' '}
                {withNode(
                  (time) => t('integrations.row.nextRefresh', { time }),
                  <span title={formatDateTime(status.token_expires_at)}>
                    {formatRelative(status.token_expires_at)}
                  </span>,
                )}
              </>
            )}
          </>
        ) : (
          t(`integrations.${provider}.tagline`)
        )}
      </p>

      {status.connected && !status.has_refresh_token && isOAuth && (
        <p className="mt-3 max-w-[60ch] text-sm text-primary">
          {t('integrations.row.manualToken', { service: meta.title })}
        </p>
      )}

      {message && (
        <p
          role={message.kind === 'err' ? 'alert' : 'status'}
          className={cn(
            'mt-3 max-w-[60ch] text-sm',
            message.kind === 'err' ? 'text-destructive' : 'text-positive',
          )}
        >
          {message.text}
        </p>
      )}

      {/* Connected services show the error in the status card. */}
      {!status.connected && status.last_error && message?.kind !== 'err' && (
        <p role="note" className="mt-3 max-w-[60ch] text-sm text-destructive">
          {t('integrations.row.lastError', {
            error: serverText(status.last_error, status.last_error_code, status.last_error_params),
          })}
        </p>
      )}

      {status.connected && (
        <SyncStatusCard
          provider={provider}
          status={status}
          syncing={syncing}
          retrying={busy === 'retry'}
          onRetryDead={props.onRetryDead}
        />
      )}

      <div className="mt-5 flex flex-col items-start gap-x-1 gap-y-1 sm:flex-row sm:items-center">
        {status.connected && (
          <>
            {/* aria-disabled, not disabled: the click that starts a sync must not drop keyboard focus. */}
            <BusyButton
              variant="secondary"
              busy={busy === 'sync' || syncing}
              aria-disabled={syncBlocked || undefined}
              className="aria-disabled:cursor-wait aria-disabled:opacity-50"
              aria-describedby={cooldown > 0 ? cooldownId : undefined}
              onClick={() => {
                if (!syncBlocked) props.onSync()
              }}
            >
              {t('integrations.row.syncNow')}
            </BusyButton>
            {cooldown > 0 && (
              <span id={cooldownId} className="px-3 text-sm text-muted-foreground max-sm:px-0">
                {t('integrations.row.cooldown', { count: cooldown })}
              </span>
            )}
          </>
        )}
        <Button
          className={status.connected ? 'max-sm:-ml-5' : undefined}
          variant={status.connected ? 'ghost' : setupOpen ? 'secondary' : 'default'}
          aria-expanded={setupOpen}
          aria-controls={setupId}
          disabled={noApp}
          aria-describedby={noApp ? `${provider}-no-app` : undefined}
          onClick={() => props.onSetupOpenChange(!setupOpen)}
        >
          {status.connected
            ? t('integrations.row.settings')
            : status.configured
              ? t('integrations.row.finish')
              : t('integrations.row.connect')}
          <ChevronDown
            className={cn('ml-2 h-4 w-4 transition-transform', setupOpen && 'rotate-180')}
            aria-hidden="true"
          />
        </Button>
        {status.configured && (
          <BusyButton
            variant="ghost"
            className="text-muted-foreground hover:text-destructive max-sm:-ml-5"
            busy={busy === 'delete'}
            disabled={locked}
            onClick={() => setConfirmRemove(true)}
          >
            {t('integrations.row.remove')}
          </BusyButton>
        )}
      </div>

      {noApp && (
        <p id={`${provider}-no-app`} className="mt-2 text-sm text-muted-foreground">
          {t('integrations.row.noApp')}
        </p>
      )}

      {provider !== 'mdblist' && (
        // Remounted when the source changes, so it opens or folds to suit the new state.
        <OwnAppSection
          key={status.credential_source}
          provider={provider}
          status={status}
          form={props.form}
          copied={props.copied}
          busy={busy}
          onFormChange={props.onFormChange}
          onCopyCallback={props.onCopyCallback}
          onSaveOwnApp={props.onSaveOwnApp}
          onRevertToServer={props.onRevertToServer}
        />
      )}

      <div id={setupId} hidden={!setupOpen}>
        {setupOpen && <Setup {...props} />}
      </div>

      <Dialog open={confirmRemove} onOpenChange={setConfirmRemove}>
        <DialogHeader>
          <DialogTitle>{t('integrations.row.removeTitle', { service: meta.title })}</DialogTitle>
          <DialogDescription>
            {provider === 'mdblist'
              ? t('integrations.row.removeKeyDescription')
              : t('integrations.row.removeAccountDescription')}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setConfirmRemove(false)}>
            {t('common.cancel')}
          </Button>
          <BusyButton
            variant="destructive"
            busy={busy === 'delete'}
            disabled={locked}
            onClick={() => void props.onDelete().then(() => setConfirmRemove(false))}
          >
            {t('integrations.row.remove')}
          </BusyButton>
        </DialogFooter>
      </Dialog>
    </article>
  )
}

function EnabledSwitch({ provider, form, busy, onToggleEnabled }: IntegrationRowProps) {
  const t = useT()
  return (
    <span className="flex min-h-11 shrink-0 items-center gap-2 text-sm text-muted-foreground">
      <span aria-hidden="true">{t('integrations.row.enabled')}</span>
      <Switch
        label={t('integrations.row.enabledSwitch', { service: PROVIDER_META[provider].title })}
        checked={form.enabled}
        disabled={busy !== null}
        onCheckedChange={onToggleEnabled}
      />
    </span>
  )
}

function Setup(props: IntegrationRowProps) {
  const { provider, status, form, busy } = props
  const meta = PROVIDER_META[provider]
  const locked = busy !== null
  const t = useT()

  if (provider === 'mdblist') {
    return (
      <ol className="mt-8 space-y-8 pb-2">
        <Step number={1} title={t('integrations.setup.mdblistKeyStep')}>
          <p className="max-w-[60ch] text-sm text-muted-foreground">
            {t('integrations.setup.mdblistKeyHint')}
          </p>
          <ConsoleLink href={meta.consoleUrl}>{t('integrations.mdblist.consoleLabel')}</ConsoleLink>
        </Step>
        <Step number={2} title={t('integrations.setup.mdblistSaveStep')}>
          <div className="max-w-xl space-y-1.5">
            <label htmlFor="mdblist-api-key" className="text-sm text-muted-foreground">
              {t('integrations.setup.mdblistKeyLabel')}
            </label>
            <Input
              id="mdblist-api-key"
              type="password"
              autoComplete="off"
              placeholder={
                status.api_key_masked
                  ? t('integrations.setup.savedValue', { value: status.api_key_masked })
                  : undefined
              }
              value={form.api_key}
              disabled={locked}
              onChange={(e) => props.onFormChange({ api_key: e.target.value })}
            />
          </div>
          <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
            <BusyButton busy={busy === 'save'} disabled={locked} onClick={props.onSave}>
              {t('integrations.setup.save')}
            </BusyButton>
            {!status.connected && <EnabledSwitch {...props} />}
          </div>
        </Step>
      </ol>
    )
  }

  return (
    <div className="mt-8 pb-2">
      <ol className="space-y-9">
        <Step number={1} title={t('integrations.setup.accountStep')}>
          <p className="max-w-[60ch] text-sm text-muted-foreground">
            {t('integrations.setup.accountHint', { service: meta.title })}
          </p>
          <BusyButton busy={busy === 'oauth-start'} disabled={locked} onClick={props.onStartOAuth}>
            {t(`integrations.${provider}.oauthButton`)}
          </BusyButton>
        </Step>
      </ol>

      <details className="group mt-8">
        <summary className="inline-flex min-h-11 cursor-pointer list-none items-center gap-2 rounded-md text-sm font-medium text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
          {t('integrations.setup.otherWays')}
          <ChevronDown className="h-4 w-4 transition-transform group-open:rotate-180" aria-hidden="true" />
        </summary>

        <div className="mt-4 grid gap-10 md:grid-cols-2">
          <div className="space-y-3">
            <h4 className="font-semibold">{t(`integrations.${provider}.deviceCodeHeading`)}</h4>
            <p className="max-w-[44ch] text-sm text-muted-foreground">
              {t('integrations.setup.deviceHint', { service: meta.title })}
            </p>
            {props.deviceCode ? (
              <div className="space-y-3">
                <p className="select-all font-display text-6xl font-extrabold leading-none text-primary">
                  {props.deviceCode.user_code}
                </p>
                <ConsoleLink href={props.deviceCode.verification_url}>
                  {props.deviceCode.verification_url}
                </ConsoleLink>
                <p className="max-w-[44ch] text-sm text-muted-foreground">
                  {t('integrations.setup.deviceConfirm')}
                </p>
                <BusyButton busy={busy === 'device-poll'} disabled={locked} onClick={props.onPollDeviceAuth}>
                  {t('integrations.setup.deviceVerify')}
                </BusyButton>
              </div>
            ) : (
              <BusyButton
                variant="secondary"
                busy={busy === 'device-start'}
                disabled={locked}
                onClick={props.onStartDeviceAuth}
              >
                {t(`integrations.${provider}.deviceButton`)}
              </BusyButton>
            )}
          </div>

          <div className="space-y-3">
            <h4 className="font-semibold">{t('integrations.setup.tokenHeading')}</h4>
            <div className="space-y-1.5">
              <label htmlFor={`${provider}-access-token`} className="text-sm text-muted-foreground">
                {t('integrations.setup.tokenLabel', { service: meta.title })}
              </label>
              <Input
                id={`${provider}-access-token`}
                type="password"
                autoComplete="off"
                placeholder={
                  status.access_token_masked
                    ? t('integrations.setup.savedValue', { value: status.access_token_masked })
                    : status.has_access_token
                      ? t('integrations.setup.saved')
                      : undefined
                }
                value={form.access_token}
                disabled={locked}
                onChange={(e) => props.onFormChange({ access_token: e.target.value })}
              />
            </div>
            <p className="max-w-[44ch] text-sm text-muted-foreground">
              {t('integrations.setup.tokenHint')}
            </p>
            <BusyButton variant="secondary" busy={busy === 'save'} disabled={locked} onClick={props.onSave}>
              {t('integrations.setup.tokenSave')}
            </BusyButton>
          </div>
        </div>
      </details>
    </div>
  )
}
