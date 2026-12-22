// The short waiting page between an addon's card and the title's own page.
export default {
  // Browser tab titles for the three states.
  documentTitle: {
    notFound: 'Başlık bulunamadı',
    failed: 'Başlık açılamadı',
    searching: 'Başlık aranıyor',
  },
  notFoundTitle: "TMDB'de bulunamadı",
  notFoundHint: 'Bu kartın gösterdiği başlık TMDB kataloğunda yok. Eklenti, başlığı başka bir kaynaktan getiriyor olabilir.',
  // "Başlık" here means a film or series, not a page heading.
  failedTitle: 'Başlık açılamadı',
  noTitle: 'Eklenti bu kart için bir başlık göstermedi.',
  unreachable: 'Karta karşılık gelen başlığa şu anda ulaşılamıyor. Bağlantını kontrol edip tekrar dene.',
  openingTitle: 'Başlık açılıyor',
  matching: 'Eklentideki kart TMDB kataloğuyla eşleştiriliyor.',
  // Link back to the home page.
  back: 'Ana sayfaya dön',
} as const
