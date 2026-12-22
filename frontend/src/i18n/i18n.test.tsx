import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import tr from './locales/tr'
import {
  applyPreferredLanguage,
  availableLanguages,
  formatDuration,
  formatNumber,
  getLanguage,
  I18nProvider,
  languageDisplayName,
  plural,
  registerLocale,
  resetI18n,
  resolveLanguage,
  setLanguage,
  t,
  translateDynamic,
  useT,
} from '.'

const english = async () => ({
  default: {
    nav: { home: 'Home', accountMenu: 'Account menu: {name}' },
    errors: { generic: 'Something went wrong.' },
  },
})

const russian = async () => ({
  default: {
    browse: {
      results: plural({ one: '{count} результат', few: '{count} результата', many: '{count} результатов', other: '{count} результата' }),
    },
  },
})

afterEach(() => {
  resetI18n()
  vi.restoreAllMocks()
})

describe('translate', () => {
  it('interpolates named params and leaves numbers outside plurals as passed', () => {
    expect(t('nav.accountMenu', { name: 'Ada' })).toBe('Hesap menüsü: Ada')
    expect(t('browse.limitChanged', { requested: 5000, applied: 60 })).toBe(
      'Sunucu sayfa boyutunu 5000 yerine 60 olarak uyguladı.',
    )
  })

  it('formats the counted number of a plural in the language', () => {
    expect(t('browse.results', { count: 12345 })).toBe('12.345 sonuç')
  })

  it('rejects unknown keys and missing params at compile time', () => {
    // Never called: these lines only have to fail `tsc`.
    const unused = () => {
      // @ts-expect-error no such key
      t('nav.missing')
      // @ts-expect-error `name` is required
      t('nav.accountMenu')
      // @ts-expect-error wrong param name
      t('nav.accountMenu', { user: 'x' })
      // @ts-expect-error a plural needs `count`
      t('browse.results')
    }
    expect(unused).toBeTypeOf('function')
  })

  it('picks Russian plural forms by CLDR category', async () => {
    registerLocale('ru', russian)
    await setLanguage('ru')
    const at = (count: number) => t('browse.results', { count })
    expect(at(1)).toBe('1 результат')
    expect(at(3)).toBe('3 результата')
    expect(at(5)).toBe('5 результатов')
    expect(at(11)).toBe('11 результатов')
    expect(at(21)).toBe('21 результат')
    expect(at(1.5)).toBe('1,5 результата')
  })

  it('falls back to Turkish for a message the language lacks', async () => {
    registerLocale('en', english)
    await setLanguage('en')
    expect(t('nav.home')).toBe('Home')
    expect(t('nav.search')).toBe('Ara')
    expect(translateDynamic('genres.name.nope')).toBeUndefined()
  })

  it('has no placeholder-looking leftovers in the Turkish source', () => {
    expect(JSON.stringify(tr)).not.toMatch(/\$\{/)
  })
})

describe('language switching', () => {
  it('is Turkish only until another dictionary exists, and ignores unavailable ids', async () => {
    expect(availableLanguages()).toEqual(['tr'])
    await applyPreferredLanguage('de')
    expect(getLanguage()).toBe('tr')
    expect(localStorage.getItem('gmv_ui_language')).toBeNull()
  })

  it('applies the account language, mirrors it and sets <html lang>', async () => {
    registerLocale('en', english)
    await applyPreferredLanguage('en')
    expect(getLanguage()).toBe('en')
    expect(document.documentElement.lang).toBe('en')
    expect(localStorage.getItem('gmv_ui_language')).toBe('en')
  })

  it('keeps the current language when the chunk fails to load', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    registerLocale('en', () => Promise.reject(new Error('offline')))
    await setLanguage('en')
    expect(getLanguage()).toBe('tr')
    expect(t('nav.home')).toBe('Anasayfa')
  })

  it('lets the latest request win', async () => {
    registerLocale('en', english)
    const slow = setLanguage('en')
    setLanguage('tr')
    await slow
    expect(getLanguage()).toBe('tr')
  })

  it('re-renders subscribed components', async () => {
    registerLocale('en', english)
    function Label() {
      const translate = useT()
      return <p>{translate('nav.home')}</p>
    }
    render(<Label />)
    screen.getByText('Anasayfa')
    await act(async () => {
      await setLanguage('en')
    })
    screen.getByText('Home')
  })

  it('holds the first paint until the dictionary arrived', async () => {
    registerLocale('en', english)
    localStorage.setItem('gmv_ui_language', 'en')
    function Label() {
      return <p>{useT()('nav.home')}</p>
    }
    render(
      <I18nProvider>
        <Label />
      </I18nProvider>,
    )
    expect(screen.queryByText('Anasayfa')).toBeNull()
    await screen.findByText('Home')
  })

  it('still paints, in Turkish, when the first load fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    registerLocale('en', () => Promise.reject(new Error('offline')))
    localStorage.setItem('gmv_ui_language', 'en')
    render(<I18nProvider>ready</I18nProvider>)
    await screen.findByText('ready')
    expect(getLanguage()).toBe('tr')
  })
})

describe('resolveLanguage', () => {
  const available = ['tr', 'en', 'de', 'pt-BR'] as const

  it('prefers account, then mirror, then browser, then English', () => {
    const browser = ['de-AT', 'tr']
    expect(resolveLanguage({ account: 'tr', stored: 'en', browser, available })).toBe('tr')
    expect(resolveLanguage({ account: null, stored: 'en', browser, available })).toBe('en')
    expect(resolveLanguage({ stored: 'xx', browser, available })).toBe('de')
    expect(resolveLanguage({ browser: ['pt-PT'], available })).toBe('pt-BR')
    expect(resolveLanguage({ browser: ['ja'], available })).toBe('en')
    expect(resolveLanguage({ browser: ['ja'], available: ['tr'] })).toBe('tr')
  })
})

describe('format helpers', () => {
  it('follows the current language', async () => {
    expect(formatNumber(1234.5)).toBe('1.234,5')
    expect(formatDuration(134)).toBe('2s 14dk')
    expect(languageDisplayName('de')).toBe('Almanca')
    expect(languageDisplayName('not a tag')).toBeUndefined()
    registerLocale('en', english)
    await setLanguage('en')
    expect(formatNumber(1234.5)).toBe('1,234.5')
    expect(languageDisplayName('de')).toBe('German')
  })
})
