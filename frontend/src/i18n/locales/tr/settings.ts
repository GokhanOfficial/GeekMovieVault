/** The account settings page. Connected services live in `integrations`. */
export default {
  // Settings section where the viewer picks the interface and catalogue language. Language names are shown in their own language and are not translated.
  language: {
    title: 'Dil',
    description:
      'Arayüz ile film ve dizilerin adları, açıklamaları ve türleri için kullanılacak dili seç (çevirisi olmayanlarda İngilizce gösterilir). Tercihin hesabına kaydedilir ve tüm cihazlarında geçerli olur.',
    // Accessible name of the select box.
    label: 'Arayüz dili',
    saveFailed: 'Dil tercihi kaydedilemedi. Tekrar dene.',
    // Shown when the language file could not be downloaded.
    loadFailed: 'Seçtiğin dil paketi yüklenemedi. Bağlantını kontrol edip tekrar dene.',
  },
  // Settings section for preferred audio and subtitle languages, split between movies and series/anime.
  playback: {
    title: 'Ses ve altyazı',
    description:
      'Yapımlar varsa seçtiğin dillerle açılır. Oynatıcıda elle yaptığın seçim her zaman önceliklidir.',
    // Sub-headings for the two media groups.
    groups: {
      movie: 'Filmler',
      series: 'Diziler ve anime',
    },
    // Labels of the four language select boxes (first and second preference for audio and subtitles).
    audioPrimary: '1. ses dili',
    audioSecondary: '2. ses dili',
    subtitlePrimary: '1. altyazı dili',
    subtitleSecondary: '2. altyazı dili',
    // Select option meaning no language preference is set.
    none: 'Tercih yok',
    // Note explaining that subtitles start off when audio already matches the preferred subtitle language.
    subtitleHint: 'Ses zaten tercih ettiğin altyazı dilindeyse altyazı kapalı başlar.',
    // Switch label for remembering per-title manual track picks.
    remember: 'Seçimlerimi hatırla',
    rememberDescription:
      'Oynatıcıda seçtiğin ses ve altyazı her yapım için hatırlanır; sonraki bölümde ya da kaldığın yerden devam ederken aynı şekilde açılır.',
    // Button to delete all remembered per-title picks, followed by its confirmation and status messages.
    clear: 'Hatırlanan seçimleri sil',
    clearConfirm: 'Tüm yapımlar için hatırlanan ses ve altyazı seçimleri silinsin mi?',
    clearAction: 'Sil',
    clearCancel: 'Vazgeç',
    cleared: 'Hatırlanan seçimler silindi.',
    clearFailed: 'Hatırlanan seçimler silinemedi. Tekrar dene.',
    saveFailed: 'Oynatma tercihi kaydedilemedi. Tekrar dene.',
    loadFailed: 'Oynatma tercihleri yüklenemedi. Tekrar dene.',
    // Button shown next to `loadFailed`.
    retry: 'Tekrar dene',
  },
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
    title: 'İntro ve jenerik atlama',
    description: 'Varsayılan olarak oynatıcıda “Atla” düğmesi görünür. Açtığın kısımlar kendiliğinden atlanır.',
    // Switch labels.
    autoSkipIntro: 'İntroyu otomatik atla',
    autoSkipRecap: 'Özeti otomatik atla',
    autoSkipOutro: 'Jeneriği otomatik atla',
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
