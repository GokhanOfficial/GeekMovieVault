/** Connected services (Trakt, SIMKL, MDBList) on the settings page: setup, sync status and notices. */
import { plural } from '../../message'

export default {
  // Per service: what connecting does, and the labels that name the service.
  trakt: {
    tagline: 'İzleme ilerlemen, izlediklerin, listelerin ve koleksiyonların iki yönlü eşitlenir.',
    consoleLabel: 'Trakt uygulamalarını aç',
    oauthButton: 'Trakt ile bağlan',
    deviceButton: 'Cihaz kodu ile bağlan',
    deviceCodeHeading: 'Trakt cihaz kodu',
  },
  simkl: {
    tagline: 'Film, dizi ve anime geçmişin ile izleyeceklerin eşitlenir.',
    consoleLabel: 'SIMKL geliştirici sayfasını aç',
    oauthButton: 'SIMKL ile bağlan',
    deviceButton: 'Cihaz kodu ile bağlan',
    deviceCodeHeading: 'SIMKL cihaz kodu',
  },
  mdblist: {
    tagline: 'İzleme listen ve özel listelerin Kütüphane’deki koleksiyonlara aktarılır.',
    consoleLabel: 'MDBList tercihlerini aç',
  },
  row: {
    // Status sentences under a service name. {account} is the user's "@name", shown in bold.
    connectedAs: '{account} hesabına bağlı',
    connectedAsPaused: '{account} hesabına bağlı, eşitleme duraklatıldı',
    // Connected, but the service gave no account name.
    connected: 'Bağlı',
    connectedPaused: 'Bağlı, eşitleme duraklatıldı',
    configured: 'Anahtarların kayıtlı, hesabın henüz bağlı değil',
    notConnected: 'Bağlı değil',
    // {time} is a relative time such as "5 minutes ago".
    lastSync: 'Son eşitleme: {time}.',
    lastSyncNever: 'Son eşitleme: henüz yapılmadı.',
    // {time} is a relative time in the future: when the login token is renewed next.
    nextRefresh: 'Oturum otomatik yenileniyor, sonraki yenileme {time}.',
    manualToken: 'Elle girilmiş bir token kullanılıyor. Otomatik yenilenmesi için {service} ile yeniden bağlan.',
    // {error} is the message of the last failure.
    lastError: 'Son hata: {error}',
    syncNow: 'Şimdi eşitle',
    // Shown next to the sync button while a new manual sync is not yet allowed; {count} is seconds.
    cooldown: plural({ other: '{count} sn sonra tekrar deneyebilirsin' }),
    // Button opening the connection panel: already connected / keys saved but not connected / nothing yet.
    settings: 'Bağlantı ayarları',
    finish: 'Bağlantıyı tamamla',
    connect: 'Bağla',
    remove: 'Bağlantıyı kaldır',
    noApp: 'Bağlanmak için kendi uygulamanı ekle ya da yöneticiden ortak uygulamayı yapılandırmasını iste.',
    // Confirmation dialog of the remove button.
    removeTitle: '{service} bağlantısı kaldırılsın mı?',
    removeKeyDescription:
      'Kayıtlı anahtarın silinir ve eşitleme durur. Yeniden bağlanmak için anahtarı tekrar girmen gerekir.',
    removeAccountDescription:
      'Bağlantın ve eşitleme durumun kaldırılır, eşitleme durur. Kendi uygulamanın anahtarları varsa saklanır.',
    // Text next to the on/off switch, and the switch's accessible name.
    enabled: 'Etkin',
    enabledSwitch: '{service} etkin',
  },
  setup: {
    // MDBList: two numbered steps.
    mdblistKeyStep: 'API anahtarını al',
    mdblistKeyHint: 'MDBList hesabındaki API anahtarın yeterli, OAuth veya callback adresi gerekmez.',
    mdblistSaveStep: 'Anahtarı kaydet',
    mdblistKeyLabel: 'MDBList API anahtarı',
    // Placeholder of a secret field that already has a stored value; {value} is the masked value.
    savedValue: 'Kayıtlı: {value}',
    // Placeholder of a secret field with a stored value that cannot be shown.
    saved: 'Kayıtlı',
    save: 'Kaydet',
    // Trakt and SIMKL.
    accountStep: 'Hesabını bağla',
    accountHint: '{service} sayfasında izin verdikten sonra buraya geri dönersin.',
    // Folded section with the two other ways to connect.
    otherWays: 'Başka bir yolla bağlan',
    deviceHint: 'Geri dönüş adresi gerekmeden bağlanır. Bir kod alır, {service} sitesinde onaylarsın.',
    deviceConfirm: 'Sayfada kodu onayla, sonra bağlantıyı doğrula.',
    deviceVerify: 'Bağlantıyı doğrula',
    // Heading: connecting with an access token the user already has.
    tokenHeading: 'Access token ile bağlan',
    tokenLabel: '{service} access token',
    tokenHint: 'Elle girilen token otomatik yenilenmez.',
    tokenSave: 'Token’ı kaydet',
  },
  ownApp: {
    // Button unfolding the section where the user registers their own OAuth app.
    toggle: 'Kendi uygulamanı kullan',
    // Small badge: this service uses the user's own app.
    badge: 'Kendi uygulaman',
    intro:
      'Ortak uygulama yerine kendi {service} uygulamanla bağlanabilirsin. Uygulamayı {service} sitesinde sen oluşturursun; anahtarların yalnızca hesabına kaydedilir.',
    // First numbered step; the address to paste is shown below it.
    createStep: '{service} sitesinde yeni bir uygulama oluştur ve Redirect URI alanına bu adresi birebir yapıştır:',
    copyLabel: '{service} Callback URI’sini kopyala',
    copy: 'Kopyala',
    copied: 'Kopyalandı',
    traktNoSecret: 'Trakt yeni uygulamalarda Client Secret vermeyebilir; Client ID yeterlidir.',
    traktMembers: 'Geliştirme modundaki uygulamanda kendi kullanıcı adını Members listesine ekle, yoksa giriş yapamazsın.',
    simklBoth: 'SIMKL için Client ID ve Client Secret birlikte gerekli.',
    keysStep: 'Uygulamanın anahtarlarını gir ve kaydet.',
    // Under the Client Secret field.
    optional: 'İsteğe bağlı',
    save: 'Kaydet',
    // Button: go back to the app the server operator configured, shared by all users.
    revert: 'Ortak uygulamaya dön',
    // Last step. “Bağla” is the text of the connect button (row.connect).
    signInStep: 'Kaydettikten sonra yukarıdaki “Bağla” ile kendi uygulamanla giriş yap.',
    // Confirmation dialogs.
    revertTitle: 'Ortak uygulamaya dönülsün mü?',
    changeTitle: 'Uygulama değiştirilsin mi?',
    revertDescription: 'Ortak uygulamaya dönünce mevcut bağlantı kesilir ve yeniden giriş yapman gerekir.',
    changeDescription: 'Uygulama bilgileri değişirse mevcut bağlantı kesilir ve yeniden giriş yapman gerekir.',
    revertConfirm: 'Evet, dön',
    changeConfirm: 'Değiştir',
    // Form validation.
    enterChange: 'Değiştirmek istediğin Client ID ya da Client Secret bilgisini gir.',
    simklSecretWithId: 'Client ID değişince SIMKL için Client Secret de gerekli.',
    idRequired: 'Client ID gerekli.',
    simklSecretRequired: 'SIMKL için Client Secret de gerekli.',
  },
  sync: {
    // Accessible names of the status card and its lists.
    cardLabel: 'Eşitleme durumu',
    warningsLabel: 'Eşitleme uyarıları',
    quotaLabel: 'Kota',
    running: 'Eşitleniyor…',
    // {time} is a relative time. "Check" is a quick look for changes, "full sync" transfers everything.
    lastChecked: 'Son kontrol: {time}',
    lastCheckedNever: 'Son kontrol: henüz yapılmadı',
    lastFullSync: 'Son tam eşitleme: {time}',
    lastFullSyncNever: 'Son tam eşitleme: henüz yapılmadı',
    // {result} is a list of the result clauses below, separated by " · ".
    lastResult: 'Son sonuç: {result}',
    // Result clauses. {count} episodes / movies were imported from the service.
    importedEpisodes: plural({ other: '{count} bölüm içe aktarıldı' }),
    importedMovies: plural({ other: '{count} film içe aktarıldı' }),
    // Both kinds at once: {episodes} is `episodeCount`, {movies} is `movieCount`.
    importedBoth: '{episodes}, {movies} içe aktarıldı',
    episodeCount: plural({ other: '{count} bölüm' }),
    movieCount: plural({ other: '{count} film' }),
    // Titles added to / removed from the watchlist.
    watchlistAdded: plural({ other: 'izleme listesi: {count} eklendi' }),
    watchlistRemoved: plural({ other: 'izleme listesi: {count} çıkarıldı' }),
    // Both at once: {added} is `addedCount`, {removed} is `removedCount`.
    watchlistBoth: 'izleme listesi: {added}, {removed}',
    addedCount: plural({ other: '{count} eklendi' }),
    removedCount: plural({ other: '{count} çıkarıldı' }),
    // Items sent to the service / that could not be matched with a title.
    pushed: plural({ other: '{count} gönderildi' }),
    unmatched: plural({ other: '{count} eşleştirilemedi' }),
    // Changes waiting in the queue to be sent, and ones that failed.
    pending: plural({ other: 'Bekleyen {count} işlem' }),
    dead: plural({ other: '{count} işlem gönderilemedi' }),
    retry: 'Tekrar dene',
  },
  // API usage limits of a service. Parts are shown side by side, separated by " · ".
  quota: {
    // Requests left today, out of the daily limit. The numbers arrive formatted.
    todayOfLimit: 'Bugün kalan: {remaining} / {limit}',
    today: plural({ other: 'Bugün kalan: {count}' }),
    dailyLimit: plural({ other: 'Günlük limit: {count}' }),
    // The same without "today", for a service whose window is not a day.
    requestsOfLimit: 'Kalan istek: {remaining} / {limit}',
    requests: plural({ other: 'Kalan istek: {count}' }),
    requestLimit: plural({ other: 'İstek limiti: {count}' }),
    // Subscription tier of a free account.
    tierFree: 'Ücretsiz',
    // When the quota resets; {time} is a clock time, possibly with a date (`resetDayTime`).
    reset: 'sıfırlanma {time}',
    resetDayTime: '{day} {time}',
    // Whether the Trakt account has a paid VIP subscription.
    vipYes: 'VIP: Evet',
    vipNo: 'VIP: Hayır',
    watchlist: 'İzleme listesi {used} / {max}',
    watchlistNearLimit: 'İzleme listesi {used} / {max} · limite yaklaşıyor',
  },
  // Items of the service that could not be matched with a title here.
  unmatchedList: {
    // Button unfolding the list.
    toggle: plural({ other: 'Eşleştirilemeyen {count} öğe' }),
    loadFailed: 'Liste yüklenemedi.',
    empty: 'Eşleştirilemeyen öğe kalmadı.',
    // Accessible name of the list.
    label: 'Eşleştirilemeyen öğeler',
    // 'İzlenecek' is SIMKL's "plan to watch" list.
    simklNote:
      'Not: SIMKL’deki “İzlenecek” kaydı bir sonraki tam eşitlemede listene geri eklenebilir; kalıcı olarak kaldırmak için SIMKL’de listeden çıkar.',
  },
  // Messages shown on a service after an action.
  notice: {
    syncDone: 'Eşitleme tamamlandı.',
    syncStillRunning: 'Eşitleme hâlâ sürüyor. Birkaç dakika sonra durumu tekrar kontrol et.',
    syncStartFailed: 'Eşitleme başlatılamadı.',
    connected: 'Bağlantı tamamlandı. Oturumun otomatik olarak yenilenecek.',
    connectFailed: 'Bağlantı kurulamadı.',
    // {reason} is the server's explanation.
    connectFailedReason: 'Bağlantı kurulamadı: {reason}',
    saveAppFirst: 'Önce kendi uygulama bilgilerini kaydet.',
    authorizeStartFailed: 'Yetkilendirme başlatılamadı.',
    saved: 'Ayarlar kaydedildi.',
    saveFailed: 'Ayarlar kaydedilemedi.',
    updateFailed: 'Ayar güncellenemedi.',
    // {count} failed changes were put back in the queue.
    requeued: plural({ other: '{count} işlem yeniden kuyruğa alındı.' }),
    nothingToRetry: 'Tekrar denenecek işlem yok.',
    retryFailed: 'İşlemler tekrar denenemedi.',
    // “Bağla” is the text of the connect button (row.connect).
    appSaved: 'Uygulama bilgileri kaydedildi.',
    appSavedDisconnected: 'Uygulama bilgileri kaydedildi. Bağlantı kesildi; “Bağla” ile yeniden giriş yap.',
    appSaveFailed: 'Uygulama bilgileri kaydedilemedi.',
    reverted: 'Ortak uygulamaya dönüldü.',
    revertedDisconnected: 'Ortak uygulamaya dönüldü. Bağlantı kesildi; “Bağla” ile yeniden giriş yap.',
    revertFailed: 'Ortak uygulamaya dönülemedi.',
    removed: 'Bağlantı kaldırıldı.',
    removeFailed: 'Bağlantı kaldırılamadı.',
    notApprovedYet: 'Henüz onaylanmadı. Tarayıcıda kodu onayladıktan sonra tekrar doğrula.',
    authorizeExpired: 'Yetkilendirme tamamlanamadı. Yeni kod oluşturup tekrar dene.',
    accountConnectedAs: '@{username} hesabı bağlandı.',
    accountConnected: 'Hesap bağlandı.',
    codeFailed: 'Bağlantı kodu oluşturulamadı.',
    verifyFailed: 'Bağlantı doğrulanamadı.',
  },
} as const
