/** The video player: its menus, notices, errors and the audio/subtitle panel. */
export default {
  // Group name for subtitle tracks whose language is not known.
  unknownLanguage: 'Bilinmeyen',
  // Group name for subtitle tracks that declare neither a language nor a label.
  otherLanguage: 'Diğer',
  // Row label for a subtitle that is inside the video file itself, not from an addon (films and episodes alike).
  ownSubtitle: 'Filmin kendi altyazısı',
  // Name of a track that has no name or language; {number} counts from 1.
  audioTrackNumber: 'Ses {number}',
  subtitleTrackNumber: 'Altyazı {number}',
  // Quality level with no name; {number} counts from 1.
  levelNumber: 'Seviye {number}',

  // Text of the underlying video player: tooltips, context menu, settings and notices. Keep it short.
  art: {
    // Context menu item that opens a panel of technical details.
    videoInfo: 'Video Bilgisi',
    // Verb, context menu item: closes the menu.
    close: 'Kapat',
    videoLoadFailed: 'Video yüklenemedi',
    // Noun; also used as "Volume: 50".
    volume: 'Ses',
    play: 'Oynat',
    pause: 'Duraklat',
    // Playback speed, used as "Speed: 2x".
    rate: 'Hız',
    mute: 'Sessiz',
    // Setting that mirrors the picture.
    videoFlip: 'Çevir',
    horizontal: 'Yatay',
    vertical: 'Dikey',
    reconnect: 'Yeniden bağlan',
    showSetting: 'Ayarlar',
    hideSetting: 'Ayarları kapat',
    screenshot: 'Ekran Görüntüsü',
    playSpeed: 'Oynatma hızı',
    aspectRatio: 'En boy oranı',
    // Aspect ratio option: the video's own ratio.
    default: 'Varsayılan',
    // Normal playback speed, or a picture that is not mirrored.
    normal: 'Normal',
    openSubtitle: 'Altyazıyı Aç',
    closeSubtitle: 'Altyazıyı Kapat',
    // Noun, used as "Subtitle: <name>" when the track changes.
    switchSubtitle: 'Altyazı',
    subtitleOffset: 'Altyazı Gecikmesi',
    fullscreen: 'Tam ekran',
    exitFullscreen: 'Tam ekrandan çık',
    // Fills the browser window without going fullscreen.
    webFullscreen: 'Geniş görünüm',
    exitWebFullscreen: 'Geniş görünümden çık',
    miniPlayer: 'Mini Oynatıcı',
    // Picture-in-picture.
    pipMode: 'Ayrı pencere',
    exitPipMode: 'Ayrı pencereyi kapat',
    pipNotSupported: 'Ayrı pencere desteklenmiyor',
    fullscreenNotSupported: 'Tam ekran desteklenmiyor',
    subtitle: 'Altyazı',
    airPlayNotAvailable: 'AirPlay kullanılamıyor',
  },

  // Labels in the technical "video info" panel, each followed by its value.
  info: {
    playerVersion: 'Oynatıcı sürümü:',
    videoUrl: 'Video adresi:',
    videoVolume: 'Ses düzeyi:',
    // Current playback position, in seconds.
    videoTime: 'Geçen süre:',
    // Total length, in seconds.
    videoDuration: 'Toplam süre:',
    videoResolution: 'Çözünürlük:',
  },

  // Short messages shown briefly over the video.
  notice: {
    // {label} is the name of the chosen audio track.
    audio: 'Ses: {label}',
    quality: 'Kalite: {label}',
    // {label} is the name of the chosen subtitle.
    subtitle: 'Altyazı: {label}',
    // {value} is a signed number of seconds, e.g. "+0,5".
    subtitleOffset: 'Altyazı gecikmesi: {value} sn',
    // {time} is a clock position such as 1:02:03.
    resumed: 'Kaldığın yerden devam: {time}',
    reconnecting: 'Bağlantı yenileniyor...',
    recovering: 'Oynatma kurtarılıyor...',
    // Swiping to change loudness; {percent} is 0-100.
    volume: 'Ses: {percent}%',
    // Double tap on the left or right side.
    seekBack: '-10 sn',
    seekForward: '+10 sn',
  },

  error: {
    hlsUnsupported: 'Bu tarayıcı HLS oynatmayı desteklemiyor. Bağlantıyı harici bir oynatıcıda açmayı dene.',
    loadFailed: 'Oynatıcı yüklenemedi. Sayfayı yenileyip tekrar dene.',
    playbackFailed: 'Yayın oynatılamadı. Kaynağı yeniden seçmeyi dene.',
  },

  // Buttons and menus in the control bar and title bar.
  controls: {
    // Video quality setting.
    quality: 'Kalite',
    // Automatic quality.
    auto: 'Otomatik',
    seekBack: '10 saniye geri',
    seekForward: '10 saniye ileri',
    tracks: 'Ses ve altyazı',
    previousEpisode: 'Önceki bölüm',
    nextEpisode: 'Sonraki bölüm',
    closePlayer: 'Oynatıcıyı kapat',
  },

  // Card shown when an episode finishes.
  ended: {
    // Heading above the next episode's name.
    upNext: 'Sıradaki bölüm',
    openNext: 'Sonraki bölümü aç',
    // Verb, button: dismisses the card.
    close: 'Kapat',
  },

  // Button shown over the video during an intro, recap or credits. "Jenerik" is the credits sequence.
  skip: {
    intro: 'İntroyu Atla',
    recap: 'Özeti Atla',
    preview: 'Önizlemeyi Atla',
    toPostCredits: 'Jenerik Sonrasına Geç',
    credits: 'Jeneriği Atla',
    nextEpisode: 'Sonraki Bölüm',
    postCredits: 'Jenerik Sonrasını Atla',
  },

  // The panel for choosing audio and subtitles.
  panel: {
    title: 'Ses ve altyazı',
    close: 'Ses ve altyazı panelini kapat',
    // Column heading.
    audio: 'Ses',
    // Column heading.
    subtitles: 'Altyazı',
    noSubtitles: 'Bu yayın için altyazı bulunamadı.',
    subtitleLanguage: 'Altyazı dili',
    // Subtitle option meaning "no subtitles".
    off: 'Kapalı',
    // Heading of the subtitle timing control. Tight space.
    delay: 'Gecikme',
    earlier: 'Altyazıyı yarım saniye öne al',
    resetDelay: 'Gecikmeyi sıfırla',
    later: 'Altyazıyı yarım saniye geciktir',
    // Current subtitle delay; {value} is a signed number of seconds.
    delayValue: '{value} sn',
    // Heading of the subtitle size buttons. Tight space.
    size: 'Boyut',
    sizeGroup: 'Altyazı boyutu',
    sizeSmall: 'Küçük',
    sizeMedium: 'Orta',
    sizeLarge: 'Büyük',
    sizeHuge: 'Çok büyük',
    // The single letter drawn on the size buttons as a size sample.
    sizeSample: 'A',
    // Heading of the subtitle background choice. Tight space.
    background: 'Zemin',
    backgroundGroup: 'Altyazı zemini',
    // Button: drop shadow behind the text.
    shadow: 'Gölge',
    // Button: solid box behind the text.
    box: 'Kutu',
  },
} as const
