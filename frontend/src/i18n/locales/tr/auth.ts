import { plural } from '../../message'

export default {
  logout: 'Çıkış yap',
  login: {
    documentTitle: 'Giriş',
    sloganTop: 'Kaldığın yerden',
    sloganBottom: 'devam et',
    pendingTitle: 'Onay bekleniyor',
    title: 'Giriş yap',
    pendingText: 'Film ve dizilere erişmek için hesabının bir yönetici tarafından onaylanması gerekiyor.',
    text: 'Film ve dizilerin seni bekliyor.',
    checkApproval: 'Onay durumunu kontrol et',
    withCasdoor: 'Casdoor ile giriş yap',
  },
  callback: {
    cancelled: 'Casdoor girişi iptal edildi. Yeniden deneyebilirsin.',
    expired: 'Giriş isteğinin süresi doldu. Casdoor ile yeniden başla.',
    failed: 'Casdoor girişi tamamlanamadı. Yeniden deneyebilirsin.',
    email: 'İlk giriş için Casdoor’da e-posta adresini doğrula ve tekrar dene.',
    unavailable: 'Giriş şu anda tamamlanamıyor. Biraz sonra yeniden dene.',
  },
  outage: {
    limitedTitle: 'Çok fazla istek gönderildi',
    unreachableTitle: 'Sunucuya ulaşılamıyor',
    limitedDetail: 'Kısa sürede çok fazla istek gönderildi. Biraz bekleyip tekrar dene.',
    unreachableDetail: 'Şu anda sistemde geçici bir sorun var. Birkaç dakika sonra tekrar dene.',
    errorCode: 'Hata kodu:',
    noConnection: 'Bağlantı yok',
    retryAfter: plural({ other: ', {count} saniye sonra tekrar dene' }),
    retrying: 'Deneniyor...',
  },
} as const
