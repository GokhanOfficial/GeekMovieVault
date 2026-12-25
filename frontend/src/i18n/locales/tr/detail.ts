import { plural } from '../../message'

/** The page of one film or series: header, episodes, player bar, lists, and short notices. */
export default {
  page: {
    // Browser tab titles and error headings.
    notFoundTitle: 'İçerik bulunamadı',
    loadFailedTitle: 'İçerik yüklenemedi',
    missing: 'Bu yapım arşivden kaldırılmış ya da hiç eklenmemiş olabilir.',
    busy: 'Kısa sürede çok fazla istek gönderildi. Birkaç dakika bekleyip tekrar dene.',
    server: 'Sunucu bu yapımın bilgilerini şu anda veremiyor. Birazdan tekrar dene.',
    network: 'Sunucuya ulaşılamadı. Bağlantını kontrol edip tekrar dene.',
    invalidTitle: 'Geçersiz içerik bağlantısı',
    invalidDescription: 'Bu adres arşivdeki bir yapımı göstermiyor. Adresi kontrol edip tekrar dene ya da aramayı kullan.',
    // Buttons. "Keşfet" is the name of the browsing page.
    back: 'Geri dön',
    goDiscover: 'Keşfet’e git',
    // Screen-reader text while the page loads.
    loading: 'İçerik yükleniyor',
  },
  // The one main play button. {time} is a clock position such as 23:10, {code} an episode code such as "S1 B5".
  action: {
    watch: 'İzle',
    rewatch: 'Yeniden izle',
    resumeAt: 'Devam et ({time})',
    resumeEpisodeAt: 'Devam et ({code}, {time})',
    resumeEpisode: 'Devam et · {code}',
    // "Watch season {season}, episode {episode}", short form. {episode} is just the number.
    watchEpisode: 'S{season} B{episode} izle',
    // Not clickable: announces the air date of the next episode.
    newEpisodeOn: 'Yeni bölüm: {date}',
    newEpisodeSoon: 'Yeni bölüm yakında',
    // "Completed · watch from the start" (a whole series).
    completedRestart: 'Tamamlandı · Baştan izle',
    completed: 'Tamamlandı',
  },
  // {time} is a duration such as "1s 12dk": time left in a half-watched title.
  remaining: '{time} kaldı',
  episode: {
    // Very short episode code; S = season, B = episode. Tight space.
    code: 'S{season} B{episode}',
    codeNamed: '{code}: {name}',
    // Long form: "season 2, episode 5", optionally followed by the episode's name.
    title: '{season}. sezon {episode}. bölüm',
    titleNamed: '{season}. sezon {episode}. bölüm: {name}',
  },
  season: {
    label: 'Sezon {season}',
    // Season 0: extras and specials.
    specials: 'Özel bölümler',
  },
  // Production status of the title.
  productionStatus: {
    released: 'Yayında',
    returning: 'Devam ediyor',
    ended: 'Tamamlandı',
    canceled: 'İptal edildi',
    inProduction: 'Yapım aşamasında',
    // Post-production (editing stage).
    postProduction: 'Kurgu aşamasında',
    planned: 'Planlandı',
    pilot: 'Pilot bölüm',
    rumored: 'Söylenti',
  },
  // Job titles in the film credits, shown before the people's names.
  credit: {
    director: 'Yönetmen',
    creator: 'Yaratıcı',
    screenplay: 'Senaryo',
    sourceMaterial: 'Özgün eser',
    producer: 'Yapımcı',
    executiveProducer: 'Yürütücü yapımcı',
    coExecutiveProducer: 'Ortak yürütücü yapımcı',
    photography: 'Görüntü yönetmeni',
    // Film editing.
    editor: 'Kurgu',
    music: 'Müzik',
    productionDesign: 'Yapım tasarımı',
    characterDesign: 'Karakter tasarımı',
    artDirection: 'Sanat yönetimi',
    costumeDesign: 'Kostüm tasarımı',
    soundDirector: 'Ses yönetmeni',
    casting: 'Oyuncu seçimi',
  },
  // Follows a character's name in brackets for a voice role: "Name (voice)".
  voice: 'ses',
  stage: {
    // Screen-reader name of the header area.
    label: 'Tanıtım',
    back: 'Geri',
    progress: 'İzleme ilerlemesi',
    about: 'Yapım hakkında',
  },
  meta: {
    // Screen-reader name of the line of facts (rating, year, length).
    facts: 'Bilgiler',
    // Screen reader only; {rating} is a score out of 10.
    rating: '{rating} puan',
    seasons: plural({ other: '{count} sezon' }),
    genres: 'Türler',
  },
  synopsis: {
    collapse: 'Özeti kısalt',
    expand: 'Özetin tamamı',
  },
  // Section headings and row controls.
  cast: 'Oyuncular',
  similar: 'Benzer yapımlar',
  rail: {
    // Arrow buttons of a horizontal row; {title} is the row's heading.
    scrollBack: '{title}: geri kaydır',
    scrollForward: '{title}: ileri kaydır',
  },
  credits: {
    // Heading of the credits block.
    heading: 'Künye',
    posterAlt: '{title} posteri',
    noPoster: 'Poster yok',
    // Release date of a film.
    released: 'Vizyon',
    // First air date of a series.
    firstAired: 'İlk yayın',
    // Label before the number of seasons and episodes.
    length: 'Uzunluk',
    seasonCount: plural({ other: '{count} sezon' }),
    episodeCount: plural({ other: '{count} bölüm' }),
    // {seasons} and {episodes} are the two counts above.
    lengthValue: '{seasons}, {episodes}',
  },
  episodes: {
    heading: 'Bölümler',
    count: plural({ other: '{count} bölüm' }),
    seasons: 'Sezonlar',
    // Screen-reader names of the season's button group and episode list.
    seasonActions: 'Sezon {season} işlemleri',
    specialsActions: 'Özel bölümler işlemleri',
    seasonList: 'Sezon {season} bölümleri',
    specialsList: 'Özel bölümler listesi',
    // Buttons: mark / unmark the whole season as watched.
    markSeason: 'Sezonu izlendi işaretle',
    unmarkSeason: 'İzlenmedi yap',
    // Screen-reader name of the buttons that pick episodes 1–50, 51–100, ...
    ranges: 'Bölüm aralığı',
    empty: 'Bu sezonun bölüm listesi henüz yok.',
  },
  // One episode in the list. {label} is its code and name, e.g. "S1 B5: Name".
  row: {
    menu: '{label} — diğer işlemler',
    menuList: '{label} işlemleri',
    // Menu item: mark every episode up to this one as watched.
    watchedThrough: 'Buraya kadar izlendi',
    // Screen-reader name of the watched checkbox.
    watchedToggle: '{label} — izlendi',
    progress: '{name} izleme ilerlemesi',
    // Screen reader only, read before the episode name.
    position: 'Sezon {season}, Bölüm {episode}:',
    playing: 'Şimdi oynatılıyor',
    watched: 'İzlendi',
    // Air date in the future: "(not aired yet)".
    upcoming: '{date} (yayınlanacak)',
    play: '{label} — izle',
  },
  // Favourite / watch later / watched / collection buttons. Tight space.
  library: {
    addFavorite: 'Favorilere ekle',
    removeFavorite: 'Favorilerden kaldır',
    favorite: 'Favori',
    watchLater: 'Sonra izle',
    // State toggle: "watched".
    watched: 'İzlendi',
    // Confirmation dialog for a whole series.
    confirmUnmarkTitle: 'İzlendi işareti kaldırılsın mı?',
    confirmMarkTitle: 'Tüm bölümler izlendi olsun mu?',
    confirmUnmarkText: 'Bu dizideki tüm bölümlerin izlendi işareti kaldırılacak.',
    confirmMarkText: 'Yayınlanmış tüm bölümler izlendi olarak işaretlenecek. Sonra bölüm bölüm geri alabilirsin.',
    unmarkAll: 'İzlenmedi yap',
    markAll: 'Tümünü işaretle',
  },
  collections: {
    button: 'Koleksiyon',
    // {total}: how many collections contain this title.
    buttonCount: 'Koleksiyon ({total})',
    mine: 'Koleksiyonlarım',
    empty: 'Henüz koleksiyonun yok. Bir ad ver, bu yapım ilk parçası olsun.',
    placeholder: 'Yeni koleksiyon',
    nameLabel: 'Yeni koleksiyon adı',
    create: 'Koleksiyon oluştur',
  },
  // Bar under the video player.
  theatre: {
    label: 'Video oynatıcı',
    previous: 'Önceki bölüm',
    next: 'Sonraki bölüm',
    backToDetails: 'Detaylara dön',
    changeSource: 'Kaynağı değiştir',
    // {total}: number of available sources.
    changeSourceCount: 'Kaynağı değiştir ({total})',
    downloadMkv: 'İndir (MKV)',
    downloadMp4: 'İndir (MP4)',
    mkvHint: 'Tüm ses ve altyazılar korunur',
    linkHint: 'VLC/mpv gibi harici oynatıcılarda açmak için bağlantı (hesap erişimi içerir; sayfa bağlantısı değildir)',
    linkLabel: 'Oynatıcı bağlantısı: {title}, harici oynatıcıda açar; sayfa bağlantısı değildir',
    // Copy button; the short one is for narrow screens.
    link: 'Oynatıcı bağlantısı',
    linkShort: 'Bağlantı',
  },
  // Line under a film's play button while video sources are searched.
  sourcesHint: {
    signIn: 'Kaynaklar için giriş yap.',
    ready: plural({ other: '{count} kaynak hazır' }),
    searching: 'Kaynaklar aranıyor',
    // {answered}/{total}: providers that have replied.
    searchingProgress: 'Kaynaklar aranıyor ({answered}/{total})',
    found: plural({ other: '{count} kaynak bulundu, arama sürüyor' }),
    foundProgress: plural({ other: '{count} kaynak bulundu, arama sürüyor ({answered}/{total})' }),
  },
  // Short pop-up notices after an action.
  notice: {
    favoriteAdded: 'Favorilere eklendi.',
    favoriteRemoved: 'Favorilerden çıkarıldı.',
    favoriteFailed: 'Favori güncellenemedi. Tekrar dene.',
    watchLaterAdded: 'Daha sonra izle listesine eklendi.',
    watchLaterRemoved: 'Daha sonra izle listesinden çıkarıldı.',
    listFailed: 'Liste güncellenemedi. Tekrar dene.',
    watchedFailed: 'İzlendi durumu güncellenemedi. Tekrar dene.',
    episodeNotFound: 'Bölüm bulunamadı ya da henüz yayınlanmadı.',
    nothingAired: 'Bu kapsamda yayınlanmış bölüm yok.',
    // A film or a whole series.
    marked: 'İzlendi olarak işaretlendi.',
    unmarked: 'İzlendi işareti kaldırıldı.',
    episodeMarked: 'Bölüm izlendi olarak işaretlendi.',
    episodeUnmarked: 'Bölümün izlendi işareti kaldırıldı.',
    // {code} is an episode code; it and all earlier episodes.
    throughMarked: '{code} dahil önceki bölümler izlendi olarak işaretlendi.',
    throughUnmarked: '{code} dahil önceki bölümlerin izlendi işareti kaldırıldı.',
    specialsMarked: 'Özel bölümler izlendi olarak işaretlendi.',
    specialsUnmarked: 'Özel bölümlerin izlendi işareti kaldırıldı.',
    seasonMarked: 'Sezon {season} izlendi olarak işaretlendi.',
    seasonUnmarked: 'Sezon {season} için izlendi işareti kaldırıldı.',
    // {name}: a collection the user named.
    collectionAdded: '{name} koleksiyonuna eklendi.',
    collectionRemoved: '{name} koleksiyonundan çıkarıldı.',
    collectionCreated: '{name} koleksiyonu oluşturuldu ve içine eklendi.',
    collectionUpdateFailed: 'Koleksiyon güncellenemedi.',
    collectionCreateFailed: 'Koleksiyon oluşturulamadı.',
    linkCopied: 'Oynatıcı bağlantısı kopyalandı.',
    linkCopyFailed: 'Oynatıcı bağlantısı kopyalanamadı. Tarayıcının pano iznini kontrol edip tekrar dene.',
    // Loading the chosen episode from the source used last.
    sameSource: '{code} aynı kaynaktan açılıyor…',
    refreshingSource: 'Kaynak yenileniyor…',
  },
} as const
