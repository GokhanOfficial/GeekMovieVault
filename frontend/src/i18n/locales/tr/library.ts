import { plural } from '../../message'

/** The user's library page: continue watching, saved lists and collections. */
export default {
  // Page heading and browser tab title.
  title: 'Kütüphane',
  // Tab names. Tight space.
  tabs: {
    continue: 'Devam et',
    watchlist: 'Daha sonra izle',
    watched: 'İzlenenler',
    collections: 'Koleksiyonlar',
    favorites: 'Favoriler',
  },
  // Names of the two built-in lists when shown as a heading.
  defaultList: {
    watchlist: 'Daha sonra izle',
    watched: 'İzlenenler',
  },
  // Where a list lives: "local" = made here, not synced from a service.
  localSource: 'Yerel',
  tabsLabel: 'Kütüphane bölümleri',
  // Link to the sync settings; the short one is for phones.
  syncLink: 'Trakt, SIMKL ve MDBList eşitlemesi',
  syncLinkShort: 'Liste eşitlemesi',
  errors: {
    heading: 'Kütüphane açılamadı',
    load: 'İçerikler yüklenemedi. Bağlantını kontrol edip tekrar dene.',
    collectionLoad: 'Koleksiyon içeriği yüklenemedi.',
    collectionDelete: 'Koleksiyon silinemedi.',
    collectionCreate: 'Koleksiyon oluşturulamadı.',
    removeContinue: 'İçerik devam et listesinden çıkarılamadı.',
    removeItem: 'İçerik listeden çıkarılamadı.',
  },
  // Empty states: heading, explanation, and button.
  empty: {
    continueTitle: 'Yarım kalan bir şey yok',
    continueText: 'İzlemeye başladığın film ya da bölüm, kaldığın yerden sürdürebilmen için burada durur.',
    continueAction: 'İzleyecek bir şey bul',
    watchlistTitle: 'Daha sonra izle listen boş',
    watchlistText: 'Gözüne takılan bir şeyi sayfasından buraya ekleyebilir ya da Trakt, SIMKL ve MDBList’teki listelerini içe aktarabilirsin.',
    watchlistAction: 'Listeni doldur',
    importAction: 'Liste içe aktar',
    watchedTitle: 'Henüz izlediğin bir şey yok',
    watchedText: 'Bitirdiğin yapımlar kendiliğinden buraya düşer. Daha önce izlediklerini de sayfalarından işaretleyebilirsin.',
    watchedAction: 'Bu akşam ne izlesem',
    collectionsTitle: 'İlk koleksiyonunu kur',
    collectionsText: 'Bir akşamın, bir yönetmenin ya da bir ruh halinin filmlerini bir araya getir. Trakt ve MDBList listelerin de eşitlendiğinde burada görünür.',
  },
  // Screen-reader labels of remove buttons; {title} is a film or series.
  remove: {
    watchlist: '{title} — daha sonra izle listesinden çıkar',
    watched: '{title} — izlenenlerden çıkar',
    collection: '{title} — {name} koleksiyonundan çıkar',
  },
  collection: {
    new: 'Yeni koleksiyon',
    all: 'Tüm koleksiyonlar',
    delete: 'Koleksiyonu sil',
    // {name}: the collection's name.
    deleteNamed: '{name} koleksiyonunu sil',
    deleteTitle: 'Koleksiyon silinsin mi?',
    deleteText: '{name} koleksiyonu silinecek. İçindeki yapımlar arşivde kalır; bu işlem geri alınamaz.',
    // Button label while deleting.
    deleting: 'Siliniyor',
    // Number of titles in a list.
    itemCount: plural({ other: '{count} içerik' }),
    tileLabel: plural({ other: '{name}, {count} içerik' }),
    // A collection tile with nothing in it.
    emptyTile: 'Henüz boş',
    openFailed: 'Koleksiyon açılamadı',
    emptyTitle: 'Bu koleksiyon henüz boş',
    emptyText: 'Bir filmin, dizinin ya da animenin sayfasından bu koleksiyona ekleyebilirsin.',
    emptyAction: 'Eklenecek bir şey bul',
    nameLabel: 'Yeni koleksiyon adı',
    // Example collection name in the input ("science fiction classics").
    namePlaceholder: 'Bilim kurgu klasikleri',
    // Dialog button and its busy label.
    create: 'Oluştur',
    creating: 'Oluşturuluyor',
  },
} as const
