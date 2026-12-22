import { afterEach, describe, expect, it } from 'vitest'
import { describeError } from '../lib/apiError'
import { registerLocale, resetI18n, serverText, setLanguage } from '.'

const rejection = (data: unknown) => ({ response: { data } })

async function english() {
  registerLocale('en', async () => ({
    default: { errors: { generic: 'Something went wrong.', too_many: 'Wait {seconds} seconds.', sync_cooldown: 'Again in {retry_after} s.' } },
  }))
  await setLanguage('en')
}

afterEach(resetI18n)

describe('server errors', () => {
  it('shows the server text in Turkish when the code has no translation', () => {
    expect(describeError(rejection({ code: 'nope', detail: 'Liste bulunamadı' }), 'yedek')).toBe('Liste bulunamadı')
    expect(describeError(rejection({ error: 'Eski biçim' }), 'yedek')).toBe('Eski biçim')
    expect(describeError(rejection({}), 'yedek')).toBe('yedek')
    expect(describeError(new Error('network'), 'yedek')).toBe('yedek')
  })

  it('translates by code with params, and never leaks Turkish into another language', async () => {
    await english()
    expect(describeError(rejection({ code: 'too_many', detail: 'x', params: { seconds: 5 } }), 'f')).toBe(
      'Wait 5 seconds.',
    )
    expect(describeError(rejection({ code: 'too_many', params: { seconds: 7 } }), 'f')).toBe('Wait 7 seconds.')
    expect(describeError(rejection({ code: 'nope', detail: 'Liste bulunamadı' }), 'f')).toBe('Something went wrong.')
    expect(serverText('Sağlayıcı yanıt vermedi')).toBe('Something went wrong.')
    expect(describeError(rejection({ code: 'sync_cooldown', detail: 'x', retry_after: 9 }), 'f')).toBe('Again in 9 s.')
  })
})
