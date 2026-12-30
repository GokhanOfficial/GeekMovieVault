import { plural } from '../../message'

export default {
  auto: 'Otomatik',
  // Large quality label of a source whose resolution is unknown; abbreviation of "automatic". About 4 letters fit.
  autoShort: 'Oto',
  notFound: 'Bu yapım için kaynak bulunamadı.',
  timedOut: 'Sağlayıcılar zamanında yanıt vermedi. Tekrar dene.',
  timedOutNamed: 'Sağlayıcılar zamanında yanıt vermedi ({providers}). Tekrar dene.',
  partial: 'Bazı sağlayıcılar zamanında yanıt vermedi. Tekrar deneyerek daha fazla kaynak bulabilirsin.',
  partialNamed:
    'Bazı sağlayıcılar zamanında yanıt vermedi ({providers}). Tekrar deneyerek daha fazla kaynak bulabilirsin.',
  download: {
    preparing: 'İndirme hazırlanıyor…',
    includesSubtitle: 'Seçili harici altyazı dosyaya eklenecek. İzlerken kapatabilirsin.',
    without: 'Altyazısız indir',
  },
  stream: {
    failed: 'Kaynaklar alınamadı. Tekrar dene.',
    failedLater: 'Kaynaklar alınamadı. Birkaç dakika sonra tekrar dene.',
    signIn: 'Kaynakları görmek için giriş yapmalısın.',
    rateLimited: 'Çok fazla istek gönderildi. Biraz sonra tekrar dene.',
    unexpected: 'Sunucu beklenmeyen bir yanıt döndürdü.',
  },
  tokenFailed: 'Oynatıcı bağlantısı oluşturulamadı: sunucudan yetkilendirme kodu alınamadı. Tekrar dene.',
  // The list of places a title can be played from.
  panel: {
    // Heading.
    title: 'Kaynaklar',
    hide: 'Kaynakları gizle',
    searching: 'Kaynaklar aranıyor. Bu işlem birkaç saniye sürebilir.',
    // {count} rows shown after filtering, out of {total}.
    filtered: plural({ other: '{total} kaynaktan {count} tanesi' }),
    found: plural({ other: '{count} kaynak bulundu' }),
    // {answered} providers have replied out of {count}.
    answered: plural({ other: '{answered}/{count} sağlayıcı yanıtladı' }),
    filters: 'Kaynakları filtrele',
    pickEpisode: 'Kaynakları listelemek için bir bölüm seç.',
    signIn: 'Kaynaklar için giriş yap.',
    list: 'Kaynak listesi',
    noMatch: 'Bu filtreyle eşleşen kaynak yok.',
    clearFilter: 'Filtreyi temizle',
    // Name of the list of providers that have not replied yet.
    pendingList: 'Yanıt beklenen sağlayıcılar',
    // Short visible heading of the same list.
    pending: 'Yanıt beklenen',
    // Screen-reader status after a provider's name.
    pendingOne: 'Aranıyor',
    // {count} further providers not named in the list.
    morePending: plural({ other: 've {count} sağlayıcı daha' }),
    headerNote:
      'Doğrudan bağlantı, sağlayıcıya özel oturum bilgilerini taşımaz. Harici oynatıcıda açılmazsa videoyu indirmeyi dene.',
  },
  // Filter chips. Tight space.
  filter: {
    dub: 'Dublaj',
    // Noun: sources with subtitles.
    sub: 'Altyazı',
  },
  // What a source offers in Turkish, shown on its row. "TR" is the Turkish language.
  lang: {
    dub: 'TR Dublaj',
    sub: 'TR Altyazı',
    dubSub: 'TR Dublaj / Altyazı',
  },
  // One source in the list. {source} is its description, e.g. "Name · 1080p".
  row: {
    play: '{source} kaynağını oynat',
    // Opens download and link options.
    more: '{source}: indir ve bağlantı',
    downloadMkv: '{source} kaynağını indir (MKV)',
    downloadMkvTitle: 'Tüm ses ve altyazılar korunur',
    downloadMp4: '{source} kaynağını MP4 olarak indir',
    copyAria: '{source} kaynağının doğrudan bağlantısını kopyala',
    // Button that copies the link; noun.
    copy: 'Bağlantı',
    // Status of the source that is playing now.
    playing: 'Oynatılıyor',
    // Badge: the file plays without conversion.
    direct: 'Doğrudan',
    // Badges for audio or subtitle tracks. {summary} lists languages or codecs, e.g. "TR, EN".
    audioSummary: 'Ses · {summary}',
    subtitleSummary: 'Altyazı · {summary}',
    // Same badges when only the number of tracks is known.
    audioCount: plural({ other: '{count} ses' }),
    subtitleCount: plural({ other: '{count} altyazı' }),
  },
  copy: {
    done: 'Kopyalandı',
    // {reason} is a full error message.
    failed: 'Kopyalanamadı: {reason}',
    noLink: 'Bağlantı alınamadı',
    emptyLink: 'Sunucu bağlantı döndürmedi.',
  },
} as const
