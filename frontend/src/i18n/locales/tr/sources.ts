export default {
  auto: 'Otomatik',
  notFound: 'Bu başlık için kaynak bulunamadı.',
  timedOut: 'Sağlayıcılar zamanında yanıt vermedi. Tekrar dene.',
  timedOutNamed: 'Sağlayıcılar zamanında yanıt vermedi ({providers}). Tekrar dene.',
  partial: 'Bazı sağlayıcılar zamanında yanıt vermedi. Tekrar deneyerek daha fazla kaynak bulabilirsin.',
  partialNamed:
    'Bazı sağlayıcılar zamanında yanıt vermedi ({providers}). Tekrar deneyerek daha fazla kaynak bulabilirsin.',
  stream: {
    failed: 'Kaynaklar alınamadı. Tekrar dene.',
    failedLater: 'Kaynaklar alınamadı. Birkaç dakika sonra tekrar dene.',
    signIn: 'Kaynakları görmek için giriş yapmalısın.',
    rateLimited: 'Çok fazla istek gönderildi. Biraz sonra tekrar dene.',
    unexpected: 'Sunucu beklenmeyen bir yanıt döndürdü.',
  },
  tokenFailed: 'Oynatıcı bağlantısı oluşturulamadı: sunucudan yetkilendirme kodu alınamadı. Tekrar dene.',
} as const
