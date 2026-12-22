import { plural } from '../../message'

export default {
  allTypes: 'tüm türler',
  typeSubstituted: 'Sunucu "{requested}" yerine "{applied}" türünü uyguladı.',
  limitChanged: 'Sunucu sayfa boyutunu {requested} yerine {applied} olarak uyguladı.',
  results: plural({ other: '{count} sonuç' }),
  resultsOver: plural({ other: '{count}+ sonuç' }),
  resultsLoaded: plural({ other: '{count} sonuç yüklendi' }),
} as const
