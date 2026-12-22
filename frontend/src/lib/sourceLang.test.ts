import { afterEach, expect, it } from 'vitest'
import { resetI18n, setLanguage, t } from '../i18n'
import { sourceLangLabel } from './sourceLang'

afterEach(resetI18n)

it('words the known language tags for the viewer and leaves provider text alone', async () => {
  expect(sourceLangLabel('TR Dublaj', t)).toBe(t('sources.lang.dub'))
  await setLanguage('en')
  expect(sourceLangLabel('TR Dublaj', t)).toBe(t('sources.lang.dub'))
  expect(sourceLangLabel('TR Dublaj', t)).not.toBe('TR Dublaj')
  expect(sourceLangLabel('Dual Audio', t)).toBe('Dual Audio')
})
