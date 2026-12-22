/** The operator's panel: overview numbers, user approval and manifest management. */
import { plural } from '../../message'

export default {
  unexpectedResponse: 'Sunucudan beklenmeyen bir yanıt geldi',
  bundleHashChanged: 'Paket özeti değişti, yüklenmedi',
  // Time units after a number. The number arrives formatted.
  units: {
    seconds: '{value} sn',
    milliseconds: '{value} ms',
  },
  // Frame around the panel: page heading, tabs and access messages.
  layout: {
    title: 'Yönetim',
    // Browser tab title when the user is not an admin.
    forbiddenDocumentTitle: 'Yetkisiz erişim',
    loading: 'Yönetim oturumu yükleniyor…',
    forbiddenTitle: 'Yönetici yetkisi gerekiyor',
    forbiddenDescription: 'Bu alana yalnızca yetkili yöneticiler erişebilir.',
    home: 'Anasayfaya dön',
    tabsLabel: 'Yönetim sekmeleri',
    tabs: {
      overview: 'Genel bakış',
      users: 'Kullanıcılar',
      manifests: 'Manifestler',
    },
  },
  overview: {
    forbiddenTitle: 'Yetkin yok',
    forbiddenDescription: 'Bu sayfayı görüntülemek için yönetici yetkisi gerekiyor. Yetkin yoksa yöneticine başvur.',
    failedTitle: 'Yönetim özeti yüklenemedi',
    failedDescription: 'Kullanıcılar ve manifestler bundan etkilenmez, sekmelerinden açabilirsin.',
    // Large figures: each label and its small detail line sit under a number shown separately;
    // {count} only selects the plural form.
    users: plural({ other: 'Kullanıcı' }),
    admins: plural({ other: '{count} yönetici' }),
    transfer: 'Veri transferi',
    allUsers: 'tüm kullanıcılar',
    downloads: plural({ other: 'İndirme' }),
    // Detail under "downloads": they are finished download sessions.
    completedSessions: plural({ other: 'tamamlanan oturum' }),
    openStreams: plural({ other: 'Açık yayın' }),
    now: 'şu anda',
    pageVisits: plural({ other: 'Sayfa ziyareti' }),
    // Detail under "page visits": views of a title's detail page.
    detailViews: plural({ other: 'detay görüntüleme' }),
  },
  users: {
    documentTitle: 'Kullanıcılar',
    // Casdoor is the sign-in service.
    title: 'Casdoor hesapları',
    loading: 'Hesaplar yükleniyor…',
    loadFailed: 'Hesaplar yüklenemedi.',
    updateFailed: 'Onay durumu güncellenemedi.',
    empty: 'Henüz hesap yok.',
    // Badges next to an account: is an administrator / is the viewer.
    admin: 'Yönetici',
    you: 'Sen',
    // Account state.
    noLink: 'Casdoor bağlantısı yok',
    approved: 'Onaylı',
    pending: 'Onay bekliyor',
    selfRevoke: 'Kendi hesabınızın onayını kaldıramazsınız',
    // Buttons.
    revoke: 'Erişimi kaldır',
    approve: 'Onayla',
  },
  // Kinds of media, as headings, badges and filter buttons.
  mediaType: {
    all: 'Tümü',
    movie: 'Film',
    series: 'Dizi',
    anime: 'Anime',
  },
  // The same kinds in lower case, listed beside a provider's name.
  category: {
    movie: 'film',
    series: 'dizi',
    anime: 'anime',
  },
  traffic: {
    title: 'Sağlayıcı trafiği',
    // Legend of the bar chart: streaming and downloading.
    watching: 'İzleme',
    downloading: 'İndirme',
    // Per provider; {bytes} is a size such as "1,5 GB".
    plays: plural({ other: '{count} oynatma ({bytes})' }),
    downloads: plural({ other: '{count} indirme ({bytes})' }),
    unused: 'Henüz kullanılmadı',
    // {time} is a relative time.
    lastUsed: 'Son kullanım {time}',
    showTop: plural({ other: 'İlk {count} sağlayıcıyı göster' }),
    showAll: plural({ other: '{count} sağlayıcının tümünü göster' }),
  },
  scores: {
    title: 'Sağlayıcı skorları',
    filterLabel: 'Medya türü filtresi',
    empty: 'Bu medya türü için skor kaydı yok.',
    // Provider state badge: in use / being tried out / dead / state not reported.
    active: 'Aktif',
    explore: 'Keşif',
    dead: 'Pasif/Ölü',
    unknown: 'Bilinmiyor',
    score: 'Skor: {score}',
    // Share of successful attempts and response time.
    hitAndLatency: 'İsabet {rate} · Gecikme {latency}',
    notTried: 'Henüz denenmedi',
    // Counts shown side by side, separated by " · ": tries, successful ones, empty answers, timeouts, errors.
    attempts: plural({ other: '{count} deneme' }),
    successes: plural({ other: '{count} isabet' }),
    empties: plural({ other: '{count} boş' }),
    timeouts: plural({ other: '{count} zaman aşımı' }),
    failures: plural({ other: '{count} hata' }),
    lastAttempt: 'Son deneme {time}',
    showTop: plural({ other: 'İlk {count} skoru göster' }),
    showAll: plural({ other: '{count} skorun tümünü göster' }),
  },
  // Warning shown when a provider bundle's content hash no longer matches the approved one.
  hashBanner: {
    title: plural({ other: '{count} sağlayıcı yüklenemedi' }),
    // {inManifests} is `inManifests`; {count} is the number of providers.
    description: plural({
      other:
        '{inManifests} toplam {count} sağlayıcının paket özeti (hash) değiştiği için yüklenemedi. Kaynağa güveniyorsan yeni özetleri onayla. Sık güncellenen manifestlerde “Otomatik güncelle” seçeneğini açabilirsin.',
    }),
    // "In N manifests", the opening of `description`.
    inManifests: plural({ other: '{count} manifestte' }),
    approving: 'Onaylanıyor ve yükleniyor...',
    // Button per manifest; {name} is the manifest, {count} the number of changed hashes.
    approve: plural({ other: '{name}: {count} özeti onayla' }),
  },
  manifests: {
    documentTitle: 'Manifestler',
    loadFailed: 'Manifestler yüklenemedi',
    loadFailedHint: 'Bağlantını kontrol edip tekrar dene.',
    actionFailed: 'İşlem tamamlanamadı. Tekrar dene.',
    // {name} is the manifest, {error} the server's explanation.
    syncFailed: '{name}: {error}',
    loadedProviders: plural({ other: '{name}: {loaded}/{count} sağlayıcı yüklendi.' }),
    approvedAndReloaded: '{name}: özetler onaylandı ve yeniden yüklendi.',
    heading: plural({ other: '{count} manifest' }),
    // {providers} is `providerCount`, {catalogs} is `catalogCount`: what the manifests offer together.
    offerSummary: '{providers} ve {catalogs} sunuyorlar.',
    providerCount: plural({ other: '{count} sağlayıcı' }),
    catalogCount: plural({ other: '{count} katalog' }),
    closeForm: 'Formu kapat',
    add: 'Manifest ekle',
    urlLabel: 'Manifest adresi',
    nameLabel: 'Etiket (isteğe bağlı)',
    submit: 'Ekle',
    submitting: 'Ekleniyor...',
    // MANIFEST_HOST_ALLOWLIST is a server setting name.
    urlHint:
      'Bir Stremio manifest adresi. Yalnızca https kabul edilir; http için host’un MANIFEST_HOST_ALLOWLIST listesinde olması gerekir.',
    refreshing: 'Manifest listesi yenileniyor',
    empty: 'Henüz manifest eklenmemiş. Yukarıdaki forma bir Stremio manifest adresi yaz.',
    listLabel: 'Yapılandırılmış manifestler',
    deleteTitle: 'Manifest silinsin mi?',
    // {name} is the manifest's name.
    deleteDescription: '{name} kalıcı olarak silinecek. Bağlı sağlayıcı ve katalog kayıtları da kaldırılır.',
    deleteConfirm: 'Kalıcı olarak sil',
  },
  // One manifest in the list and its unfolded details.
  manifest: {
    // What it offers besides counted providers and catalogs: streams, subtitles.
    offersStreams: 'yayın',
    offersSubtitles: 'altyazı',
    offersNothing: 'Özellik bildirmiyor',
    // {time} is a relative time.
    checked: '{time} kontrol edildi',
    notChecked: 'henüz kontrol edilmedi',
    // Tooltip form of the same.
    notCheckedTitle: 'Henüz kontrol edilmedi',
    consecutiveFailures: plural({ other: '{count} ardışık hata' }),
    refused: plural({ other: '{count} sağlayıcı yüklenemedi' }),
    enabledSwitch: '{name} etkin',
    address: 'Adres',
    copyAddress: 'Adresi kopyala',
    addressCopied: 'Adres kopyalandı',
    // Terms above a date.
    lastCheck: 'Son kontrol',
    lastSuccessfulCheck: 'Son başarılı kontrol',
    nextCheck: 'Sonraki kontrol',
    // Value when there is no date yet.
    never: 'henüz yok',
    autoUpdate: 'Otomatik güncelle',
    autoUpdateDescription:
      'Yeni paket özetlerini sormadan onaylar. Yalnızca kaynağına güvendiğin, sık güncellenen manifestler için.',
    autoUpdateSwitch: '{name} otomatik güncelle',
    approvingHashes: 'Özetler onaylanıyor ve yükleniyor...',
    approveHashes: 'Özetleri onayla ve yükle',
    syncNow: 'Şimdi senkronize et',
    delete: 'Sil',
  },
  // A manifest's homepage catalogs.
  catalogs: {
    sectionLabel: '{name} katalog listesi',
    title: 'Kataloglar',
    showOnHome: 'Anasayfada göster',
    homeSwitch: '{name} anasayfa katalogları',
    // Accessible names of the catalog lists, one per media kind.
    movieList: '{name} film katalogları',
    seriesList: '{name} dizi katalogları',
    animeList: '{name} anime katalogları',
    // Any other kind; {type} is its identifier as the addon sends it.
    otherList: '{name} {type} katalogları',
  },
  // A manifest's content providers.
  providers: {
    sectionLabel: '{name} sağlayıcı listesi',
    title: 'Sağlayıcılar',
    listLabel: '{name} sağlayıcıları',
    searchLabel: '{name} sağlayıcılarında ara',
    searchPlaceholder: 'Sağlayıcı ara',
    noMatch: 'Bu aramaya uyan sağlayıcı yok.',
    // Filter buttons with the number of providers: with errors / switched off.
    filterError: plural({ other: 'Hatalı ({count})' }),
    filterOff: plural({ other: 'Kapalı ({count})' }),
    showLess: 'Daha az göster',
    showRest: plural({ other: 'Kalan {count} sağlayıcıyı göster' }),
    // Total plays and downloads of a provider.
    uses: plural({ other: '{count} kullanım' }),
    // Tooltip: two sentences shown together; {bytes} is a size, {count} plays or downloads.
    watchDetail: plural({ other: 'İzleme: {bytes}, {count} oynatma.' }),
    downloadDetail: plural({ other: 'İndirme: {bytes}, {count} adet.' }),
    enabledSwitch: '{name} sağlayıcısı etkin',
    // Accessible names of the content-hash button: show all of it / the short form.
    showFullDigest: '{name} özetinin tamamını göster',
    showShortDigest: '{name} özetinin kısasını göster',
    noDigest: 'henüz özet yok',
  },
} as const
