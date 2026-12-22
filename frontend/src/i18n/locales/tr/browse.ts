import { plural } from '../../message'

export default {
  allTypes: 'tüm türler',
  typeSubstituted: 'Sunucu “{requested}” yerine “{applied}” türünü uyguladı.',
  limitChanged: 'Sunucu sayfa boyutunu {requested} yerine {applied} olarak uyguladı.',
  results: plural({ other: '{count} sonuç' }),
  resultsOver: plural({ other: '{count}+ sonuç' }),
  resultsLoaded: plural({ other: '{count} sonuç yüklendi' }),
  // Content type tabs.
  tabs: { movie: 'Filmler', serie: 'Diziler', anime: 'Animeler' },
  typeFilter: 'Türe göre filtrele',
  // Filter buttons ("Tür" = genre) and their screen-reader names when a value is set.
  genre: 'Tür',
  genreSelected: plural({ other: 'Tür, {count} seçili' }),
  score: 'Puan',
  scoreAtLeast: 'Puan, en az {value}',
  year: 'Yıl',
  yearTrigger: {
    only: 'Yıl, {year}',
    range: 'Yıl, {min}–{max}',
    after: 'Yıl, {min} ve sonrası',
    before: 'Yıl, {max} ve öncesi',
  },
  // Panel headings.
  genresTitle: 'Türler',
  minScore: 'Minimum puan',
  yearRange: 'Yıl aralığı',
  sortTitle: 'Sıralama',
  // Sort options; `year` is the same order as `newest`.
  sort: { newest: 'En yeni', rating: 'En yüksek puan', year: 'En yeni', title: 'A’dan Z’ye' },
  // Screen-reader name of the sort button, by chosen order.
  sortTrigger: {
    newest: 'Sıralama: En yeni',
    rating: 'Sıralama: En yüksek puan',
    year: 'Sıralama: En yeni',
    title: 'Sıralama: A’dan Z’ye',
  },
  // Button closing a filter sheet on phones.
  done: 'Sonuçları gör',
  genreListFailed: 'Tür listesi yüklenemedi. Diğer filtreleri kullanabilirsin.',
  genreListLoading: 'Tür listesi yükleniyor',
  // Screen-reader name of a genre toggle.
  genreToggle: '{genre} türünü aç/kapat',
  genresSelected: plural({ other: '{count} tür seçili' }),
  genreHint: 'Birden fazla tür seçersen hepsini taşıyanlar listelenir.',
  // Button, clears the chosen genres.
  clear: 'Temizle',
  // Score slider: the chosen minimum, e.g. "7.5 ve üzeri" ("7.5 and up"). {value} is drawn large.
  andAbove: '{value} ve üzeri',
  // Shown large when no minimum score is set ("all").
  anyScore: 'Hepsi',
  noScoreFilter: 'Puan filtresi yok',
  yearOutOfRange: '{lower} ile {upper} arasında olmalı',
  oldestYear: 'En eski yıl',
  newestYear: 'En yeni yıl',
  // Placeholders of the two year fields: no lower limit / no upper limit. Tight space.
  firstFilm: 'İlk film',
  today: 'Bugün',
  byDecade: 'On yıla göre',
  // Decade shortcut buttons, by first year.
  decade: { d2020: '2020’ler', d2010: '2010’lar', d2000: '2000’ler', d1990: '90’lar', d1980: '80’ler', d1970: '70’ler' },
  // Sentence under the year fields.
  yearEcho: {
    only: 'Yalnızca {year}',
    range: '{min} ve {max} arası',
    after: '{min} ve sonrası, günümüze kadar',
    before: '{max} ve öncesi',
  },
  // Removable filter chips. Tight space.
  yearChip: { range: '{min}–{max}', after: '{min} ve sonrası', before: '{max} ve öncesi' },
  scoreChip: '{value} ve üzeri puan',
  // Screen-reader names of the chips' remove action.
  removeGenre: '{genre} filtresini kaldır',
  removeScore: '{value} ve üzeri puan filtresini kaldır',
  removeYears: {
    only: '{year} filtresini kaldır',
    range: '{min}–{max} filtresini kaldır',
    after: '{min} ve sonrası filtresini kaldır',
    before: '{max} ve öncesi filtresini kaldır',
  },
  reset: 'Filtreleri sıfırla',
  loadFailedTitle: 'Perde açılmadı',
  loadFailed: 'Sonuçlar yüklenemedi. Bağlantını kontrol edip tekrar dene.',
  emptyWithGenres: 'Seçtiğin filtrelere uyan içerik bulunamadı.',
  empty: 'Bu filtrelere uyan içerik bulunamadı.',
  emptyHint: 'Bir filtreyi kaldırmak ya da yıl aralığını genişletmek genelde işe yarar.',
  removeAll: 'Tüm filtreleri kaldır',
  loadingMore: 'Daha fazla sonuç yükleniyor',
  moreFailed: 'Daha fazla sonuç yüklenemedi. Yukarıdakiler hâlâ geçerli.',
  // Button after a failed "load more".
  retryMore: 'Tekrar dene',
  // Button, loads the next page.
  showMore: 'Daha fazla göster',
} as const
