// The live TV player page.
export default {
  // Used as the channel name when it is unknown.
  defaultTitle: 'Canlı TV',
  opening: 'Kanal açılıyor',
  // {title} is the channel name.
  searching: '{title} için yayın kaynakları aranıyor.',
  failedTitle: 'Kanal açılamadı',
  invalidLink: 'Bu bağlantı geçerli bir canlı kanala ait değil.',
  unreachable: 'Kanal yayınına şu anda ulaşılamıyor. Bağlantını kontrol edip tekrar dene.',
  noSourcesTitle: 'Yayın bulunamadı',
  noSourcesHint: 'Bu kanal için şu anda oynatılabilir bir kaynak yok. Yayınlar sık değişir; biraz sonra tekrar deneyebilirsin.',
  // Name of the player area and subtitle line in the player.
  broadcast: 'Canlı yayın',
  allFailedTitle: 'Hiçbir kaynak oynatılamadı',
  allFailedHint: 'Bu kanalın yayını şu anda açılmıyor. Kaynak listesini yenileyip tekrar deneyebilirsin.',
  // Button.
  refreshSources: 'Kaynakları yenile',
  // Small "live" badge next to the channel name.
  badge: 'Canlı',
  sources: 'Yayın kaynakları',
  // Tag on a stream source button that failed to play ("did not open").
  sourceFailed: 'açılmadı',
  // Link back to the home page.
  back: 'Ana sayfaya dön',
} as const
