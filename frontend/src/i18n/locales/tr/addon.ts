// The short waiting page between an addon's card and the title's own page.
export default {
  // Browser tab titles for the three states.
  documentTitle: {
    notFound: 'Yapım bulunamadı',
    failed: 'Yapım açılamadı',
    searching: 'Yapım aranıyor',
  },
  notFoundTitle: 'TMDB’de bulunamadı',
  notFoundHint: 'Bu karttaki yapım TMDB kataloğunda yer almıyor. Eklenti, yapımı başka bir kaynaktan getiriyor olabilir.',
  // "Yapım" here means a film or series, not a page heading.
  failedTitle: 'Yapım açılamadı',
  noTitle: 'Eklenti bu kart için geçerli bir yapım bilgisi döndürmedi.',
  unreachable: 'Bu yapıma şu anda ulaşılamıyor. Bağlantını kontrol edip tekrar dene.',
  openingTitle: 'Yapım açılıyor',
  matching: 'Eklentideki kart TMDB kataloğuyla eşleştiriliyor.',
  // Link back to the home page.
  back: 'Ana sayfaya dön',
} as const
