import { useCallback, useEffect, useState, useSyncExternalStore, type ReactNode } from 'react'
import { applyPreferredLanguage, getLanguage, subscribe, t, type Translate } from './core'
import type { Language } from './languages'

export function useLanguage(): Language {
  return useSyncExternalStore(subscribe, getLanguage)
}

/**
 * The translator for components. Calling it subscribes the component to language
 * changes, and its identity changes with the language, so it is safe as a memo
 * or effect dependency.
 */
export function useT(): Translate {
  const language = useLanguage()
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return useCallback<Translate>((key, ...args) => t(key, ...args), [language])
}

/**
 * Holds the first paint until the visitor's dictionary is there (immediately for
 * Turkish), so no screen flashes in the wrong language.
 */
export function I18nProvider({ children }: { children: ReactNode }) {
  const [initial] = useState(() => applyPreferredLanguage())
  const [ready, setReady] = useState(initial === undefined)
  const language = useLanguage()

  useEffect(() => {
    void initial?.then(() => setReady(true))
  }, [initial])

  useEffect(() => {
    document.documentElement.lang = language
  }, [language])

  return ready ? <>{children}</> : null
}
