import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode, type Ref } from 'react'
import { Fingerprint } from 'lucide-react'
import {
  createFlow,
  findNode,
  flowErrors,
  hasGroup,
  isStaleFlow,
  kratosErrorKey,
  KratosError,
  logout,
  nodeValue,
  submitFlow,
  type KratosFlow,
} from '../api/kratos'
import { Button } from '../components/ui/button'
import { Input, type InputProps } from '../components/ui/input'
import { useT, type MessageKey } from '../i18n'
import { cn } from '../lib/utils'
import { getPasskey, isPasskeyCancelled, passkeySupported } from '../lib/webauthn'
import { useAuth } from './AuthContext'

const TABS = ['passkey', 'password'] as const
type Tab = (typeof TABS)[number]
type Factor = 'totp' | 'lookup'
type Body = Record<string, unknown>

const primary = 'w-full hover:bg-primary/90'

/**
 * The Kratos login form. It never leaves the page: the second factor, an expired
 * form and every refusal are handled here.
 */
export default function LoginForm({
  reauthenticate,
  onSignedIn,
}: {
  /** Ask for the credentials again although a session is open. */
  reauthenticate: boolean
  onSignedIn: () => void
}) {
  const { refresh } = useAuth()
  const t = useT()
  const id = useId()
  const [flow, setFlow] = useState<KratosFlow | null>(null)
  const [tab, setTab] = useState<Tab>('passkey')
  const [factor, setFactor] = useState<Factor>('totp')
  const [errors, setErrors] = useState<MessageKey[]>([])
  const [busy, setBusy] = useState(true)
  const tabRefs = useRef<Partial<Record<Tab, HTMLButtonElement | null>>>({})
  // The latest callbacks, so that opening the form does not depend on them.
  const latest = useRef({ refresh, onSignedIn })
  latest.current = { refresh, onSignedIn }
  const started = useRef(false)
  const codeRef = useRef<HTMLInputElement>(null)

  const secondFactor = flow?.requested_aal === 'aal2'
  const passkeyReady = passkeySupported() && Boolean(flow && findNode(flow, 'passkey_challenge'))

  const open = useCallback(
    async (aal2: boolean) => {
      const next = await createFlow('login', aal2 ? { aal: 'aal2' } : reauthenticate ? { refresh: 'true' } : {})
      setFlow(next)
      if (aal2) setFactor(hasGroup(next, 'totp') ? 'totp' : 'lookup')
      else if (!passkeySupported() || !findNode(next, 'passkey_challenge')) setTab('password')
    },
    [reauthenticate],
  )

  /** Kratos has a session. The server decides what it is worth. */
  const enter = useCallback(async () => {
    let session
    try {
      session = await latest.current.refresh()
    } catch {
      throw new KratosError(0, 'session')
    }
    if (session.second_factor_required) await open(true)
    else if (!session.user) setErrors(['auth.error.cookie'])
    // A pending account stays: the page swaps this form for the approval notice.
    else if (!session.pending_approval) latest.current.onSignedIn()
  }, [open])

  const run = useCallback(
    async (action: () => Promise<void>, aal2 = false) => {
      setBusy(true)
      setErrors([])
      try {
        try {
          await action()
        } catch (err) {
          if (isStaleFlow(err)) {
            await open(aal2)
            setErrors(['auth.error.expired'])
          } else if (err instanceof KratosError && err.code === 'session_already_available') await enter()
          else throw err
        }
      } catch (err) {
        setErrors([isPasskeyCancelled(err) ? 'auth.error.passkeyCancelled' : kratosErrorKey(err)])
      } finally {
        setBusy(false)
      }
    },
    [enter, open],
  )

  useEffect(() => {
    // Two flows opened at once would fight over the anti-CSRF cookie.
    if (started.current) return
    started.current = true
    void run(() => open(false))
  }, [open, run])

  // The field that had the focus is gone; continue in the one that replaced it.
  useEffect(() => {
    if (secondFactor) codeRef.current?.focus()
  }, [secondFactor, factor])

  const submit = (build: (current: KratosFlow) => Body | Promise<Body>) =>
    run(async () => {
      if (!flow) return
      const result = await submitFlow('login', flow, await build(flow))
      if (result.kind === 'ok') await enter()
      else if (result.kind === 'aal2') await open(true)
      else {
        setFlow(result.flow)
        setErrors(flowErrors(result.flow))
      }
    }, secondFactor)

  const onForm = (build: (data: FormData, current: KratosFlow) => Body) => (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const data = new FormData(event.currentTarget)
    void submit((current) => build(data, current))
  }

  const switchAccount = () =>
    run(async () => {
      await logout()
      await open(false)
    })

  const selectTab = (next: Tab) => {
    setErrors([])
    setTab(next)
  }
  const onTabKey = (event: KeyboardEvent) => {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
    event.preventDefault()
    const next = tab === 'passkey' ? 'password' : 'passkey'
    selectTab(next)
    tabRefs.current[next]?.focus()
  }

  let body: ReactNode
  if (!flow) {
    body = busy ? (
      <p role="status" className="text-sm text-muted-foreground">
        {t('auth.login.opening')}
      </p>
    ) : (
      <Button className={primary} onClick={() => void run(() => open(false))}>
        {t('common.retry')}
      </Button>
    )
  } else if (secondFactor) {
    const both = hasGroup(flow, 'totp') && hasGroup(flow, 'lookup_secret')
    body = (
      <form
        key={factor}
        className="space-y-4"
        onSubmit={onForm((data) => {
          const code = String(data.get('code')).replace(/\s/g, '')
          return factor === 'totp' ? { method: 'totp', totp_code: code } : { method: 'lookup_secret', lookup_secret: code }
        })}
      >
        <p className="text-sm text-muted-foreground">{t(factor === 'totp' ? 'auth.login.totpText' : 'auth.login.lookupText')}</p>
        <Field
          name="code"
          label={t(factor === 'totp' ? 'auth.login.totpLabel' : 'auth.login.lookupLabel')}
          autoComplete="one-time-code"
          inputMode={factor === 'totp' ? 'numeric' : 'text'}
          autoCapitalize="none"
          spellCheck={false}
          ref={codeRef}
        />
        <Button type="submit" className={primary} disabled={busy}>
          {t('auth.login.verify')}
        </Button>
        <div className="flex flex-col">
          {both && (
            <Button
              variant="ghost"
              disabled={busy}
              onClick={() => {
                setErrors([])
                setFactor(factor === 'totp' ? 'lookup' : 'totp')
              }}
            >
              {t(factor === 'totp' ? 'auth.login.useLookup' : 'auth.login.useTotp')}
            </Button>
          )}
          <Button variant="ghost" disabled={busy} onClick={() => void switchAccount()}>
            {t('auth.login.switchAccount')}
          </Button>
        </div>
      </form>
    )
  } else {
    // When confirming an open session Kratos fixes the account and hides the field.
    const fixed = findNode(flow, 'identifier')?.attributes.type === 'hidden' ? nodeValue(flow, 'identifier') : ''
    body = (
      <>
        <div role="tablist" aria-label={t('auth.login.methods')} className="grid grid-cols-2 gap-1 rounded-full bg-foreground/10 p-1">
          {TABS.map((item) => (
            <button
              key={item}
              ref={(node) => {
                tabRefs.current[item] = node
              }}
              type="button"
              role="tab"
              id={`${id}-${item}`}
              aria-selected={tab === item}
              aria-controls={`${id}-panel`}
              tabIndex={tab === item ? 0 : -1}
              onClick={() => selectTab(item)}
              onKeyDown={onTabKey}
              className={cn(
                'min-h-11 rounded-full px-4 text-sm font-semibold transition-colors',
                tab === item ? 'bg-background shadow-sm' : 'text-muted-foreground hover:text-foreground',
              )}
            >
              {t(`auth.login.tabs.${item}`)}
            </button>
          ))}
        </div>
        <div role="tabpanel" id={`${id}-panel`} aria-labelledby={`${id}-${tab}`} className="mt-5">
          {tab === 'passkey' ? (
            <div className="space-y-4">
              <p className="text-sm text-muted-foreground">
                {t(passkeyReady ? 'auth.login.passkeyText' : 'auth.login.passkeyUnavailable')}
              </p>
              <Button
                className={cn(primary, 'gap-2')}
                disabled={busy || !passkeyReady}
                onClick={() =>
                  void submit(async (current) => ({
                    method: 'passkey',
                    passkey_login: await getPasskey(nodeValue(current, 'passkey_challenge')),
                  }))
                }
              >
                <Fingerprint className="h-4 w-4" aria-hidden="true" />
                {t('auth.login.withPasskey')}
              </Button>
            </div>
          ) : (
            <form
              className="space-y-4"
              onSubmit={onForm((data, current) => ({
                method: 'password',
                identifier: String(data.get('identifier') ?? nodeValue(current, 'identifier')).trim(),
                password: data.get('password'),
              }))}
            >
              {fixed ? (
                <p className="break-words text-sm text-muted-foreground">{t('auth.login.confirmAccount', { account: fixed })}</p>
              ) : (
                <Field name="identifier" label={t('auth.login.identifier')} autoComplete="username" autoCapitalize="none" spellCheck={false} />
              )}
              <Field name="password" type="password" label={t('auth.login.password')} autoComplete="current-password" />
              <Button type="submit" className={primary} disabled={busy}>
                {t('auth.login.submit')}
              </Button>
            </form>
          )}
        </div>
      </>
    )
  }

  return (
    <div className="mt-7" aria-busy={busy}>
      <FormErrors errors={errors} className="mb-5" />
      {body}
    </div>
  )
}

export function FormErrors({ errors, className }: { errors: MessageKey[]; className?: string }) {
  const t = useT() as (key: MessageKey) => string
  if (!errors.length) return null
  return (
    <div role="alert" className={cn('space-y-1 text-sm font-semibold text-destructive', className)}>
      {errors.map((key) => (
        <p key={key}>{t(key)}</p>
      ))}
    </div>
  )
}

/** A required input under its label. */
export function Field({ label, ...props }: InputProps & { label: string; ref?: Ref<HTMLInputElement> }) {
  const id = useId()
  return (
    <div className="min-w-0 flex-1">
      <label htmlFor={id} className="mb-1.5 block text-sm font-medium">
        {label}
      </label>
      <Input id={id} required {...props} />
    </div>
  )
}
