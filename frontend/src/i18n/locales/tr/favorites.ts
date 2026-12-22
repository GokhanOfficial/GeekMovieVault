import { plural } from '../../message'

/** Favourite films and series (a page of its own and a tab of the library). */
export default {
  heading: 'Favorilerim',
  // Stand-in name of a saved entry that no longer resolves to a title; {id} is its number.
  record: 'Kayıt #{id}',
  loadFailed: 'Favoriler yüklenemedi. Bağlantını kontrol edip tekrar dene.',
  removeFailed: 'Favorilerden çıkarılamadı. Tekrar dene.',
  unreachable: 'Favorilerine ulaşılamadı',
  emptyTitle: 'Henüz favori eklemedin',
  emptyText: 'Bir yapımın sayfasındaki kalbe bastığında burada saklanır.',
  // Button to the browsing page.
  discover: 'Keşfet',
  count: plural({ other: '{count} içerik' }),
  // {items} is the entry above; {count} is how many entries could not be resolved.
  countWithUnresolved: plural({ other: '{items}, {count} kayıt çözümlenemedi' }),
  // Screen-reader label of a remove button.
  removeLabel: '{title} — favorilerden çıkar',
  unresolvedHeading: 'Artık açılamayan kayıtlar',
  unresolvedText: 'Bunlar eski arşivden kaldı ve bugünkü katalogda karşılığı yok. Yerine yenisini eklediysen kaldırabilirsin.',
  confirmTitle: 'Favorilerden çıkarılsın mı?',
  confirmText: '{title} favorilerinden çıkarılacak. Bu işlem geri alınamaz.',
  // Dialog button and its busy label.
  remove: 'Kaldır',
  removing: 'Kaldırılıyor',
} as const
