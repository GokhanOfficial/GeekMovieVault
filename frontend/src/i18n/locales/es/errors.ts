/**
 * One entry per backend error `code` (backend/internal/httputil/codes.go).
 */
import { plural } from '../../message'

export default {
  generic: 'Algo salió mal. Inténtalo de nuevo.',

  // Integration OAuth callbacks (Trakt, SIMKL).
  oauth_exchange_failed: 'No se pudo completar la verificación de la conexión. Intenta conectarte de nuevo.',
  invalid_or_expired_state: 'La solicitud de autorización no es válida o caducó. Inicia la conexión de nuevo.',
  missing_code_or_state: 'Faltan datos de autorización. Inicia la conexión de nuevo.',
  oauth_failed: 'No se pudo completar la conexión con el servicio. Inténtalo de nuevo.',

  // Account, session and admin access.
  account_check_failed: 'No se puede comprobar el estado de tu cuenta ahora mismo. Inténtalo más tarde.',
  account_not_found: 'No se encontró la cuenta.',
  accounts_load_failed: 'No se pudo cargar la lista de cuentas. Inténtalo de nuevo.',
  addon_unresolved: 'Este título no se encontró en el catálogo de TMDB.',
  admin_check_failed: 'No se pueden verificar los permisos de administrador ahora mismo. Inténtalo más tarde.',
  admin_request_rejected: 'La solicitud de administración no pasó la comprobación de seguridad.',
  admin_required: 'Se requieren permisos de administrador para esta acción.',
  already_favorite: 'Este título ya está en tus favoritos.',
  api_key_required: 'Introduce tu clave API para continuar.',
  application_membership_required:
    'Tu cuenta de Trakt no está agregada a esta aplicación. Pide al propietario que te incluya en la lista Members.',
  approval_required: 'Tu cuenta aún no ha sido aprobada. Se necesita aprobación de un administrador para continuar.',
  approval_update_failed: 'No se pudo actualizar el estado de aprobación. Inténtalo de nuevo.',
  authentication_required: 'Debes iniciar sesión para realizar esta acción.',

  // Request body parsing.
  body_read_failed: 'No se pudieron leer los datos de la solicitud. Inténtalo de nuevo.',
  body_too_large: 'Los datos enviados son demasiado grandes (máximo 1 MB).',

  // Admin: provider bundle loading in the sidecar.
  bundle_hash_changed: 'No se cargó porque cambió el hash del paquete. Si confías en la fuente, aprueba el nuevo hash.',
  bundle_download_failed: 'No se pudo descargar el paquete del proveedor.',
  invalid_bundle_filename: 'El nombre de archivo del paquete del proveedor no es válido.',
  missing_stream_export: 'El paquete del proveedor no exporta una función getStreams utilizable.',

  // Catalogue and live TV.
  catalog_not_configured: 'El servicio de catálogo no está configurado.',
  catalog_not_found: 'No se encontró el catálogo.',
  catalog_timeout: 'El catálogo no responde ahora mismo. Inténtalo más tarde.',
  catalog_unavailable: 'El servicio de catálogo no está disponible ahora mismo. Inténtalo más tarde.',
  catalog_update_failed: 'No se pudo actualizar la configuración del catálogo. Inténtalo de nuevo.',
  channel_resolution_failed: 'No se pudo resolver la emisión de este canal en vivo ahora mismo. Inténtalo de nuevo.',
  channel_timeout: 'El canal en vivo no respondió a tiempo. Inténtalo de nuevo.',

  // Integration credentials and device auth.
  client_credentials_required: 'Se requieren tanto Client ID como Client Secret.',
  client_id_required: 'Se requiere Client ID.',
  database_error: 'Hubo un problema temporal con la base de datos. Inténtalo de nuevo.',
  database_unavailable: 'La base de datos no está disponible ahora mismo.',
  device_code_required: 'Se requiere el código de dispositivo para verificar la conexión.',
  device_credentials_required: 'Se requieren Client ID y código de dispositivo para la verificación.',

  // Downloads, episodes, favourites and genres.
  download_start_failed: 'No se pudo iniciar la descarga. Prueba con otra fuente o formato.',
  episode_pair_required: 'Debes indicar tanto la temporada como el episodio.',
  episode_unavailable: 'No se encontró el episodio o todavía no se ha emitido.',
  favorite_not_found: 'Este título no está en tus favoritos.',
  genre_not_found: 'No se encontró el género buscado.',
  // {genres} and {type} arrive as raw server keys.
  genre_type_mismatch: 'El género “{genres}” no existe en la categoría “{type}”.',

  // Admin: manifest hash reset.
  hash_reset_failed: 'No se pudieron restablecer los hashes de paquetes. Inténtalo de nuevo.',

  // Connected services (Trakt, SIMKL, MDBList).
  integration_failed: 'No se pudo comunicar con el servicio conectado. Inténtalo más tarde.',
  integration_http_error: 'El servicio conectado devolvió un error (HTTP {status}). Inténtalo más tarde.',
  integration_inactive: 'Este servicio no está conectado o está desactivado.',
  integration_invalid_response: 'El servicio conectado devolvió una respuesta no válida. Inténtalo más tarde.',
  integration_network_error: 'No se pudo conectar con el servicio. Revisa tu conexión e inténtalo de nuevo.',
  integration_not_configured: 'Este servicio todavía no está configurado.',
  integration_unauthorized: 'La autorización del servicio no es válida o caducó. Vuelve a conectarte.',

  // Input validation and links.
  invalid_api_key: 'La clave API no es válida. Revísala e inténtalo de nuevo.',
  invalid_approval: 'Debes especificar un estado de aprobación válido.',
  invalid_body: 'Los datos enviados no son válidos.',
  invalid_callback_url: 'La dirección de retorno debe ser una URL http o https válida.',
  invalid_card_link: 'El enlace de esta tarjeta no es válido.',
  invalid_catalog_sort: 'Criterio de orden no válido.',
  invalid_download_format: 'Formato de descarga no compatible. Solo se admiten MKV o MP4.',
  invalid_episode: 'Número de episodio no válido.',
  invalid_episode_coordinates: 'Temporada o episodio no válidos.',
  invalid_episode_number: 'Número de episodio no válido.',
  invalid_favorites_sort: 'Criterio de orden de favoritos no válido.',
  invalid_file_path: 'Ruta de archivo no válida.',
  invalid_language: 'El idioma de interfaz seleccionado no es compatible.',
  invalid_link: 'El enlace de reproducción no es válido. Reinicia la reproducción.',
  invalid_list_id: 'ID de lista no válido.',
  invalid_list_name: 'El nombre de la lista debe tener entre 1 y 120 caracteres.',
  invalid_manifest_url:
    'URL de manifiesto no válida. Solo se acepta https; para usar http, el host debe estar en MANIFEST_HOST_ALLOWLIST.',
  invalid_media_id: 'ID de título no válido.',
  invalid_media_record: 'Registro de título no válido.',
  invalid_media_type: 'Tipo de contenido no válido.',
  invalid_provider: 'Servicio no válido. Solo se admiten Trakt, SIMKL o MDBList.',
  invalid_provider_id: 'ID de proveedor no válido.',
  invalid_redirect_uri: 'La dirección de retorno (Redirect URI) no es válida.',
  invalid_season: 'Número de temporada no válido.',
  invalid_season_or_episode: 'Temporada o episodio no válidos.',
  invalid_source_id: 'ID de fuente no válido. Actualiza la lista de fuentes.',
  invalid_source_request: 'Solicitud de fuente no válida.',
  invalid_subtitle_link: 'El enlace de subtítulos no es válido. Recarga la página e inténtalo de nuevo.',
  invalid_track_choice: 'No se pudo leer la elección de audio o subtítulos enviada.',
  invalid_track_language: 'El idioma de audio o subtítulos seleccionado no es compatible.',
  invalid_watch_action: 'Acción de visto no válida.',
  legacy_media_unavailable: 'Este registro pertenece a un archivo anterior y ya no se puede abrir.',
  link_expired: 'El enlace caducó. Reinicia la reproducción.',
  link_forbidden: 'No tienes permiso para acceder a este enlace.',
  list_not_found: 'No se encontró la lista.',

  // Admin: manifest management.
  manifest_create_failed: 'No se pudo agregar el manifiesto. Inténtalo de nuevo.',
  manifest_delete_failed: 'No se pudo eliminar el manifiesto. Inténtalo de nuevo.',
  manifest_exists: 'Esta URL de manifiesto ya está agregada.',
  manifest_not_found: 'No se encontró el manifiesto.',
  manifest_sync_failed: 'No se pudo sincronizar el manifiesto. Comprueba la URL e inténtalo de nuevo.',
  manifest_update_failed: 'No se pudo actualizar el manifiesto. Inténtalo de nuevo.',
  manifest_url_check_failed: 'No se pudo verificar la URL del manifiesto. Inténtalo de nuevo.',
  manifest_url_required: 'La URL del manifiesto no puede estar vacía.',
  manifests_not_configured: 'El servicio de manifiestos no está configurado.',

  // Media, sync matching and playback.
  media_not_found: 'No se encontró este título.',
  media_type_mismatch: 'El tipo de contenido no coincide con el ID del título.',
  missing_access_token: 'El servicio devolvió un access token vacío. Intenta conectarte de nuevo.',
  missing_playlist: 'El proveedor no devolvió ninguna lista de reproducción. Prueba con otra fuente.',
  missing_tmdb_episode_mapping: 'No se encontró la correspondencia del episodio en TMDB.',
  missing_tmdb_id: 'No se encontró el ID de TMDB.',
  movie_episode_forbidden: 'No se puede especificar temporada ni episodio para una película.',
  negative_progress: 'El tiempo de reproducción no puede ser negativo.',
  not_live_channel: 'Esta tarjeta no corresponde a un canal de TV en vivo.',
  oidc_account_not_found: 'No se encontró la cuenta de Casdoor.',
  playback_not_configured: 'El servicio de reproducción no está configurado actualmente.',
  playback_request_rejected: 'Se rechazó la solicitud de reproducción para este título. Prueba con otra fuente.',
  playback_session_not_found: 'La sesión de reproducción terminó. Reinicia la reproducción.',
  playback_start_failed: 'No se pudo iniciar la reproducción. Prueba elegir otra fuente.',
  playlist_fetch_failed: 'No se pudo obtener la transmisión. Prueba con otra fuente.',
  playlist_not_found: 'No se encontró la transmisión. Reinicia la reproducción.',
  playlist_prepare_failed: 'No se pudo preparar la transmisión. Inténtalo de nuevo.',
  playlist_read_failed: 'No se pudo leer la transmisión. Inténtalo de nuevo.',
  positive_episode_required: 'Los números de temporada y episodio deben ser mayores que cero.',

  // Providers and rate limiting.
  provider_cut_off: 'El proveedor excedió el límite de tiempo.',
  provider_failed: 'El proveedor no pudo devolver fuentes.',
  provider_load_failed: 'No se pudo cargar el paquete del proveedor.',
  provider_not_configured: 'El servicio de proveedores no está configurado.',
  provider_not_found: 'No se encontró el proveedor.',
  provider_timeout: 'El proveedor no respondió a tiempo.',
  provider_unavailable: 'El servicio de proveedores no está disponible ahora mismo. Inténtalo en unos minutos.',
  provider_update_failed: 'No se pudo actualizar el estado del proveedor. Inténtalo de nuevo.',
  push_not_found: 'El elemento no se encontró en el servicio conectado.',
  // Returned both with and without `retry_after`, so it must not interpolate it.
  rate_limited: 'Demasiadas solicitudes en poco tiempo. Espera un momento e inténtalo de nuevo.',

  // Integration redirect and sync warnings.
  redirect_host_required: 'Se necesita el host del servidor para construir la dirección de retorno.',
  redirect_mismatch: 'La dirección de retorno debe coincidir con este servidor y la ruta {path}.',
  refresh_credentials_required: 'Faltan los datos para renovar la sesión. Vuelve a conectar el servicio.',
  // {bucket} is a raw sync bucket name such as "watchlist", "movies", "shows" or "anime".
  removals_id_fetch_failed: '{bucket}: se omitieron las eliminaciones porque no se pudo obtener la lista de ID.',
  removals_incomplete_pagination: '{bucket}: se omitieron las eliminaciones porque las páginas llegaron incompletas.',
  removals_invalid_page_count: '{bucket}: se omitieron las eliminaciones por un recuento de páginas no válido.',
  removals_invalid_simkl_id: '{bucket}: se omitieron las eliminaciones por un ID de SIMKL no válido.',
  removals_page_cap_reached: '{bucket}: se omitieron las eliminaciones al alcanzar el límite de páginas.',
  removals_page_fetch_failed: '{bucket}: se omitieron las eliminaciones porque no se pudieron obtener las páginas de la lista.',

  // Server state, SIMKL specifics, sources and subtitles.
  request_failed: 'No se pudo completar la solicitud. Inténtalo de nuevo.',
  self_revocation_forbidden: 'No puedes revocar la aprobación de tu propia cuenta.',
  server_busy: 'El servidor está ocupado ahora mismo. Inténtalo de nuevo en breve.',
  server_shutdown: 'El servidor se está reiniciando. Inténtalo más tarde.',
  session_check_failed: 'No se pudo verificar tu sesión. Recarga la página e inténtalo de nuevo.',
  simkl_episode_fallback: plural({
    one: '{count} episodio se asoció con la numeración de SIMKL porque no se encontró correspondencia en TMDB.',
    many: '{count} episodios se asociaron con la numeración de SIMKL porque no se encontró correspondencia en TMDB.',
    other: '{count} episodios se asociaron con la numeración de SIMKL porque no se encontró correspondencia en TMDB.',
  }),
  simkl_history_removal_blocked: 'SIMKL: un título con historial de reproducción no se puede quitar solo de la lista.',
  source_gone: 'Esta fuente ya no está disponible. Actualiza la lista de fuentes.',
  source_request_rejected: 'Se rechazó la solicitud de fuentes para este título.',
  source_resolution_failed: 'No se pudo abrir la fuente. Prueba elegir otra.',
  source_stale: 'Esta fuente quedó desactualizada. Actualiza la lista de fuentes.',
  source_timeout: 'La fuente no respondió a tiempo. Inténtalo de nuevo o elige otra.',
  source_url_forbidden: 'No se pudo abrir la dirección de esta fuente por motivos de seguridad.',
  sources_unavailable: 'Las fuentes no están disponibles ahora mismo. Inténtalo de nuevo.',
  stream_endpoint_retired: 'Esta dirección de emisión ya no está en uso.',
  stream_file_not_found: 'No se encontró el archivo de video. Reinicia la reproducción.',
  subtitle_download_failed: 'No se pudieron descargar los subtítulos. Prueba elegir otros.',
  subtitle_link_expired: 'El enlace de subtítulos caducó. Recarga la página e inténtalo de nuevo.',
  subtitle_not_found: 'No se encontraron los subtítulos. Recarga la página e inténtalo de nuevo.',

  // Sync cooldown, lists, tokens and misc.
  sync_cooldown: 'Espera {retry_after} s para sincronizar de nuevo.',
  sync_start_failed: 'No se pudo iniciar la sincronización. Inténtalo de nuevo.',
  sync_warning: 'Se produjo un aviso durante la sincronización.',
  system_list_protected: 'Las listas integradas no se pueden eliminar.',
  token_creation_failed: 'No se pudo generar la autorización de reproducción. Recarga la página e inténtalo de nuevo.',
  too_many_source_requests: 'Hay demasiadas búsquedas de fuentes simultáneas para este título. Espera un momento e inténtalo de nuevo.',
  tracking_unavailable: 'El servicio de historial no está disponible ahora mismo. Inténtalo más tarde.',
  unknown_genre: 'Género desconocido: {genres}.',
  unmatched: 'No se encontró coincidencia en el archivo.',
  unsupported_device_provider: 'La conexión por código de dispositivo solo es compatible con Trakt y SIMKL.',
  unsupported_integration: 'Esta acción solo es compatible con Trakt y SIMKL.',
  unsupported_media_type: 'Formato de solicitud no compatible (debe ser application/json).',
  unsupported_oauth_provider: 'La conexión OAuth solo es compatible con Trakt y SIMKL.',
  upstream_unavailable: 'La fuente de video no está disponible ahora mismo. Prueba elegir otra.',
} as const
