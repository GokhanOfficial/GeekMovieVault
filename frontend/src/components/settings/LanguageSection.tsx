import { useCallback, useId, useSyncExternalStore } from 'react'
import { useAuth } from '../../auth/AuthContext'
import { availableLanguages, isLanguage, LANGUAGE_NAMES, LOCALES, useLanguage, useT, type Language } from '../../i18n'
import { chooseLanguage, getLanguageChoice, subscribeLanguageChoice } from './languageChoice'
import { SettingsSection } from './SettingsSection'

/** The interface-language picker. */
export function LanguageSection() {
  const t = useT()
  const language = useLanguage()
  const { setUser } = useAuth()
  const { pending, error } = useSyncExternalStore(subscribeLanguageChoice, getLanguageChoice)
  const selectId = useId()
  const errorId = useId()
  const onSaved = useCallback(
    (saved: Language) => setUser((user) => user && { ...user, ui_language: saved }),
    [setUser],
  )

  return (
    <SettingsSection
      id="settings-language"
      title={t('settings.language.title')}
      description={t('settings.language.description')}
    >
      <label htmlFor={selectId} className="sr-only">
        {t('settings.language.label')}
      </label>
      <select
        id={selectId}
        value={pending ?? language}
        aria-describedby={error ? errorId : undefined}
        onChange={(event) => {
          if (isLanguage(event.target.value)) void chooseLanguage(event.target.value, onSaved)
        }}
        className="min-h-11 w-full max-w-xs rounded-md border border-input bg-background px-4 py-2 text-base transition-colors hover:border-foreground/30 focus-visible:border-primary"
      >
        {availableLanguages().map((id) => (
          <option key={id} value={id} lang={LOCALES[id]}>
            {LANGUAGE_NAMES[id]}
          </option>
        ))}
      </select>
      {error && (
        <p id={errorId} role="alert" className="mt-3 text-sm text-destructive">
          {t(`settings.language.${error}`)}
        </p>
      )}
    </SettingsSection>
  )
}
