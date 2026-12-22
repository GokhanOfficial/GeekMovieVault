export default {
  archive: 'Arşivde ara',
  inputLabel: 'Film, dizi ya da anime adı',
  results: 'Sonuçlar',
  recent: 'Son aramalar',
  clearRecent: 'Son aramaları temizle',
  rating: 'puan',
  searching: 'Aranıyor',
  failed: 'Arama yapılamadı. Sonuç sayfasında yeniden dene',
  nothing: '“{term}” için bir şey çıkmadı. Sonuç sayfasında filtrelerle dene',
  showAll: '“{term}” için tüm sonuçları göster',
  // Browser tab title of a search.
  documentTitle: '{term} araması',
  // Main search field: screen-reader label and placeholder.
  fieldLabel: 'Film, dizi ve anime ara',
  placeholder: 'Ne izlemek istersin?',
  clearInput: 'Aramayı temizle',
  typeFilter: 'Türe göre filtrele',
  // Content type tabs; `all` means every type.
  tabs: { all: 'Hepsi', movie: 'Filmler', serie: 'Diziler', anime: 'Animeler' },
  failedTitle: 'Arama yarıda kaldı',
  failedHint: 'Arama yapılamadı. Bağlantını kontrol edip tekrar dene.',
  // No results for a typed term, by the type searched.
  noResults: {
    all: '“{term}” için sonuç bulunamadı.',
    movie: '“{term}” için filmlerde sonuç bulunamadı.',
    serie: '“{term}” için dizilerde sonuç bulunamadı.',
    anime: '“{term}” için animelerde sonuç bulunamadı.',
  },
  // No results when only a type tab is chosen and nothing is typed.
  noResultsForType: {
    movie: '“Filmler” için sonuç bulunamadı.',
    serie: '“Diziler” için sonuç bulunamadı.',
    anime: '“Animeler” için sonuç bulunamadı.',
  },
  noResultsHint: 'Yazımı kontrol et ya da orijinal adıyla dene. Daha kısa bir arama çoğu zaman işe yarar.',
  // Button: repeat the search across every type.
  searchAll: 'Hepsinde ara',
  browseCatalog: 'Kataloğa göz at',
  loadingMore: 'Daha fazla sonuç yükleniyor',
  moreFailed: 'Daha fazla sonuç yüklenemedi. Yukarıdakiler hâlâ geçerli.',
  // Button after a failed "load more".
  retryMore: 'Yeniden dene',
  // Button, loads the next page.
  showMore: 'Daha fazla göster',
  intro: 'Aramak için bir şeyler yaz. Türkçe ya da orijinal adı fark etmez.',
  // Button, clears the recent-search list.
  clearList: 'Temizle',
  removeRecent: '{term} aramasını geçmişten sil',
  // Heading above genre shortcuts.
  browseByGenre: 'Türe göre göz at',
} as const
