import { plural } from '../../message'

export default {
  generic: 'Qualcosa è andato storto. Riprova.',

  // Integration OAuth callbacks (Trakt, SIMKL).
  oauth_exchange_failed: 'Impossibile completare la verifica della connessione. Prova a ricollegarti.',
  invalid_or_expired_state: 'Richiesta di autorizzazione non valida o scaduta. Riavvia la connessione.',
  missing_code_or_state: 'Dati di autorizzazione mancanti. Riavvia la connessione.',
  oauth_failed: 'Impossibile completare il collegamento al servizio. Riprova.',

  // Account, session and admin access.
  account_check_failed: 'Impossibile verificare il tuo account al momento. Riprova tra poco.',
  account_not_found: 'Account non trovato.',
  accounts_load_failed: 'Impossibile caricare l’elenco degli account. Riprova.',
  addon_unresolved: 'Questo titolo non è stato trovato nel catalogo TMDB.',
  admin_check_failed: 'Impossibile verificare i permessi di amministratore al momento. Riprova tra poco.',
  admin_request_rejected: 'La richiesta di amministrazione non ha superato il controllo di sicurezza.',
  admin_required: 'Servono i permessi di amministratore per questa azione.',
  already_favorite: 'Questo titolo è già nei tuoi preferiti.',
  api_key_required: 'Inserisci la chiave API per continuare.',
  application_membership_required:
    'Il tuo account Trakt non è abilitato su questa app. Chiedi al proprietario di aggiungerti all’elenco Members.',
  approval_required: 'Il tuo account non è ancora stato approvato. Serve l’approvazione di un amministratore.',
  approval_update_failed: 'Impossibile aggiornare lo stato di approvazione. Riprova.',
  authentication_required: 'Devi accedere per eseguire questa azione.',

  // Request body parsing.
  body_read_failed: 'Impossibile leggere i dati della richiesta. Riprova.',
  body_too_large: 'I dati inviati sono troppo grandi (massimo 1 MB).',

  // Admin: provider bundle loading in the sidecar.
  bundle_hash_changed:
    'Non caricato perché l’hash del pacchetto è cambiato. Se ti fidi della fonte, approva il nuovo hash.',
  bundle_download_failed: 'Impossibile scaricare il pacchetto del provider.',
  invalid_bundle_filename: 'Nome file del pacchetto provider non valido.',
  missing_stream_export: 'Il pacchetto del provider non contiene un export getStreams utilizzabile.',

  // Catalogue and live TV.
  catalog_not_configured: 'Il servizio catalogo non è configurato.',
  catalog_not_found: 'Catalogo non trovato.',
  catalog_timeout: 'Il catalogo non risponde al momento. Riprova tra poco.',
  catalog_unavailable: 'Il servizio catalogo non è raggiungibile al momento. Riprova tra poco.',
  catalog_update_failed: 'Impossibile aggiornare le impostazioni del catalogo. Riprova.',
  channel_resolution_failed: 'Impossibile risolvere il flusso del canale al momento. Riprova.',
  channel_timeout: 'Il canale in diretta non ha risposto in tempo. Riprova.',

  // Integration credentials and device auth.
  client_credentials_required: 'Servono sia Client ID sia Client Secret.',
  client_id_required: 'Il Client ID è obbligatorio.',
  database_error: 'Problema temporaneo del database. Riprova.',
  database_unavailable: 'Il database non è raggiungibile al momento.',
  device_code_required: 'Serve il codice dispositivo per verificare la connessione.',
  device_credentials_required: 'Servono Client ID e codice dispositivo per la verifica.',

  // Downloads, episodes, favourites and genres.
  download_start_failed: 'Impossibile avviare il download. Prova con un’altra fonte o un altro formato.',
  episode_pair_required: 'Indica sia la stagione sia l’episodio.',
  episode_unavailable: 'Episodio non trovato o non ancora trasmesso.',
  favorite_not_found: 'Questo titolo non è presente nei tuoi preferiti.',
  genre_not_found: 'Genere non trovato.',
  genre_type_mismatch: 'Il genere “{genres}” non esiste nella categoria “{type}”.',

  // Admin: manifest hash reset.
  hash_reset_failed: 'Impossibile azzerare gli hash del pacchetto. Riprova.',

  // Connected services (Trakt, SIMKL, MDBList).
  integration_failed: 'Impossibile comunicare con il servizio collegato. Riprova tra poco.',
  integration_http_error: 'Il servizio collegato ha restituito un errore (HTTP {status}). Riprova tra poco.',
  integration_inactive: 'Questo servizio non è collegato o è disattivato.',
  integration_invalid_response: 'Il servizio collegato ha restituito una risposta non valida. Riprova tra poco.',
  integration_network_error: 'Impossibile raggiungere il servizio collegato. Controlla la connessione e riprova.',
  integration_not_configured: 'Questo servizio non è ancora configurato.',
  integration_unauthorized: 'L’autorizzazione del servizio non è valida o è scaduta. Ricollegati.',

  // Input validation and links.
  invalid_api_key: 'Chiave API non valida. Controllala e riprova.',
  invalid_approval: 'Stato di approvazione non valido.',
  invalid_body: 'I dati inviati non sono validi.',
  invalid_callback_url: 'Il Callback URI deve essere un indirizzo http o https valido.',
  invalid_card_link: 'Questo link non è valido.',
  invalid_catalog_sort: 'Opzione di ordinamento non valida.',
  invalid_download_format: 'Formato di download non supportato. Sono ammessi solo MKV e MP4.',
  invalid_episode: 'Numero episodio non valido.',
  invalid_episode_coordinates: 'Stagione o episodio non validi.',
  invalid_episode_number: 'Numero episodio non valido.',
  invalid_favorites_sort: 'Opzione di ordinamento preferiti non valida.',
  invalid_file_path: 'Percorso file non valido.',
  invalid_language: 'La lingua selezionata non è supportata.',
  invalid_link: 'Link di riproduzione non valido. Riavvia il flusso.',
  invalid_list_id: 'ID lista non valido.',
  invalid_list_name: 'Il nome della lista deve contenere da 1 a 120 caratteri.',
  invalid_manifest_url:
    'Indirizzo manifest non valido. È accettato solo https; per http l’host deve essere in MANIFEST_HOST_ALLOWLIST.',
  invalid_media_id: 'ID titolo non valido.',
  invalid_media_record: 'Voce del titolo non valida.',
  invalid_media_type: 'Tipo di contenuto non valido.',
  invalid_provider: 'Servizio non valido. Sono supportati solo Trakt, SIMKL e MDBList.',
  invalid_provider_id: 'ID provider non valido.',
  invalid_redirect_uri: 'Redirect URI non valido.',
  invalid_season: 'Numero stagione non valido.',
  invalid_season_or_episode: 'Stagione o episodio non validi.',
  invalid_source_id: 'ID fonte non valido. Aggiorna l’elenco delle fonti.',
  invalid_source_request: 'Richiesta fonte non valida.',
  invalid_subtitle_link: 'Link sottotitoli non valido. Ricarica la pagina e riprova.',
  invalid_track_choice: 'Impossibile leggere la scelta di audio o sottotitoli inviata.',
  invalid_track_language: 'La lingua audio o sottotitoli selezionata non è supportata.',
  invalid_watch_action: 'Azione non valida per lo stato “Visto”.',
  legacy_media_unavailable: 'Questa voce proviene dal vecchio archivio e non può più essere aperta.',
  link_expired: 'Il link è scaduto. Riavvia la riproduzione.',
  link_forbidden: 'Non hai il permesso di accedere a questo link.',
  list_not_found: 'Lista non trovata.',

  // Admin: manifest management.
  manifest_create_failed: 'Impossibile aggiungere il manifest. Riprova.',
  manifest_delete_failed: 'Impossibile eliminare il manifest. Riprova.',
  manifest_exists: 'Questo indirizzo manifest è già presente.',
  manifest_not_found: 'Manifest non trovato.',
  manifest_sync_failed: 'Impossibile sincronizzare il manifest. Controlla l’indirizzo e riprova.',
  manifest_update_failed: 'Impossibile aggiornare il manifest. Riprova.',
  manifest_url_check_failed: 'Impossibile verificare l’indirizzo del manifest. Riprova.',
  manifest_url_required: 'L’indirizzo del manifest non può essere vuoto.',
  manifests_not_configured: 'Il servizio manifest non è configurato.',

  // Media, sync matching and playback.
  media_not_found: 'Titolo non trovato.',
  media_type_mismatch: 'Il tipo di contenuto non corrisponde all’ID del titolo.',
  missing_access_token: 'Il servizio ha restituito un access token vuoto. Prova a ricollegarti.',
  missing_playlist: 'Il provider non ha restituito alcuna playlist. Prova un’altra fonte.',
  missing_tmdb_episode_mapping: 'Nessuna corrispondenza episodio trovata su TMDB.',
  missing_tmdb_id: 'ID TMDB non trovato.',
  movie_episode_forbidden: 'Non puoi indicare stagione o episodio per un film.',
  negative_progress: 'La posizione di riproduzione non può essere negativa.',
  not_live_channel: 'Questa scheda non corrisponde a un canale TV in diretta.',
  oidc_account_not_found: 'Account Casdoor non trovato.',
  playback_not_configured: 'Il servizio di riproduzione non è configurato al momento.',
  playback_request_rejected: 'Richiesta di riproduzione rifiutata per questo titolo. Prova un’altra fonte.',
  playback_session_not_found: 'La sessione di riproduzione è scaduta. Riavvia il flusso.',
  playback_start_failed: 'Impossibile avviare la riproduzione. Prova a scegliere un’altra fonte.',
  playlist_fetch_failed: 'Impossibile caricare il flusso. Prova un’altra fonte.',
  playlist_not_found: 'Flusso non trovato. Riavvia la riproduzione.',
  playlist_prepare_failed: 'Impossibile preparare il flusso. Riprova.',
  playlist_read_failed: 'Impossibile leggere il flusso. Riprova.',
  positive_episode_required: 'I numeri di stagione ed episodio devono essere maggiori di zero.',

  // Providers and rate limiting.
  provider_cut_off: 'Il provider ha superato il tempo limite.',
  provider_failed: 'Il provider non ha restituito fonti.',
  provider_load_failed: 'Impossibile caricare il pacchetto del provider.',
  provider_not_configured: 'Il servizio provider non è configurato.',
  provider_not_found: 'Provider non trovato.',
  provider_timeout: 'Il provider non ha risposto in tempo.',
  provider_unavailable: 'Il servizio provider non è raggiungibile al momento. Riprova tra qualche minuto.',
  provider_update_failed: 'Impossibile aggiornare lo stato del provider. Riprova.',
  push_not_found: 'Elemento non trovato sul servizio collegato.',
  // Returned both with and without `retry_after`, so it must not interpolate it.
  rate_limited: 'Sono state inviate troppe richieste in poco tempo. Attendi qualche istante e riprova.',

  // Integration redirect and sync warnings.
  redirect_host_required: 'Serve l’indirizzo del server per creare il Redirect URI.',
  redirect_mismatch: 'Il Redirect URI deve corrispondere a questo server e al percorso {path}.',
  refresh_credentials_required: 'Mancano i dati per il rinnovo della sessione. Ricollega il servizio.',
  removals_id_fetch_failed: '{bucket}: rimozioni saltate (impossibile recuperare l’elenco degli ID).',
  removals_incomplete_pagination: '{bucket}: rimozioni saltate (paginazione incompleta).',
  removals_invalid_page_count: '{bucket}: rimozioni saltate (numero di pagine non valido).',
  removals_invalid_simkl_id: '{bucket}: rimozioni saltate (ID SIMKL non valido).',
  removals_page_cap_reached: '{bucket}: rimozioni saltate (limite pagine raggiunto).',
  removals_page_fetch_failed: '{bucket}: rimozioni saltate (impossibile recuperare le pagine della lista).',

  // Server state, SIMKL specifics, sources and subtitles.
  request_failed: 'Impossibile completare la richiesta. Riprova.',
  self_revocation_forbidden: 'Non puoi revocare l’approvazione del tuo stesso account.',
  server_busy: 'Il server è occupato al momento. Riprova tra poco.',
  server_shutdown: 'Il server si sta riavviando. Riprova tra poco.',
  session_check_failed: 'Impossibile verificare la sessione. Ricarica la pagina e riprova.',
  simkl_episode_fallback: plural({
    one: '{count} episodio associato usando la numerazione SIMKL per mancanza di corrispondenza TMDB.',
    many: '{count} episodi associati usando la numerazione SIMKL per mancanza di corrispondenza TMDB.',
    other: '{count} episodi associati usando la numerazione SIMKL per mancanza di corrispondenza TMDB.',
  }),
  simkl_history_removal_blocked:
    'SIMKL: un titolo con cronologia di visione non può essere rimosso da solo dalla lista.',
  source_gone: 'Questa fonte non è più disponibile. Aggiorna l’elenco delle fonti.',
  source_request_rejected: 'La richiesta di fonti per questo titolo è stata rifiutata.',
  source_resolution_failed: 'Impossibile aprire la fonte. Prova a sceglierne un’altra.',
  source_stale: 'Questa fonte è scaduta. Aggiorna l’elenco delle fonti.',
  source_timeout: 'La fonte non ha risposto in tempo. Riprova o scegli un’altra fonte.',
  source_url_forbidden: 'L’indirizzo di questa fonte non rispetta le regole di sicurezza e non può essere aperto.',
  sources_unavailable: 'Le fonti non sono disponibili al momento. Riprova.',
  stream_endpoint_retired: 'Questo indirizzo di streaming non è più in uso.',
  stream_file_not_found: 'File del flusso non trovato. Riavvia la riproduzione.',
  subtitle_download_failed: 'Impossibile scaricare i sottotitoli. Prova a sceglierne altri.',
  subtitle_link_expired: 'Il link dei sottotitoli è scaduto. Ricarica la pagina e riprova.',
  subtitle_not_found: 'Sottotitoli non trovati. Ricarica la pagina e riprova.',

  // Sync cooldown, lists, tokens and misc.
  sync_cooldown: 'Attendi {retry_after} s prima di sincronizzare di nuovo.',
  sync_start_failed: 'Impossibile avviare la sincronizzazione. Riprova.',
  sync_warning: 'Si è verificato un avviso durante la sincronizzazione.',
  system_list_protected: 'Le liste predefinite non possono essere eliminate.',
  token_creation_failed: 'Impossibile creare l’autorizzazione di riproduzione. Ricarica la pagina e riprova.',
  too_many_source_requests: 'Troppe ricerche di fonti in corso per questo titolo. Attendi qualche istante e riprova.',
  tracking_unavailable: 'Il servizio di cronologia non è raggiungibile al momento. Riprova tra poco.',
  unknown_genre: 'Genere sconosciuto: {genres}.',
  unmatched: 'Impossibile associare questo elemento a un titolo in archivio.',
  unsupported_device_provider: 'Il collegamento con codice dispositivo è supportato solo per Trakt e SIMKL.',
  unsupported_integration: 'Questa operazione è supportata solo per Trakt e SIMKL.',
  unsupported_media_type: 'Formato richiesta non supportato (richiesto application/json).',
  unsupported_oauth_provider: 'Il collegamento OAuth è supportato solo per Trakt e SIMKL.',
  upstream_unavailable: 'La fonte video non è raggiungibile al momento. Prova a sceglierne un’altra.',
} as const
