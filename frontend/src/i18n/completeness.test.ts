import { describe, expect, it } from 'vitest'
import codes from '../../../backend/internal/httputil/codes.go?raw'
import {
  compareDictionaries,
  hardcodedTextProblems,
  loaderProblems,
  missingPluralForms,
  untranslatedCodes,
  type Allowed,
} from '../test/i18nChecks'
import { availableLanguages } from './core'
import { LANGUAGES, LOCALES, type Language } from './languages'
import tr from './locales/tr'

/** Every `locales/<id>/` folder, found by itself. */
const dictionaries = Object.fromEntries(
  Object.entries(import.meta.glob<object>('./locales/*/index.ts', { eager: true, import: 'default' })).map(
    ([path, dictionary]) => [path.split('/')[2], dictionary],
  ),
)
const translations = Object.keys(dictionaries).filter((id) => id !== 'tr')

const sources = Object.fromEntries(
  Object.entries(
    import.meta.glob<string>(['../**/*.{ts,tsx}', '!../**/*.{test,spec}.{ts,tsx}', '!../test/**', '!./locales/**'], {
      eager: true,
      query: '?raw',
      import: 'default',
    }),
    // Keys are relative to this folder: './x' is in i18n/, '../x' is in src/.
  ).map(([path, source]) => [path.startsWith('./') ? `i18n/${path.slice(2)}` : path.slice(3), source]),
)

/** Text that stays in the code on purpose. Each line says why. */
const ALLOWED: Allowed[] = [
  // Names, formats and units: the same in every language.
  ...['MKV', 'MP4', 'HLS', 'Mbps'].map((text) => ({ file: '*', text, reason: 'format or unit' })),
  { file: 'components/layout/Brand.tsx', text: 'Movie Archive', reason: 'product name' },
  { file: 'components/settings/OwnAppSection.tsx', text: 'Client ID', reason: "field name on the provider's site" },
  { file: 'components/settings/OwnAppSection.tsx', text: 'Client Secret', reason: "field name on the provider's site" },
  { file: 'pages/admin/ManifestsPage.tsx', text: 'https://addon.example/manifest.json', reason: 'example address' },
  { file: 'i18n/languages.ts', text: 'Türkçe', reason: "a language's own name" },
  { file: 'i18n/languages.ts', text: 'Français', reason: "a language's own name" },
  // Turkish grammar, used only while the interface is Turkish.
  ...['ü', 'yı', 'ı', "0'ı", "'ü"].map((text) => ({
    file: 'components/detail/detailCopy.ts',
    text,
    reason: 'Turkish numeral suffix',
  })),
  // Patterns matched against outside data, never shown.
  {
    file: 'components/detail/detailCopy.ts',
    text: String.raw`/^(\d+\.\s*bölüm|bölüm\s*\d+|episode\s*\d+)$/i`,
    reason: "TMDB's filler episode names",
  },
  ...['suç', 'savaş', 'vahşi batı', 'müzik', 'çocuk'].map((text) => ({
    file: 'components/home/catalogGroups.ts',
    text,
    reason: "add-ons' genre words",
  })),
  {
    file: 'components/home/catalogGroups.ts',
    text: String.raw`/(?:^| )(?:filmler|filmleri|diziler|dizileri|popüler|popular|öneri|trend|en yüksek|yeni|öne çıkan|featured|top(?= |$))/`,
    reason: "add-ons' catalogue titles",
  },
  {
    file: 'components/media/AddonShelfRow.tsx',
    text: String.raw`/en yüksek puan|en iyi|\btop\b|imdb/`,
    reason: "add-ons' catalogue titles",
  },
  ...['TR Altyazı', 'TR Dublaj / Altyazı'].map((text) => ({
    file: 'lib/sourceLang.ts',
    text,
    reason: 'language tags the sidecar writes',
  })),
  { file: 'components/media/player/tracks.ts', text: '/ı/g', reason: 'folds the dotless i for comparison' },
  { file: 'lib/recentSearches.ts', text: '/ı/g', reason: 'folds the dotless i for comparison' },
  {
    file: 'components/settings/SyncStatusCard.tsx',
    text: 'SIMKL: izleme geçmişi olan başlık',
    reason: 'sentence sent by servers that predate reason_code',
  },
]

describe('translations', () => {
  // Turkish is the reference. It needs no `one` form: a Turkish noun after a number does not change.
  it.each(translations)('%s has the Turkish keys and placeholders', (id) => {
    expect(compareDictionaries(id, tr, dictionaries[id])).toEqual([])
  })

  it.each(translations)('%s has every plural form its numbers need', (id) => {
    expect(missingPluralForms(id, LOCALES[id as Language], dictionaries[id])).toEqual([])
  })

  it('has a loader for every folder and a folder for every loader', () => {
    const loaders = availableLanguages().filter((id) => id !== 'tr')
    expect(loaderProblems(translations, loaders, LANGUAGES)).toEqual([])
  })

  it('has a message for every backend error code', () => {
    expect(untranslatedCodes(codes, tr.errors)).toEqual([])
  })

  it('has no user-visible text hardcoded in the code', () => {
    expect(Object.keys(sources)).toContain('pages/SettingsPage.tsx')
    expect(hardcodedTextProblems(sources, ALLOWED)).toEqual([])
  })
})

/** Each check against input it must reject. */
describe('the translation checks can fail', () => {
  const source = { search: { title: 'Ara {term}', results: { plural: { other: '{count} sonuç' } } } }
  const results = { plural: { one: '{count} result', other: '{count} results' } }

  it('accepts a matching translation', () => {
    expect(compareDictionaries('en', source, { search: { title: 'Find {term}', results } })).toEqual([])
    expect(missingPluralForms('en', 'en-US', { search: { results } })).toEqual([])
  })

  it('names a missing and an extra key', () => {
    expect(compareDictionaries('en', source, { search: { results, extra: 'x' } })).toEqual([
      'locales/en/search.ts: search.title is missing',
      'locales/en/search.ts: search.extra is extra (not in Turkish)',
    ])
  })

  it('names a placeholder that differs, in any plural form', () => {
    const broken = { search: { title: 'Find {word}', results: { plural: { one: '1 result', other: '{count}' } } } }
    expect(compareDictionaries('en', source, broken)).toEqual([
      'locales/en/search.ts: search.title has placeholders [{word}], Turkish has [{term}]',
      'locales/en/search.ts: search.results.one has placeholders [], Turkish has [{count}]',
    ])
  })

  it('rejects a plain string where Turkish has a plural', () => {
    expect(compareDictionaries('en', source, { search: { title: '{term}', results: '{count}' } })).toEqual([
      'locales/en/search.ts: search.results must be a plural, as in Turkish',
    ])
  })

  it('names each missing plural category', () => {
    expect(missingPluralForms('ru', 'ru-RU', { search: { results } })).toEqual([
      'locales/ru/search.ts: search.results lacks the plural form "few"',
      'locales/ru/search.ts: search.results lacks the plural form "many"',
    ])
  })

  it('reports a folder without a loader, a loader without a folder, and an unknown id', () => {
    expect(loaderProblems(['en', 'xx'], ['de', 'xx'], LANGUAGES)).toEqual([
      'locales/xx/ is not an id listed in i18n/languages.ts',
      'locales/en/ has no loader in BUILT_IN_LOADERS (i18n/core.ts)',
      'loader "de" has no locales/de/index.ts',
    ])
  })

  it('names a backend code without a message', () => {
    expect(untranslatedCodes('\tCodeA = "a"\n\tCodeB   = "b"\n', { a: 'x' })).toEqual([
      'locales/tr/errors.ts: errors.b is missing (backend/internal/httputil/codes.go)',
    ])
    expect(untranslatedCodes('package x', {})).toHaveLength(1)
  })

  it('flags text in markup, visible attributes and Turkish literals, but not keys or console output', () => {
    const fixture = [
      'const a = <p>Hello</p>',
      'const b = <img alt="Poster" className="w-4" />',
      "const c = <button aria-label={open ? 'Close' : t('nav.open')}>{busy && 'Wait'}</button>",
      "const d = 'Kaydedildi: ç'",
      "console.error('Yüklenemedi')",
      "const e = <p className={x ? 'a' : 'b'}>{t('a.b')} · 2</p>",
    ].join('\n')
    expect(hardcodedTextProblems({ 'x.tsx': fixture }, []).map((line) => line.split(' (move')[0])).toEqual([
      'src/x.tsx:1: hardcoded text "Hello"',
      'src/x.tsx:2: hardcoded text "Poster"',
      'src/x.tsx:3: hardcoded text "Close"',
      'src/x.tsx:3: hardcoded text "Wait"',
      'src/x.tsx:4: hardcoded text "Kaydedildi: ç"',
    ])
  })

  it('reports an allow-list line that matches nothing', () => {
    expect(hardcodedTextProblems({}, [{ file: '*', text: 'gone', reason: 'test' }])).toEqual([
      'allow list: "gone" (*) no longer matches; remove it',
    ])
  })
})
