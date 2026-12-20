import { useState } from 'react'
import { Check, ChevronDown, Copy, ExternalLink, Loader2 } from 'lucide-react'
import type { IntegrationStatus } from '../../api/tracking'
import { cn } from '../../lib/utils'
import { Button } from '../ui/button'
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/dialog'
import { Input } from '../ui/input'
import { PROVIDER_META, buildCallbackUri, validateOwnApp, type ProviderFormState } from './integrations'

export interface OwnAppSectionProps {
  provider: 'trakt' | 'simkl'
  status: IntegrationStatus
  form: ProviderFormState
  copied: boolean
  /** The running action's verb, or null when this service is idle. */
  busy: string | null
  onFormChange: (patch: Partial<ProviderFormState>) => void
  onCopyCallback: (uri: string) => void
  onSaveOwnApp: () => void
  onRevertToServer: () => void
}

/**
 * "Kendi uygulamanı kullan": the viewer registers an OAuth app of their own on
 * the provider's site and connects with it instead of the shared one. A new
 * client invalidates the old client's tokens, so saving or reverting while
 * connected is confirmed first.
 */
export function OwnAppSection(props: OwnAppSectionProps) {
  const { provider, status, form, busy } = props
  const meta = PROVIDER_META[provider]
  const source = status.credential_source
  // With the shared app it stays out of the way; otherwise it is where the viewer works.
  const [open, setOpen] = useState(source !== 'server')
  const [confirm, setConfirm] = useState<'save' | 'revert' | null>(null)
  const [fieldError, setFieldError] = useState('')
  const locked = busy !== null
  const sectionId = `${provider}-own-app`
  const callbackUri = buildCallbackUri(provider)

  const requestSave = () => {
    const problem = validateOwnApp(provider, form, source)
    setFieldError(problem ?? '')
    if (problem) return
    // A new secret alone leaves the client ID, and so the connection, as it is.
    const changesClient = form.api_key.trim() !== ''
    if (status.connected && changesClient) setConfirm('save')
    else props.onSaveOwnApp()
  }

  const requestRevert = () => {
    if (status.connected) setConfirm('revert')
    else props.onRevertToServer()
  }

  const confirmed = () => {
    if (confirm === 'save') props.onSaveOwnApp()
    else if (confirm === 'revert') props.onRevertToServer()
    setConfirm(null)
  }

  return (
    <div data-testid={`${provider}-own-app`} className="mt-6">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={sectionId}
        onClick={() => setOpen((value) => !value)}
        className="inline-flex min-h-11 items-center gap-2 rounded-md text-sm font-medium text-muted-foreground hover:text-foreground"
      >
        Kendi uygulamanı kullan
        <ChevronDown className={cn('h-4 w-4 transition-transform', open && 'rotate-180')} aria-hidden="true" />
      </button>
      {source === 'user' && (
        <span className="ml-3 rounded-full bg-primary/15 px-2.5 py-1 text-xs font-semibold text-primary">
          Kendi uygulaman
        </span>
      )}

      <div id={sectionId} hidden={!open} className="max-w-2xl">
        {open && (
          <div className="mt-3 space-y-6">
            <p className="max-w-[60ch] text-sm text-muted-foreground">
              Ortak uygulama yerine kendi {meta.title} uygulamanla bağlanabilirsin. Uygulamayı {meta.title}{' '}
              sitesinde sen oluşturursun; anahtarların yalnızca hesabına kaydedilir.
            </p>

            <ol className="list-decimal space-y-4 pl-5 text-sm text-muted-foreground">
              <li className="space-y-2 pl-1">
                <span className="block">
                  {meta.title} sitesinde yeni bir uygulama oluştur ve Redirect URI alanına bu adresi birebir
                  yapıştır:
                </span>
                <div className="flex flex-wrap items-center gap-2 sm:flex-nowrap">
                  <code
                    data-testid={`${provider}-callback-uri`}
                    className="flex min-h-11 min-w-0 flex-1 basis-full select-all items-center break-all rounded-md bg-foreground/[0.06] px-4 py-2 font-sans text-sm text-foreground sm:basis-0"
                  >
                    {callbackUri}
                  </code>
                  <Button
                    variant="secondary"
                    aria-label={`${meta.title} Callback URI kopyala`}
                    onClick={() => props.onCopyCallback(callbackUri)}
                  >
                    {props.copied ? (
                      <>
                        <Check className="mr-2 h-4 w-4 text-positive" aria-hidden="true" />
                        Kopyalandı
                      </>
                    ) : (
                      <>
                        <Copy className="mr-2 h-4 w-4" aria-hidden="true" />
                        Kopyala
                      </>
                    )}
                  </Button>
                </div>
                <a
                  href={meta.consoleUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex min-h-11 items-center gap-2 rounded-md font-semibold text-primary underline-offset-4 hover:underline"
                >
                  {meta.consoleLabel}
                  <ExternalLink className="h-4 w-4" aria-hidden="true" />
                </a>
                {provider === 'trakt' ? (
                  <ul className="list-disc space-y-1 pl-5">
                    <li>Trakt artık secret vermiyor olabilir; Client ID yeterli.</li>
                    <li>
                      Development modundaki uygulamanda kendi kullanıcı adını Members listesine ekle, yoksa giriş
                      yapamazsın.
                    </li>
                  </ul>
                ) : (
                  <p>SIMKL için Client ID ve Client Secret birlikte gerekli.</p>
                )}
              </li>
              <li className="space-y-3 pl-1">
                <span className="block">Uygulamanın anahtarlarını gir ve kaydet.</span>
                <div className="grid gap-4 sm:grid-cols-2">
                  <div className="space-y-1.5">
                    <label htmlFor={`${provider}-api-key`} className="text-sm text-muted-foreground">
                      {meta.title} Client ID
                    </label>
                    <Input
                      id={`${provider}-api-key`}
                      type="password"
                      autoComplete="off"
                      required={source !== 'user'}
                      placeholder={status.api_key_masked ? `Kayıtlı: ${status.api_key_masked}` : undefined}
                      value={form.api_key}
                      disabled={locked}
                      onChange={(e) => {
                        setFieldError('')
                        props.onFormChange({ api_key: e.target.value })
                      }}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <label htmlFor={`${provider}-api-secret`} className="text-sm text-muted-foreground">
                      {meta.title} Client Secret
                    </label>
                    <Input
                      id={`${provider}-api-secret`}
                      type="password"
                      autoComplete="off"
                      required={provider === 'simkl'}
                      aria-describedby={provider === 'trakt' ? `${provider}-secret-optional` : undefined}
                      placeholder={status.has_api_secret ? 'Kayıtlı' : undefined}
                      value={form.api_secret}
                      disabled={locked}
                      onChange={(e) => {
                        setFieldError('')
                        props.onFormChange({ api_secret: e.target.value })
                      }}
                    />
                    {provider === 'trakt' && (
                      <p id={`${provider}-secret-optional`} className="text-xs text-muted-foreground">
                        İsteğe bağlı
                      </p>
                    )}
                  </div>
                </div>
                {fieldError && (
                  <p role="alert" className="text-destructive">
                    {fieldError}
                  </p>
                )}
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                  <Button variant="secondary" disabled={locked} onClick={requestSave}>
                    {busy === 'save-app' && <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                    Kaydet
                  </Button>
                  {source === 'user' && status.server_credentials && (
                    <Button variant="ghost" disabled={locked} onClick={requestRevert}>
                      {busy === 'revert-app' && (
                        <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
                      )}
                      Ortak uygulamaya dön
                    </Button>
                  )}
                </div>
              </li>
              <li className="pl-1">Kaydettikten sonra yukarıdaki “Bağla” ile kendi uygulamanla giriş yap.</li>
            </ol>
          </div>
        )}
      </div>

      <Dialog open={confirm !== null} onOpenChange={(next) => !next && setConfirm(null)}>
        <DialogHeader>
          <DialogTitle>
            {confirm === 'revert' ? 'Ortak uygulamaya dönülsün mü?' : 'Uygulama değiştirilsin mi?'}
          </DialogTitle>
          <DialogDescription>
            {confirm === 'revert'
              ? 'Ortak uygulamaya dönünce mevcut bağlantı kesilir ve yeniden giriş yapman gerekir.'
              : 'Uygulama bilgileri değişirse mevcut bağlantı kesilir ve yeniden giriş yapman gerekir.'}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setConfirm(null)}>
            Vazgeç
          </Button>
          <Button variant="destructive" onClick={confirmed}>
            {confirm === 'revert' ? 'Evet, dön' : 'Değiştir'}
          </Button>
        </DialogFooter>
      </Dialog>
    </div>
  )
}
