/** The account settings page. Connected services live in `integrations`. */
export default {
  // Browser tab title and page heading.
  documentTitle: 'Ayarlar',
  title: 'Ayarlar',
  connections: {
    // Section heading.
    title: 'Bağlantılar',
    description:
      'İzleme geçmişini ve listelerini kullandığın servislerle eşitle. Anahtarların yalnızca hesabına özel saklanır ve ekranda açık gösterilmez. Boş bıraktığın gizli alanlar kayıtlı değerini korur.',
    loadFailed: 'Bağlantıların yüklenemedi. Tekrar dene.',
  },
  skip: {
    // Section heading: skipping intros, recaps and end credits of an episode.
    title: 'Bölüm Atlama',
    description: 'Varsayılan olarak oynatıcıda bir Atla butonu görünür. Açarsan ilgili bölüm kendiliğinden atlanır.',
    // Switch labels.
    autoSkipIntro: 'Otomatik intro atlama',
    autoSkipRecap: 'Otomatik özet atlama',
    autoSkipOutro: 'Otomatik jenerik atlama',
  },
  account: {
    // Section heading, followed by read-only facts about the signed-in user.
    title: 'Hesap',
    description: 'Bu bilgileri yöneticin değiştirebilir.',
    displayName: 'Görünen ad',
    username: 'Kullanıcı adı',
    twoFactor: 'İki adımlı doğrulama',
    // Value of the two-step verification fact: on (through Telegram) or off.
    twoFactorTelegram: 'Telegram ile açık',
    twoFactorOff: 'Kapalı',
    // Label of the date the account was created.
    memberSince: 'Üyelik',
    memberSinceUnknown: 'Bilinmiyor',
  },
  shortcuts: {
    // Section heading; each entry below describes what a keyboard shortcut does.
    title: 'Klavye kısayolları',
    openSearch: 'Aramayı aç',
    moveResults: 'Sonuçlar arasında gez',
    openResult: 'Seçili sonuca git',
    close: 'Aramayı veya açık pencereyi kapat',
    // Between two alternative key combinations.
    or: 'veya',
  },
} as const
