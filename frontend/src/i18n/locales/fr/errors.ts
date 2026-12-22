import { plural } from '../../message'

export default {
  generic: 'Une erreur est survenue. Réessaie.',

  // Integration OAuth callbacks (Trakt, SIMKL).
  oauth_exchange_failed: 'Impossible de finaliser la validation de connexion. Essaie de te reconnecter.',
  invalid_or_expired_state: 'La demande d’autorisation est invalide ou a expiré. Relance la connexion.',
  missing_code_or_state: 'Des informations d’autorisation sont manquantes. Relance la connexion.',
  oauth_failed: 'Impossible de terminer la connexion au service. Réessaie.',

  // Account, session and admin access.
  account_check_failed: 'Impossible de vérifier ton compte pour le moment. Réessaie un peu plus tard.',
  account_not_found: 'Compte introuvable.',
  accounts_load_failed: 'Impossible de charger la liste des comptes. Réessaie.',
  addon_unresolved: 'Ce titre est introuvable dans le catalogue TMDB.',
  admin_check_failed: 'Impossible de vérifier les droits administrateur pour le moment. Réessaie un peu plus tard.',
  admin_request_rejected: 'La requête d’administration n’a pas passé le contrôle de sécurité.',
  admin_required: 'Des droits administrateur sont requis pour cette action.',
  already_favorite: 'Ce titre est déjà dans tes favoris.',
  api_key_required: 'Saisis ta clé API pour continuer.',
  application_membership_required:
    'Ton compte Trakt n’est pas ajouté à cette application. Demande à son propriétaire de t’ajouter à la liste Members.',
  approval_required: 'Ton compte n’est pas encore approuvé. Une validation administrateur est nécessaire pour continuer.',
  approval_update_failed: 'Impossible de mettre à jour le statut d’approbation. Réessaie.',
  authentication_required: 'Tu dois te connecter pour effectuer cette action.',

  // Request body parsing.
  body_read_failed: 'Impossible de lire les données de la requête. Réessaie.',
  body_too_large: 'Les données envoyées sont trop volumineuses (1\u00a0Mo maximum).',

  // Admin: provider bundle loading in the sidecar.
  bundle_hash_changed:
    'Paquet non chargé car son empreinte (hash) a changé. Si tu fais confiance à la source, approuve la nouvelle empreinte.',
  bundle_download_failed: 'Impossible de télécharger le paquet du fournisseur.',
  invalid_bundle_filename: 'Nom de fichier du paquet fournisseur invalide.',
  missing_stream_export: 'Le paquet du fournisseur ne contient pas d’export getStreams utilisable.',

  // Catalogue and live TV.
  catalog_not_configured: 'Le service de catalogue n’est pas configuré.',
  catalog_not_found: 'Catalogue introuvable.',
  catalog_timeout: 'Le catalogue ne répond pas pour le moment. Réessaie un peu plus tard.',
  catalog_unavailable: 'Le service de catalogue est inaccessible pour le moment. Réessaie un peu plus tard.',
  catalog_update_failed: 'Impossible de mettre à jour le réglage du catalogue. Réessaie.',
  channel_resolution_failed: 'Impossible de résoudre le flux de cette chaîne pour le moment. Réessaie.',
  channel_timeout: 'La chaîne en direct n’a pas répondu à temps. Réessaie.',

  // Integration credentials and device auth.
  client_credentials_required: 'Le Client ID et le Client Secret sont tous deux requis.',
  client_id_required: 'Le Client ID est requis.',
  database_error: 'Problème temporaire de base de données. Réessaie.',
  database_unavailable: 'La base de données est inaccessible pour le moment.',
  device_code_required: 'Un code d’appareil est nécessaire pour vérifier la connexion.',
  device_credentials_required: 'Le Client ID et le code d’appareil sont nécessaires pour la vérification.',

  // Downloads, episodes, favourites and genres.
  download_start_failed: 'Impossible de lancer le téléchargement. Essaie une autre source ou un autre format.',
  episode_pair_required: 'Indique à la fois la saison et l’épisode.',
  episode_unavailable: 'Épisode introuvable ou pas encore diffusé.',
  favorite_not_found: 'Ce titre ne figure pas dans tes favoris.',
  genre_not_found: 'Genre introuvable.',
  genre_type_mismatch: 'Le genre «\u00a0{genres}\u00a0» n’existe pas dans la catégorie «\u00a0{type}\u00a0».',

  // Admin: manifest hash reset.
  hash_reset_failed: 'Impossible de réinitialiser les empreintes du paquet. Réessaie.',

  // Connected services (Trakt, SIMKL, MDBList).
  integration_failed: 'Impossible de communiquer avec le service connecté. Réessaie un peu plus tard.',
  integration_http_error: 'Le service connecté a renvoyé une erreur (HTTP {status}). Réessaie un peu plus tard.',
  integration_inactive: 'Ce service n’est pas connecté ou est désactivé.',
  integration_invalid_response: 'Le service connecté a renvoyé une réponse invalide. Réessaie un peu plus tard.',
  integration_network_error: 'Impossible de joindre le service connecté. Vérifie ta connexion et réessaie.',
  integration_not_configured: 'Ce service n’est pas encore configuré.',
  integration_unauthorized: 'L’autorisation du service est invalide ou a expiré. Reconnecte-toi.',

  // Input validation and links.
  invalid_api_key: 'Clé API invalide. Vérifie-la et réessaie.',
  invalid_approval: 'Statut d’approbation invalide.',
  invalid_body: 'Les données envoyées sont invalides.',
  invalid_callback_url: 'Le Callback URI doit être une adresse http ou https valide.',
  invalid_card_link: 'Ce lien de carte est invalide.',
  invalid_catalog_sort: 'Option de tri invalide.',
  invalid_download_format: 'Format de téléchargement non pris en charge. Seuls MKV et MP4 sont acceptés.',
  invalid_episode: 'Numéro d’épisode invalide.',
  invalid_episode_coordinates: 'Numéro de saison ou d’épisode invalide.',
  invalid_episode_number: 'Numéro d’épisode invalide.',
  invalid_favorites_sort: 'Option de tri des favoris invalide.',
  invalid_file_path: 'Chemin de fichier invalide.',
  invalid_language: 'La langue d’interface choisie n’est pas prise en charge.',
  invalid_link: 'Lien de lecture invalide. Relance la lecture.',
  invalid_list_id: 'Identifiant de liste invalide.',
  invalid_list_name: 'Le nom de la liste doit contenir entre 1 et 120\u00a0caractères.',
  invalid_manifest_url:
    'Adresse de manifeste invalide. Seul https est accepté\u202f; pour http, l’hôte doit figurer dans MANIFEST_HOST_ALLOWLIST.',
  invalid_media_id: 'Identifiant de titre invalide.',
  invalid_media_record: 'Enregistrement du titre invalide.',
  invalid_media_type: 'Type de contenu invalide.',
  invalid_provider: 'Service invalide. Seuls Trakt, SIMKL et MDBList sont pris en charge.',
  invalid_provider_id: 'Identifiant de fournisseur invalide.',
  invalid_redirect_uri: 'Redirect URI invalide.',
  invalid_season: 'Numéro de saison invalide.',
  invalid_season_or_episode: 'Numéro de saison ou d’épisode invalide.',
  invalid_source_id: 'Identifiant de source invalide. Actualise la liste des sources.',
  invalid_source_request: 'Requête de source invalide.',
  invalid_subtitle_link: 'Lien de sous-titres invalide. Actualise la page et réessaie.',
  invalid_track_choice: 'Impossible de lire le choix audio ou de sous-titres envoyé.',
  invalid_track_language: 'La langue audio ou de sous-titres choisie n’est pas prise en charge.',
  invalid_watch_action: 'Action invalide pour le statut «\u00a0Vu\u00a0».',
  legacy_media_unavailable: 'Cette entrée provient de l’ancienne archive et ne peut plus être ouverte.',
  link_expired: 'Le lien a expiré. Relance la lecture.',
  link_forbidden: 'Tu n’as pas accès à ce lien.',
  list_not_found: 'Liste introuvable.',

  // Admin: manifest management.
  manifest_create_failed: 'Impossible d’ajouter le manifeste. Réessaie.',
  manifest_delete_failed: 'Impossible de supprimer le manifeste. Réessaie.',
  manifest_exists: 'Cette adresse de manifeste est déjà enregistrée.',
  manifest_not_found: 'Manifeste introuvable.',
  manifest_sync_failed: 'Impossible de synchroniser le manifeste. Vérifie l’adresse et réessaie.',
  manifest_update_failed: 'Impossible de mettre à jour le manifeste. Réessaie.',
  manifest_url_check_failed: 'Impossible de vérifier l’adresse du manifeste. Réessaie.',
  manifest_url_required: 'L’adresse du manifeste ne peut pas être vide.',
  manifests_not_configured: 'Le service de manifestes n’est pas configuré.',

  // Media, sync matching and playback.
  media_not_found: 'Ce titre est introuvable.',
  media_type_mismatch: 'Le type de contenu ne correspond pas à l’identifiant du titre.',
  missing_access_token: 'Le service a renvoyé un jeton d’accès vide. Essaie de te reconnecter.',
  missing_playlist: 'Le fournisseur n’a renvoyé aucune liste de lecture. Essaie une autre source.',
  missing_tmdb_episode_mapping: 'Aucune correspondance d’épisode trouvée sur TMDB.',
  missing_tmdb_id: 'Identifiant TMDB introuvable.',
  movie_episode_forbidden: 'Impossible d’indiquer une saison ou un épisode pour un film.',
  negative_progress: 'La position de lecture ne peut pas être négative.',
  not_live_channel: 'Cette carte ne correspond pas à une chaîne TV en direct.',
  oidc_account_not_found: 'Compte Casdoor introuvable.',
  playback_not_configured: 'Le service de lecture n’est pas configuré pour le moment.',
  playback_request_rejected: 'La demande de lecture a été refusée pour ce titre. Essaie une autre source.',
  playback_session_not_found: 'La session de lecture a expiré. Relance la lecture.',
  playback_start_failed: 'Impossible de démarrer la lecture. Essaie de choisir une autre source.',
  playlist_fetch_failed: 'Impossible de récupérer le flux. Essaie une autre source.',
  playlist_not_found: 'Flux introuvable. Relance la lecture.',
  playlist_prepare_failed: 'Impossible de préparer le flux. Réessaie.',
  playlist_read_failed: 'Impossible de lire le flux. Réessaie.',
  positive_episode_required: 'Les numéros de saison et d’épisode doivent être supérieurs à zéro.',

  // Providers and rate limiting.
  provider_cut_off: 'Le fournisseur a dépassé le temps imparti.',
  provider_failed: 'Le fournisseur n’a renvoyé aucune source.',
  provider_load_failed: 'Impossible de charger le paquet du fournisseur.',
  provider_not_configured: 'Le service de fournisseurs n’est pas configuré.',
  provider_not_found: 'Fournisseur introuvable.',
  provider_timeout: 'Le fournisseur n’a pas répondu à temps.',
  provider_unavailable: 'Le service de fournisseurs est inaccessible pour le moment. Réessaie dans quelques minutes.',
  provider_update_failed: 'Impossible de mettre à jour le statut du fournisseur. Réessaie.',
  push_not_found: 'Élément introuvable sur le service connecté.',
  // Returned both with and without `retry_after`, so it must not interpolate it.
  rate_limited: 'Trop de requêtes envoyées en peu de temps. Patiente un instant avant de réessayer.',

  // Integration redirect and sync warnings.
  redirect_host_required: 'L’adresse du serveur est nécessaire pour générer le Redirect URI.',
  redirect_mismatch: 'Le Redirect URI doit correspondre à ce serveur et au chemin {path}.',
  refresh_credentials_required: 'Les informations de renouvellement manquent. Reconnecte le service.',
  removals_id_fetch_failed: '{bucket}\u00a0: suppressions ignorées (impossible de récupérer la liste d’identifiants).',
  removals_incomplete_pagination: '{bucket}\u00a0: suppressions ignorées (pagination incomplète).',
  removals_invalid_page_count: '{bucket}\u00a0: suppressions ignorées (nombre de pages invalide).',
  removals_invalid_simkl_id: '{bucket}\u00a0: suppressions ignorées (identifiant SIMKL invalide).',
  removals_page_cap_reached: '{bucket}\u00a0: suppressions ignorées (limite de pages atteinte).',
  removals_page_fetch_failed: '{bucket}\u00a0: suppressions ignorées (impossible de récupérer les pages de la liste).',

  // Server state, SIMKL specifics, sources and subtitles.
  request_failed: 'Impossible de traiter la requête. Réessaie.',
  self_revocation_forbidden: 'Tu ne peux pas révoquer l’approbation de ton propre compte.',
  server_busy: 'Le serveur est occupé pour le moment. Réessaie dans un instant.',
  server_shutdown: 'Le serveur redémarre. Réessaie un peu plus tard.',
  session_check_failed: 'Impossible de vérifier ta session. Actualise la page et réessaie.',
  simkl_episode_fallback: plural({
    one: '{count}\u00a0épisode associé selon la numérotation SIMKL faute de correspondance TMDB.',
    many: '{count}\u00a0épisodes associés selon la numérotation SIMKL faute de correspondance TMDB.',
    other: '{count}\u00a0épisodes associés selon la numérotation SIMKL faute de correspondance TMDB.',
  }),
  simkl_history_removal_blocked:
    'SIMKL\u00a0: un titre présent dans l’historique ne peut pas être retiré seul de la liste.',
  source_gone: 'Cette source n’est plus disponible. Actualise la liste des sources.',
  source_request_rejected: 'La recherche de sources a été refusée pour ce titre.',
  source_resolution_failed: 'Impossible d’ouvrir cette source. Essaie d’en choisir une autre.',
  source_stale: 'Cette source a expiré. Actualise la liste des sources.',
  source_timeout: 'La source n’a pas répondu à temps. Réessaie ou choisis une autre source.',
  source_url_forbidden: 'L’adresse de cette source ne respecte pas les règles de sécurité et n’a pas pu être ouverte.',
  sources_unavailable: 'Les sources sont indisponibles pour le moment. Réessaie.',
  stream_endpoint_retired: 'Cette adresse de flux n’est plus utilisée.',
  stream_file_not_found: 'Fichier de flux introuvable. Relance la lecture.',
  subtitle_download_failed: 'Impossible de télécharger les sous-titres. Essaie d’en choisir d’autres.',
  subtitle_link_expired: 'Le lien des sous-titres a expiré. Actualise la page et réessaie.',
  subtitle_not_found: 'Sous-titres introuvables. Actualise la page et réessaie.',

  // Sync cooldown, lists, tokens and misc.
  sync_cooldown: 'Attends {retry_after}\u00a0s avant de relancer la synchronisation.',
  sync_start_failed: 'Impossible de lancer la synchronisation. Réessaie.',
  sync_warning: 'Un avertissement est survenu pendant la synchronisation.',
  system_list_protected: 'Les listes intégrées ne peuvent pas être supprimées.',
  token_creation_failed: 'Impossible de créer l’autorisation de lecture. Actualise la page et réessaie.',
  too_many_source_requests: 'Trop de recherches de sources en cours pour ce titre. Patiente un instant avant de réessayer.',
  tracking_unavailable: 'Le service de suivi est inaccessible pour le moment. Réessaie un peu plus tard.',
  unknown_genre: 'Genre inconnu\u00a0: {genres}.',
  unmatched: 'Impossible d’associer cet élément à un titre de l’archive.',
  unsupported_device_provider: 'La connexion par code d’appareil est uniquement prise en charge pour Trakt et SIMKL.',
  unsupported_integration: 'Cette action est uniquement prise en charge pour Trakt et SIMKL.',
  unsupported_media_type: 'Format de requête non pris en charge (application/json requis).',
  unsupported_oauth_provider: 'La connexion OAuth est uniquement prise en charge pour Trakt et SIMKL.',
  upstream_unavailable: 'La source vidéo est inaccessible pour le moment. Essaie d’en choisir une autre.',
} as const
