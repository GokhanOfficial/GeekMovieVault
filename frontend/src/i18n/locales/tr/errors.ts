/**
 * One entry per backend error `code` (backend/internal/httputil/codes.go).
 * `generic` is what a language other than Turkish shows for a code without one.
 *
 * Viewer errors stay short, plain and informal ("sen"); admin errors may name
 * technical concepts (manifest, hash, HTTP, MANIFEST_HOST_ALLOWLIST).
 */
import { plural } from '../../message'

export default {
  generic: 'Bir sorun oluştu. Tekrar dene.',

  // Integration OAuth callbacks (Trakt, SIMKL).
  oauth_exchange_failed: 'Bağlantı doğrulaması tamamlanamadı. Tekrar bağlanmayı dene.',
  invalid_or_expired_state: 'Yetkilendirme isteği geçersiz ya da süresi dolmuş. Bağlantıyı yeniden başlat.',
  missing_code_or_state: 'Yetkilendirme bilgileri eksik geldi. Bağlantıyı yeniden başlat.',
  oauth_failed: 'Servis bağlantısı tamamlanamadı. Tekrar dene.',

  // Account, session and admin access.
  account_check_failed: 'Hesap durumun şu anda doğrulanamıyor. Biraz sonra tekrar dene.',
  account_not_found: 'Hesap bulunamadı.',
  accounts_load_failed: 'Hesap listesi yüklenemedi. Tekrar dene.',
  addon_unresolved: 'Bu yapım TMDB kataloğunda bulunamadı.',
  admin_check_failed: 'Yönetici yetkisi şu anda doğrulanamıyor. Biraz sonra tekrar dene.',
  admin_request_rejected: 'Yönetim isteği güvenlik denetiminden geçemedi.',
  admin_required: 'Bu işlem için yönetici yetkisi gerekiyor.',
  already_favorite: 'Bu yapım zaten favorilerinde.',
  api_key_required: 'Devam etmek için API anahtarını gir.',
  application_membership_required:
    'Trakt hesabın bu uygulamaya ekli değil. Uygulama sahibinden seni Members listesine eklemesini iste.',
  approval_required: 'Hesabın henüz onaylanmadı. Devam etmek için yönetici onayı gerekiyor.',
  approval_update_failed: 'Onay durumu güncellenemedi. Tekrar dene.',
  authentication_required: 'Bu işlem için giriş yapmalısın.',

  // Request body parsing.
  body_read_failed: 'İstek verisi okunamadı. Tekrar dene.',
  body_too_large: 'Gönderilen veri çok büyük (en fazla 1 MB olabilir).',

  // Admin: provider bundle loading in the sidecar.
  bundle_hash_changed: 'Paket özeti (hash) değiştiği için yüklenmedi. Kaynağa güveniyorsan yeni özeti onayla.',
  bundle_download_failed: 'Sağlayıcı paketi indirilemedi.',
  invalid_bundle_filename: 'Sağlayıcı paketinin dosya adı geçersiz.',
  missing_stream_export: 'Sağlayıcı paketinde kullanılabilir bir getStreams dışa aktarımı yok.',

  // Catalogue and live TV.
  catalog_not_configured: 'Katalog servisi yapılandırılmamış.',
  catalog_not_found: 'Katalog bulunamadı.',
  catalog_timeout: 'Katalog şu anda yanıt vermiyor. Biraz sonra tekrar dene.',
  catalog_unavailable: 'Katalog servisine şu anda ulaşılamıyor. Biraz sonra tekrar dene.',
  catalog_update_failed: 'Katalog ayarı güncellenemedi. Tekrar dene.',
  channel_resolution_failed: 'Canlı kanal yayını şu anda çözümlenemedi. Tekrar dene.',
  channel_timeout: 'Canlı kanal zamanında yanıt vermedi. Tekrar dene.',

  // Integration credentials and device auth.
  client_credentials_required: 'Client ID ve Client Secret alanları birlikte gerekli.',
  client_id_required: 'Client ID gerekli.',
  database_error: 'Veritabanında geçici bir sorun oluştu. Tekrar dene.',
  database_unavailable: 'Veritabanına şu anda ulaşılamıyor.',
  device_code_required: 'Bağlantıyı doğrulamak için cihaz kodu gerekli.',
  device_credentials_required: 'Cihaz doğrulaması için Client ID ve cihaz kodu gerekli.',

  // Downloads, episodes, favourites and genres.
  download_start_failed: 'İndirme başlatılamadı. Başka bir kaynak ya da biçimle tekrar dene.',
  episode_pair_required: 'Sezon ve bölüm bilgisi birlikte seçilmeli.',
  episode_unavailable: 'Bölüm bulunamadı ya da henüz yayınlanmadı.',
  favorite_not_found: 'Bu yapım favorilerinde bulunamadı.',
  genre_not_found: 'Aradığın tür bulunamadı.',
  // {genres} and {type} arrive as raw server keys.
  genre_type_mismatch: '{genres} türü {type} kategorisinde bulunmuyor.',

  // Admin: manifest hash reset.
  hash_reset_failed: 'Paket özetleri sıfırlanamadı. Tekrar dene.',

  // Connected services (Trakt, SIMKL, MDBList).
  integration_failed: 'Bağlı servisle iletişim kurulamadı. Biraz sonra tekrar dene.',
  // {status} is an HTTP status code such as 502.
  integration_http_error: 'Bağlı servis bir hata döndürdü (HTTP {status}). Biraz sonra tekrar dene.',
  integration_inactive: 'Bu servis bağlı değil ya da devre dışı.',
  integration_invalid_response: 'Bağlı servisten geçersiz bir yanıt geldi. Biraz sonra tekrar dene.',
  integration_network_error: 'Bağlı servise ulaşılamadı. Bağlantını kontrol edip tekrar dene.',
  integration_not_configured: 'Bu servis henüz yapılandırılmamış.',
  integration_unauthorized: 'Servis yetkisi geçersiz ya da süresi dolmuş. Yeniden bağlan.',

  // Input validation and links.
  invalid_api_key: 'API anahtarı geçersiz. Kontrol edip tekrar dene.',
  invalid_approval: 'Geçerli bir onay durumu belirtilmeli.',
  invalid_body: 'Gönderilen bilgiler geçersiz.',
  invalid_callback_url: 'Geri dönüş adresi geçerli bir http veya https adresi olmalı.',
  invalid_card_link: 'Bu kart bağlantısı geçersiz.',
  invalid_catalog_sort: 'Geçersiz sıralama seçeneği.',
  invalid_download_format: 'Desteklenmeyen indirme biçimi. Yalnızca MKV veya MP4 seçilebilir.',
  invalid_episode: 'Geçersiz bölüm numarası.',
  invalid_episode_coordinates: 'Geçersiz sezon veya bölüm bilgisi.',
  invalid_episode_number: 'Bölüm numarası geçersiz.',
  invalid_favorites_sort: 'Geçersiz favori sıralama seçeneği.',
  invalid_file_path: 'Geçersiz dosya yolu.',
  invalid_language: 'Seçilen arayüz dili desteklenmiyor.',
  invalid_link: 'Oynatma bağlantısı geçersiz. Yayını yeniden başlat.',
  invalid_list_id: 'Geçersiz liste kimliği.',
  invalid_list_name: 'Liste adı 1 ile 120 karakter arasında olmalı.',
  // Admin: MANIFEST_HOST_ALLOWLIST is a server setting name.
  invalid_manifest_url:
    'Manifest adresi geçersiz. Yalnızca https kabul edilir; http için host’un MANIFEST_HOST_ALLOWLIST listesinde olması gerekir.',
  invalid_media_id: 'Geçersiz yapım kimliği.',
  invalid_media_record: 'Yapım kaydı geçersiz.',
  invalid_media_type: 'Geçersiz içerik türü.',
  invalid_provider: 'Geçersiz servis. Yalnızca Trakt, SIMKL veya MDBList desteklenir.',
  invalid_provider_id: 'Geçersiz sağlayıcı kimliği.',
  invalid_redirect_uri: 'Geri dönüş adresi (Redirect URI) geçersiz.',
  invalid_season: 'Geçersiz sezon numarası.',
  invalid_season_or_episode: 'Geçersiz sezon veya bölüm bilgisi.',
  invalid_source_id: 'Geçersiz kaynak kimliği. Kaynak listesini yenile.',
  invalid_source_request: 'Geçersiz kaynak isteği.',
  invalid_subtitle_link: 'Altyazı bağlantısı geçersiz. Sayfayı yenileyip tekrar dene.',
  invalid_track_choice: 'Gönderilen ses veya altyazı seçimi okunamadı.',
  invalid_track_language: 'Seçilen ses veya altyazı dili desteklenmiyor.',
  invalid_watch_action: 'Geçersiz izlendi işlemi.',
  legacy_media_unavailable: 'Bu kayıt eski arşivden kalma ve artık açılamıyor.',
  link_expired: 'Bağlantının süresi doldu. Oynatmayı yeniden başlat.',
  link_forbidden: 'Bu bağlantıya erişim iznin yok.',
  list_not_found: 'Liste bulunamadı.',

  // Admin: manifest management.
  manifest_create_failed: 'Manifest eklenemedi. Tekrar dene.',
  manifest_delete_failed: 'Manifest silinemedi. Tekrar dene.',
  manifest_exists: 'Bu manifest adresi zaten ekli.',
  manifest_not_found: 'Manifest bulunamadı.',
  manifest_sync_failed: 'Manifest eşitlenemedi. Adresi kontrol edip tekrar dene.',
  manifest_update_failed: 'Manifest güncellenemedi. Tekrar dene.',
  manifest_url_check_failed: 'Manifest adresi denetlenemedi. Tekrar dene.',
  manifest_url_required: 'Manifest adresi boş bırakılamaz.',
  manifests_not_configured: 'Manifest servisi yapılandırılmamış.',

  // Media, sync matching and playback.
  media_not_found: 'Bu yapım bulunamadı.',
  media_type_mismatch: 'İçerik türü ile yapım kimliği uyuşmuyor.',
  missing_access_token: 'Servis boş bir access token döndürdü. Yeniden bağlanmayı dene.',
  missing_playlist: 'Sağlayıcı yayın listesi döndürmedi. Başka bir kaynak dene.',
  missing_tmdb_episode_mapping: 'TMDB bölüm eşleşmesi bulunamadı.',
  missing_tmdb_id: 'TMDB kimliği bulunamadı.',
  movie_episode_forbidden: 'Filmler için sezon veya bölüm belirtilemez.',
  negative_progress: 'İzleme süresi sıfırdan küçük olamaz.',
  not_live_channel: 'Bu kart canlı bir TV kanalı değil.',
  oidc_account_not_found: 'Casdoor hesabı bulunamadı.',
  playback_not_configured: 'Oynatma servisi şu anda yapılandırılmamış.',
  playback_request_rejected: 'Bu yapım için oynatma isteği reddedildi. Başka bir kaynak dene.',
  playback_session_not_found: 'Oynatma oturumu sona erdi. Yayını yeniden başlat.',
  playback_start_failed: 'Yayın başlatılamadı. Başka bir kaynak seçmeyi dene.',
  playlist_fetch_failed: 'Yayın akışı alınamadı. Başka bir kaynak dene.',
  playlist_not_found: 'Yayın akışı bulunamadı. Oynatmayı yeniden başlat.',
  playlist_prepare_failed: 'Yayın akışı hazırlanamadı. Tekrar dene.',
  playlist_read_failed: 'Yayın akışı okunamadı. Tekrar dene.',
  positive_episode_required: 'Sezon ve bölüm numaraları sıfırdan büyük olmalı.',

  // Providers and rate limiting.
  provider_cut_off: 'Sağlayıcı zaman sınırına takıldı.',
  provider_failed: 'Sağlayıcı kaynak döndüremedi.',
  provider_load_failed: 'Sağlayıcı paketi yüklenemedi.',
  provider_not_configured: 'Sağlayıcı servisi yapılandırılmamış.',
  provider_not_found: 'Sağlayıcı bulunamadı.',
  provider_timeout: 'Sağlayıcı zamanında yanıt vermedi.',
  provider_unavailable: 'Sağlayıcı servisine şu anda ulaşılamıyor. Birkaç dakika sonra tekrar dene.',
  provider_update_failed: 'Sağlayıcı durumu güncellenemedi. Tekrar dene.',
  push_not_found: 'Öğe bağlı serviste bulunamadı.',
  // Returned both with and without `retry_after`, so it must not interpolate it.
  rate_limited: 'Kısa sürede çok fazla istek gönderildi. Biraz bekleyip tekrar dene.',

  // Integration redirect and sync warnings.
  redirect_host_required: 'Geri dönüş adresini oluşturmak için sunucu adresi gerekli.',
  // {path} is the expected callback path, e.g. "/api/auth/callback/trakt".
  redirect_mismatch: 'Geri dönüş adresi bu sunucu ve {path} yoluyla eşleşmeli.',
  refresh_credentials_required: 'Oturum yenileme bilgileri eksik. Servisi yeniden bağla.',
  // {bucket} is a raw sync bucket name such as "watchlist", "movies", "shows" or "anime".
  removals_id_fetch_failed: '{bucket}: kimlik listesi alınamadığı için kaldırma işlemleri atlandı.',
  removals_incomplete_pagination: '{bucket}: sayfalar eksiksiz alınamadığı için kaldırma işlemleri atlandı.',
  removals_invalid_page_count: '{bucket}: geçersiz sayfa sayısı nedeniyle kaldırma işlemleri atlandı.',
  removals_invalid_simkl_id: '{bucket}: geçersiz SIMKL kimliği nedeniyle kaldırma işlemleri atlandı.',
  removals_page_cap_reached: '{bucket}: sayfa sınırına ulaşıldığı için kaldırma işlemleri atlandı.',
  removals_page_fetch_failed: '{bucket}: liste sayfaları alınamadığı için kaldırma işlemleri atlandı.',

  // Server state, SIMKL specifics, sources and subtitles.
  request_failed: 'İstek tamamlanamadı. Tekrar dene.',
  self_revocation_forbidden: 'Kendi hesabının onayını kaldıramazsın.',
  server_busy: 'Sunucu şu anda yoğun. Kısa süre sonra tekrar dene.',
  server_shutdown: 'Sunucu şu anda yeniden başlatılıyor. Biraz sonra tekrar dene.',
  session_check_failed: 'Oturumun doğrulanamadı. Sayfayı yenileyip tekrar dene.',
  // Sync warning: episodes matched by SIMKL's numbering because TMDB had no mapping.
  simkl_episode_fallback: plural({
    other: '{count} bölüm, TMDB eşleşmesi bulunamadığı için SIMKL bölüm numarasıyla eşleştirildi.',
  }),
  simkl_history_removal_blocked: 'SIMKL: izleme geçmişi olan yapım listeden tek başına çıkarılamaz.',
  source_gone: 'Bu kaynak artık kullanılamıyor. Kaynak listesini yenile.',
  source_request_rejected: 'Bu yapım için kaynak isteği reddedildi.',
  source_resolution_failed: 'Kaynak açılamadı. Başka bir kaynak seçmeyi dene.',
  source_stale: 'Bu kaynak güncelliğini yitirdi. Kaynak listesini yenile.',
  source_timeout: 'Kaynak zamanında yanıt vermedi. Tekrar dene ya da başka bir kaynak seç.',
  source_url_forbidden: 'Bu kaynağın adresi güvenlik kurallarına uymadığı için açılamadı.',
  sources_unavailable: 'Kaynaklar şu anda alınamıyor. Tekrar dene.',
  stream_endpoint_retired: 'Bu yayın adresi artık kullanılmıyor.',
  stream_file_not_found: 'Yayın dosyası bulunamadı. Oynatmayı yeniden başlat.',
  subtitle_download_failed: 'Altyazı indirilemedi. Başka bir altyazı seçmeyi dene.',
  subtitle_link_expired: 'Altyazı bağlantısının süresi doldu. Sayfayı yenileyip tekrar dene.',
  subtitle_not_found: 'Altyazı bulunamadı. Sayfayı yenileyip tekrar dene.',

  // Sync cooldown, lists, tokens and misc.
  // {retry_after} is whole seconds from the server's `retry_after` field.
  sync_cooldown: 'Tekrar eşitlemek için {retry_after} sn bekle.',
  sync_start_failed: 'Eşitleme başlatılamadı. Tekrar dene.',
  sync_warning: 'Eşitleme sırasında bir uyarı oluştu.',
  system_list_protected: 'Yerleşik listeler silinemez.',
  token_creation_failed: 'Oynatma yetkisi oluşturulamadı. Sayfayı yenileyip tekrar dene.',
  too_many_source_requests: 'Bu yapım için aynı anda çok fazla kaynak aranıyor. Biraz bekleyip tekrar dene.',
  tracking_unavailable: 'İzleme geçmişi servisine şu anda ulaşılamıyor. Biraz sonra tekrar dene.',
  // {genres} is a comma-separated list of raw genre keys.
  unknown_genre: 'Bilinmeyen tür: {genres}.',
  unmatched: 'Arşivdeki bir yapımla eşleştirilemedi.',
  unsupported_device_provider: 'Cihaz kodu ile bağlantı yalnızca Trakt ve SIMKL için desteklenir.',
  unsupported_integration: 'Bu işlem yalnızca Trakt ve SIMKL için desteklenir.',
  unsupported_media_type: 'İstek biçimi desteklenmiyor (application/json olmalı).',
  unsupported_oauth_provider: 'OAuth bağlantısı yalnızca Trakt ve SIMKL için desteklenir.',
  upstream_unavailable: 'Video kaynağına şu anda ulaşılamıyor. Başka bir kaynak seçmeyi dene.',
} as const
