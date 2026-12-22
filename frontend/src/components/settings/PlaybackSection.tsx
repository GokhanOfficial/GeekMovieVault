import { useEffect, useId, useState, useSyncExternalStore } from 'react'
import { clearTrackChoices, type LanguagePair, type PlaybackGroup, type PlaybackPreferences } from '../../api/preferences'
import { forgetUnsaved } from '../../hooks/trackChoiceSaver'
import { compare, languageDisplayName, useLanguage, useT } from '../../i18n'
import { TRACK_LANGUAGES, type TrackLanguage } from '../../lib/trackLanguages'
import { Button } from '../ui/button'
import { Dialog, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/dialog'
import { Skeleton } from '../ui/skeleton'
import { changePlayback, getPlaybackState, loadPlayback, subscribePlayback } from './playbackStore'
import { SettingsSection } from './SettingsSection'
import { Switch } from './Switch'

const GROUPS: PlaybackGroup[] = ['movie', 'series']
const KINDS = ['audio', 'subtitle'] as const

interface Option {
  id: TrackLanguage
  name: string
}

/** As the server stores a pair: no secondary without a primary, and never the same twice. */
function normalize([primary, secondary]: LanguagePair): LanguagePair {
  if (!primary) return [secondary, '']
  return [primary, secondary === primary ? '' : secondary]
}

/** Default audio and subtitle languages, and the picks remembered per title. */
export function PlaybackSection() {
  const t = useT()
  useLanguage()
  const { values, loadFailed, saveFailed } = useSyncExternalStore(subscribePlayback, getPlaybackState)
  const hintId = useId()

  useEffect(() => {
    void loadPlayback()
  }, [])

  const options: Option[] = TRACK_LANGUAGES.map((id) => ({ id, name: languageDisplayName(id) ?? id })).sort((a, b) =>
    compare(a.name, b.name),
  )

  return (
    <SettingsSection
      id="settings-playback"
      title={t('settings.playback.title')}
      description={t('settings.playback.description')}
    >
      {values ? (
        <div className="space-y-8">
          <p id={hintId} className="text-sm text-muted-foreground">
            {t('settings.playback.subtitleHint')}
          </p>
          {GROUPS.map((group) => (
            <GroupFields
              key={group}
              group={group}
              value={values[group]}
              options={options}
              hintId={hintId}
              onChange={(next) => changePlayback({ [group]: next })}
            />
          ))}
          {saveFailed && (
            <p role="alert" className="text-sm text-destructive">
              {t('settings.playback.saveFailed')}
            </p>
          )}
          <Remembered
            enabled={values.remember_tracks}
            onToggle={(remember_tracks) => changePlayback({ remember_tracks })}
          />
        </div>
      ) : loadFailed ? (
        <div role="alert" className="space-y-4">
          <p className="text-sm text-destructive">{t('settings.playback.loadFailed')}</p>
          <Button variant="secondary" onClick={() => void loadPlayback()}>
            {t('settings.playback.retry')}
          </Button>
        </div>
      ) : (
        <div aria-busy="true" data-testid="playback-loading" className="grid gap-4 sm:grid-cols-2">
          {[0, 1, 2, 3].map((index) => (
            <Skeleton key={index} className="h-11" />
          ))}
        </div>
      )}
    </SettingsSection>
  )
}

function GroupFields({
  group,
  value,
  options,
  hintId,
  onChange,
}: {
  group: PlaybackGroup
  value: PlaybackPreferences
  options: Option[]
  hintId: string
  onChange: (next: PlaybackPreferences) => void
}) {
  const t = useT()
  const id = useId()
  const legendId = `${id}-legend`

  return (
    <fieldset className="min-w-0">
      <legend id={legendId} className="mb-3 font-medium">
        {t(`settings.playback.groups.${group}`)}
      </legend>
      <div className="grid gap-4 sm:grid-cols-2">
        {KINDS.flatMap((kind) =>
          ([0, 1] as const).map((rank) => {
            const [primary] = value[kind]
            const key = `${kind}${rank === 0 ? 'Primary' : 'Secondary'}` as const
            const selectId = `${id}-${key}`
            return (
              <div key={key} className="flex min-w-0 flex-col justify-end gap-1.5">
                <label id={`${selectId}-label`} htmlFor={selectId} className="break-words text-sm text-muted-foreground">
                  {t(`settings.playback.${key}`)}
                </label>
                <select
                  id={selectId}
                  aria-labelledby={`${legendId} ${selectId}-label`}
                  aria-describedby={kind === 'subtitle' ? hintId : undefined}
                  value={value[kind][rank]}
                  disabled={rank === 1 && !primary}
                  onChange={(event) => {
                    const pair: LanguagePair = [...value[kind]]
                    pair[rank] = event.target.value as TrackLanguage | ''
                    onChange({ ...value, [kind]: normalize(pair) })
                  }}
                  className="min-h-11 w-full min-w-0 rounded-md border border-input bg-background px-4 py-2 text-base transition-colors hover:border-foreground/30 focus-visible:border-primary disabled:cursor-not-allowed disabled:opacity-50"
                >
                  <option value="">{t('settings.playback.none')}</option>
                  {options
                    .filter((option) => rank === 0 || option.id !== primary)
                    .map((option) => (
                      <option key={option.id} value={option.id}>
                        {option.name}
                      </option>
                    ))}
                </select>
              </div>
            )
          }),
        )}
      </div>
    </fieldset>
  )
}

function Remembered({ enabled, onToggle }: { enabled: boolean; onToggle: (next: boolean) => void }) {
  const t = useT()
  const [confirming, setConfirming] = useState(false)
  const [clearing, setClearing] = useState(false)
  const [result, setResult] = useState<'cleared' | 'clearFailed' | null>(null)

  const clear = async () => {
    setClearing(true)
    try {
      await clearTrackChoices()
      forgetUnsaved()
      setResult('cleared')
    } catch (error) {
      console.error('Could not delete the remembered picks', error)
      setResult('clearFailed')
    } finally {
      setClearing(false)
      setConfirming(false)
    }
  }

  return (
    <div className="space-y-4 border-t border-border/70 pt-6">
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0">
          <p>{t('settings.playback.remember')}</p>
          <p className="mt-1 text-sm text-muted-foreground">{t('settings.playback.rememberDescription')}</p>
        </div>
        <Switch label={t('settings.playback.remember')} checked={enabled} onCheckedChange={onToggle} />
      </div>
      <Button
        variant="outline"
        className="h-auto min-h-11 whitespace-normal"
        onClick={() => {
          setResult(null)
          setConfirming(true)
        }}
      >
        {t('settings.playback.clear')}
      </Button>
      <p role="status" className="text-sm text-muted-foreground">
        {result === 'cleared' && t('settings.playback.cleared')}
      </p>
      {result === 'clearFailed' && (
        <p role="alert" className="text-sm text-destructive">
          {t('settings.playback.clearFailed')}
        </p>
      )}

      <Dialog open={confirming} onOpenChange={setConfirming}>
        <DialogHeader>
          <DialogTitle>{t('settings.playback.clear')}</DialogTitle>
          <DialogDescription>{t('settings.playback.clearConfirm')}</DialogDescription>
        </DialogHeader>
        <DialogFooter className="mt-6">
          <Button variant="outline" onClick={() => setConfirming(false)}>
            {t('settings.playback.clearCancel')}
          </Button>
          <Button variant="destructive" disabled={clearing} onClick={() => void clear()}>
            {t('settings.playback.clearAction')}
          </Button>
        </DialogFooter>
      </Dialog>
    </div>
  )
}
