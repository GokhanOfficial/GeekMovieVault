import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import * as preferences from '../../api/preferences'
import { getLanguage, LANGUAGE_NAMES, registerLocale, resetI18n, t } from '../../i18n'
import tr from '../../i18n/locales/tr'
import { axe } from '../../test/axe'
import { resetLanguageChoice } from './languageChoice'
import { LanguageSection } from './LanguageSection'

const auth = vi.hoisted(() => ({ user: { id: 1, ui_language: null as string | null } }))
vi.mock('../../auth/AuthContext', () => ({
  useAuth: () => ({
    setUser: (next: (user: typeof auth.user) => typeof auth.user) => {
      auth.user = next(auth.user)
    },
  }),
}))

const MIRROR = 'gmv_ui_language'

/** A stand-in dictionary that differs from Turkish only in the picker's label. */
const dictionary = (label: string) => ({
  default: { ...tr, settings: { ...tr.settings, language: { ...tr.settings.language, label } } },
})

function deferred() {
  let resolve!: () => void
  let reject!: (error: Error) => void
  const promise = new Promise<void>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const spyOnSave = () => vi.spyOn(preferences, 'updatePreferences')
let save: ReturnType<typeof spyOnSave>

beforeEach(() => {
  auth.user = { id: 1, ui_language: null }
  registerLocale('en', async () => dictionary('label-en'))
  registerLocale('de', async () => dictionary('label-de'))
  save = spyOnSave().mockResolvedValue({} as never)
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  resetI18n()
  resetLanguageChoice()
  vi.restoreAllMocks()
})

const picker = () => screen.getByRole('combobox')
const choose = (id: string) => userEvent.selectOptions(picker(), id)

describe('LanguageSection', () => {
  it('lists languages by their own names, accessibly', async () => {
    const { container } = render(<LanguageSection />)
    expect(screen.getByRole('combobox', { name: t('settings.language.label') })).toHaveValue('tr')
    expect(screen.getAllByRole('option').map((option) => option.textContent)).toEqual(Object.values(LANGUAGE_NAMES))
    expect(await axe(container)).toHaveNoViolations()
  })

  it('switches at once and records the choice everywhere once saved', async () => {
    const request = deferred()
    save.mockReturnValue(request.promise as never)
    render(<LanguageSection />)
    await choose('en')
    expect(screen.getByRole('combobox', { name: 'label-en' })).toHaveValue('en')
    expect(save).toHaveBeenCalledWith({ ui_language: 'en' })
    await act(async () => request.resolve())
    expect(auth.user.ui_language).toBe('en')
    expect(localStorage.getItem(MIRROR)).toBe('en')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('goes back and says so when saving fails', async () => {
    save.mockRejectedValue(new Error('offline'))
    render(<LanguageSection />)
    await choose('en')
    await waitFor(() => expect(getLanguage()).toBe('tr'))
    expect(screen.getByRole('alert')).toHaveTextContent(t('settings.language.saveFailed'))
    expect(picker()).toHaveValue('tr')
    expect(auth.user.ui_language).toBeNull()
    expect(localStorage.getItem(MIRROR)).toBeNull()
  })

  it('stays put, saves nothing and says so when the language file cannot be downloaded', async () => {
    registerLocale('en', () => Promise.reject(new Error('chunk')))
    render(<LanguageSection />)
    await choose('en')
    expect(await screen.findByRole('alert')).toHaveTextContent(t('settings.language.loadFailed'))
    expect(picker()).toHaveValue('tr')
    expect(save).not.toHaveBeenCalled()
  })

  it('lets the last of two quick choices win, saving in order', async () => {
    const first = deferred()
    save.mockReturnValueOnce(first.promise as never)
    render(<LanguageSection />)
    await choose('en')
    await choose('de')
    expect(save).toHaveBeenCalledTimes(1)
    await act(async () => first.resolve())
    expect(save.mock.calls.map(([body]) => body.ui_language)).toEqual(['en', 'de'])
    expect(getLanguage()).toBe('de')
    expect(auth.user.ui_language).toBe('de')
    expect(localStorage.getItem(MIRROR)).toBe('de')
  })

  it('returns to the last saved language when the newer save fails', async () => {
    render(<LanguageSection />)
    await choose('en')
    save.mockRejectedValue(new Error('offline'))
    await choose('de')
    await waitFor(() => expect(getLanguage()).toBe('en'))
    expect(auth.user.ui_language).toBe('en')
    expect(localStorage.getItem(MIRROR)).toBe('en')
  })

  it('ignores a slow download overtaken by a later choice', async () => {
    const slow = deferred()
    registerLocale('en', () => slow.promise.then(() => dictionary('label-en')))
    render(<LanguageSection />)
    await choose('en')
    await choose('de')
    await act(async () => slow.resolve())
    expect(getLanguage()).toBe('de')
    expect(save.mock.calls.map(([body]) => body.ui_language)).toEqual(['de'])
  })

  it('keeps the earlier choice when a later download fails', async () => {
    const first = deferred()
    save.mockReturnValueOnce(first.promise as never)
    registerLocale('de', () => Promise.reject(new Error('chunk')))
    render(<LanguageSection />)
    await choose('en')
    await choose('de')
    await act(async () => first.resolve())
    expect(getLanguage()).toBe('en')
    expect(auth.user.ui_language).toBe('en')
    expect(screen.getByRole('alert')).toBeInTheDocument()
  })
})
