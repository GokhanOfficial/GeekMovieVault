import { plural } from '../../message'

export default {
  // Shelf headings on the home page, keyed by the shelf's stable id.
  shelf: {
    top_rated: 'En yüksek puanlılar',
    new_releases: 'Yeni eklenenler',
    new_episodes: 'Yeni bölümler',
    anime: 'Animeler',
    korean: 'Kore dizileri',
  },
  // Shelf headings used when the server sends no shelf list.
  legacyShelf: {
    new_releases: 'Son filmler',
    new_series: 'Son diziler',
    anime: 'Son animeler',
    new_episodes: 'Yeni bölümler',
    crime_movies: 'Suç filmleri',
    mystery_movies: 'Gizem filmleri',
    action_movies: 'Aksiyon filmleri',
    korean_series: 'Kore dizileri',
    animation_movies: 'Animasyon filmleri',
  },
  // Screen-reader names of a shelf's scroll arrows; {title} is the shelf heading.
  rail: {
    previous: '{title}, önceki öğeler',
    next: '{title}, sonraki öğeler',
  },
  // Short episode tag on a card: season number and episode number. Tight space.
  episodeLabel: 'S{season} B{episode}',
  // Caption of an episode that has no name of its own.
  episodeName: 'Bölüm {episode}',
  // Screen-reader text for a title's score, e.g. 8.4.
  ratingLabel: '{rating} puan',
  // The big banner at the top of the home page: names of its region and of its thumbnail list.
  hero: { region: 'Öne çıkan', picks: 'Öne çıkan yapımlar' },
  // Button on the banner that opens the title's page, by kind of title.
  goTo: { movie: 'Filme git', serie: 'Diziye git', anime: 'Animeye git' },
  loadFailed: 'Ana sayfa yüklenemedi',
  checkConnection: 'Bağlantını kontrol edip tekrar dene.',
  // Empty home page: heading and two possible explanations.
  empty: {
    title: 'Perde henüz boş',
    degraded: 'İçerik kaynağına şu anda ulaşılamıyor. Katalog yenilendiğinde burada görünecek.',
    none: 'Şu anda gösterilecek bir yapım yok. Keşfet sayfasından arşive göz atabilirsin.',
  },
  // Note under the shelves when some sources failed.
  partial: 'Bazı içerik kaynakları yanıt vermedi; liste kısmen eksik olabilir.',
  // Addon catalogues: collections of titles that installed addons offer.
  catalogs: {
    title: 'Kataloglar',
    all: 'Tüm kataloglar',
    // Search field placeholder inside the catalogue picker ("Tür" = genre).
    search: 'Tür ya da tema ara',
    // Button, closes the picker.
    close: 'Kapat',
    found: plural({ other: '{count} katalog bulundu' }),
    noMatch: '“{query}” adında bir katalog yok.',
  },
  // One opened catalogue.
  catalog: {
    back: 'Öne çıkanlara dön',
    moreFailed: 'Kataloğun devamı yüklenemedi.',
    // Button, loads the next page. Short.
    more: 'Daha fazla',
    loadFailed: 'Katalog yüklenemedi',
    loadFailedHint: 'Bağlantını kontrol edip tekrar dene. Eklenti o anda yanıt vermiyor da olabilir.',
    emptyTitle: 'Bu katalog şu anda boş',
    emptyHint: 'Eklenti bu katalog için hiç yapım göndermedi. Başka bir katalog seçebilirsin.',
  },
  catalogGroup: { lists: 'Listeler', genres: 'Türler', themes: 'Temalar' },
} as const
