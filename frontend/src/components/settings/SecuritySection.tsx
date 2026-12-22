import { useState, type FormEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { Fingerprint, X } from 'lucide-react'
import {
  createFlow,
  findNode,
  flowErrors,
  hasGroup,
  isStaleFlow,
  kratosErrorKey,
  KratosError,
  nodeValue,
  submitFlow,
  type KratosFlow,
} from '../../api/kratos'
import { Field, FormErrors } from '../../auth/LoginForm'
import { useAuthConfig } from '../../hooks/useAuthConfig'
import { useT, type MessageKey } from '../../i18n'
import { createPasskey, isPasskeyCancelled, passkeySupported } from '../../lib/webauthn'
import { Button } from '../ui/button'
import { SettingsSection } from './SettingsSection'

type Body = Record<string, unknown>

const LOOKUP_ACTIONS = [
  ['lookup_secret_confirm', 'auth.security.codesConfirm'],
  ['lookup_secret_reveal', 'auth.security.codesReveal'],
  ['lookup_secret_regenerate', 'auth.security.codesNew'],
  ['lookup_secret_disable', 'auth.security.codesDisable'],
] as const

/**
 * Passkeys, password and second factor: the account portal when the server has
 * one, otherwise the Kratos settings flow right here.
 */
export function SecuritySection() {
  const t = useT()
  const config = useAuthConfig()
  if (!config) return null
  return (
    <SettingsSection id="settings-security" title={t('auth.security.title')} description={t('auth.security.description')}>
      {config.portal_settings_url ? (
        <a
          href={config.portal_settings_url}
          className="inline-flex min-h-11 items-center rounded-full bg-foreground/10 px-5 py-2 text-sm font-semibold hover:bg-foreground/[0.17]"
        >
          {t('auth.security.open')}
        </a>
      ) : (
        <SecurityForms />
      )}
    </SettingsSection>
  )
}

function SecurityForms() {
  const t = useT()
  const navigate = useNavigate()
  const [flow, setFlow] = useState<KratosFlow | null>(null)
  const [errors, setErrors] = useState<MessageKey[]>([])
  const [saved, setSaved] = useState(false)
  const [busy, setBusy] = useState(false)

  const signInAgain = (refresh: boolean) =>
    navigate(refresh ? '/login?refresh=1' : '/login', { state: { from: '/settings' } })

  const run = async (action: () => Promise<void>) => {
    setBusy(true)
    setErrors([])
    setSaved(false)
    try {
      await action()
    } catch (err) {
      if (err instanceof KratosError && err.code === 'session_refresh_required') signInAgain(true)
      else if (isStaleFlow(err)) {
        setFlow(null)
        setErrors(['auth.security.expired'])
      } else setErrors([isPasskeyCancelled(err) ? 'auth.error.passkeyCancelled' : kratosErrorKey(err)])
    } finally {
      setBusy(false)
    }
  }

  const send = (build: (current: KratosFlow) => Body | Promise<Body>, form?: HTMLFormElement) =>
    run(async () => {
      if (!flow) return
      const result = await submitFlow('settings', flow, await build(flow))
      if (result.kind === 'aal2') return void signInAgain(true)
      if (result.flow) setFlow(result.flow)
      if (result.kind === 'invalid') return setErrors(flowErrors(result.flow))
      form?.reset()
      setSaved(result.flow?.state === 'success')
    })

  const onForm = (build: (data: FormData) => Body) => (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = event.currentTarget
    const data = new FormData(form)
    void send(() => build(data), form)
  }

  if (!flow) {
    return (
      <>
        <FormErrors errors={errors} className="mb-4" />
        <Button variant="secondary" disabled={busy} onClick={() => void run(async () => setFlow(await createFlow('settings')))}>
          {t('auth.security.open')}
        </Button>
      </>
    )
  }

  const passkeys = flow.ui.nodes.filter(({ attributes }) => attributes.name === 'passkey_remove')
  const qr = findNode(flow, 'totp_qr')?.attributes.src
  const secret = findNode(flow, 'totp_secret_key')?.attributes.text?.text
  const codes = findNode(flow, 'lookup_secret_codes')?.attributes.text?.text

  return (
    <div className="max-w-xl space-y-10">
      <FormErrors errors={errors} />
      {saved && (
        <p role="status" className="text-sm font-medium">
          {t('auth.security.saved')}
        </p>
      )}

      {hasGroup(flow, 'passkey') && (
        <Group title={t('auth.security.passkeys')}>
          {passkeys.length > 0 && (
            <ul className="divide-y divide-border/70">
              {passkeys.map((node) => {
                const given = node.meta?.label?.context?.display_name
                const name = typeof given === 'string' && given && given !== 'unnamed' ? given : t('auth.security.passkey')
                return (
                  <li key={String(node.attributes.value)} className="flex items-center justify-between gap-4 py-1">
                    <span className="min-w-0 truncate">{name}</span>
                    <Button
                      variant="ghost"
                      size="icon"
                      disabled={busy}
                      aria-label={t('auth.security.passkeyRemove', { name })}
                      onClick={() => void send(() => ({ method: 'passkey', passkey_remove: node.attributes.value }))}
                    >
                      <X className="h-4 w-4" aria-hidden="true" />
                    </Button>
                  </li>
                )
              })}
            </ul>
          )}
          <Button
            variant="secondary"
            className="gap-2"
            disabled={busy || !passkeySupported() || !findNode(flow, 'passkey_create_data')}
            onClick={() =>
              void send(async (current) => ({
                method: 'passkey',
                passkey_settings_register: await createPasskey(nodeValue(current, 'passkey_create_data')),
              }))
            }
          >
            <Fingerprint className="h-4 w-4" aria-hidden="true" />
            {t('auth.security.passkeyAdd')}
          </Button>
        </Group>
      )}

      {hasGroup(flow, 'password') && (
        <Group title={t('auth.security.password')}>
          <form
            className="flex flex-wrap items-end gap-3"
            onSubmit={onForm((data) => ({ method: 'password', password: data.get('password') }))}
          >
            <Field name="password" type="password" label={t('auth.security.passwordNew')} autoComplete="new-password" />
            <Button type="submit" variant="secondary" disabled={busy}>
              {t('auth.security.passwordChange')}
            </Button>
          </form>
        </Group>
      )}

      {hasGroup(flow, 'totp') && (
        <Group title={t('auth.security.totp')}>
          {findNode(flow, 'totp_unlink') ? (
            <Button variant="destructive" disabled={busy} onClick={() => void send(() => ({ method: 'totp', totp_unlink: true }))}>
              {t('auth.security.totpRemove')}
            </Button>
          ) : (
            <form
              className="space-y-4"
              onSubmit={onForm((data) => ({ method: 'totp', totp_code: String(data.get('code')).replace(/\s/g, '') }))}
            >
              <p className="text-sm text-muted-foreground">{t('auth.security.totpText')}</p>
              {qr && <img src={qr} alt={t('auth.security.totpQr')} className="h-44 w-44 rounded-md bg-white p-2" />}
              {secret && <p className="select-all break-all font-mono text-sm text-muted-foreground">{secret}</p>}
              <div className="flex flex-wrap items-end gap-3">
                <Field name="code" label={t('auth.login.totpLabel')} inputMode="numeric" autoComplete="one-time-code" />
                <Button type="submit" variant="secondary" disabled={busy}>
                  {t('auth.security.totpEnable')}
                </Button>
              </div>
            </form>
          )}
        </Group>
      )}

      {hasGroup(flow, 'lookup_secret') && (
        <Group title={t('auth.security.codes')}>
          {codes && <p className="select-all rounded-md bg-foreground/10 p-4 font-mono text-sm">{codes}</p>}
          <div className="flex flex-wrap gap-2">
            {LOOKUP_ACTIONS.filter(([name]) => findNode(flow, name)).map(([name, label]) => (
              <Button
                key={name}
                variant="secondary"
                disabled={busy}
                onClick={() => void send(() => ({ method: 'lookup_secret', [name]: true }))}
              >
                {t(label)}
              </Button>
            ))}
          </div>
        </Group>
      )}
    </div>
  )
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-4">
      <h3 className="text-lg font-medium">{title}</h3>
      {children}
    </section>
  )
}
