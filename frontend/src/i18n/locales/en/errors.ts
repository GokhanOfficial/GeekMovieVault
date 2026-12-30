import { plural } from '../../message'

export default {
  generic: 'Something went wrong. Try again.',

  // Integration OAuth callbacks (Trakt, SIMKL).
  oauth_exchange_failed: 'Couldn’t verify the connection. Try connecting again.',
  invalid_or_expired_state: 'This authorization request is invalid or expired. Start connecting again.',
  missing_code_or_state: 'Authorization details were missing. Start connecting again.',
  oauth_failed: 'Couldn’t finish connecting the service. Try again.',

  // Account, session and admin access.
  account_check_failed: 'Couldn’t check your account status right now. Try again in a moment.',
  account_not_found: 'Account not found.',
  accounts_load_failed: 'Couldn’t load accounts. Try again.',
  addon_unresolved: 'This title wasn’t found in the TMDB catalog.',
  admin_required: 'Admin access is required for this action.',
  already_favorite: 'This title is already in your favorites.',
  api_key_required: 'Enter your API key to continue.',
  application_membership_required:
    'Your Trakt account isn’t listed on this app. Ask the app owner to add you to its Members list.',
  approval_required: 'Your account hasn’t been approved yet. Admin approval is required to continue.',
  approval_update_failed: 'Couldn’t update approval status. Try again.',
  authentication_required: 'Sign in to do that.',

  // Request body parsing.
  body_read_failed: 'Couldn’t read the request data. Try again.',
  body_too_large: 'The submitted data is too large (1 MB max).',

  // Admin: provider bundle loading in the sidecar.
  bundle_hash_changed: 'Not loaded because the bundle hash changed. Approve the new hash if you trust the source.',
  bundle_download_failed: 'Couldn’t download the provider bundle.',
  invalid_bundle_filename: 'Invalid provider bundle filename.',
  missing_stream_export: 'Provider bundle doesn’t export a usable getStreams function.',

  // Catalog and live TV.
  catalog_not_configured: 'Catalog service isn’t configured.',
  catalog_not_found: 'Catalog not found.',
  catalog_timeout: 'The catalog isn’t responding right now. Try again in a moment.',
  catalog_unavailable: 'The catalog service isn’t reachable right now. Try again in a moment.',
  catalog_update_failed: 'Couldn’t update the catalog setting. Try again.',
  channel_resolution_failed: 'Couldn’t resolve this live channel right now. Try again.',
  channel_timeout: 'The live channel didn’t respond in time. Try again.',

  // Integration credentials and device auth.
  client_credentials_required: 'Both Client ID and Client Secret are required.',
  client_id_required: 'Client ID is required.',
  database_error: 'Temporary database error. Try again.',
  database_unavailable: 'The database isn’t available right now.',
  device_code_required: 'A device code is required to verify the connection.',
  device_credentials_required: 'Both Client ID and a device code are required for device authorization.',

  // A page of another site sent the request.
  cross_origin_rejected: 'Request rejected because it came from another site.',

  // Downloads, episodes, favorites and genres.
  download_subtitle_failed: 'Couldn’t add the selected external subtitles to the file.',
  download_start_failed: 'Couldn’t start the download. Try another source or format.',
  episode_pair_required: 'Select both a season and an episode.',
  episode_unavailable: 'Episode not found or hasn’t aired yet.',
  favorite_not_found: 'This title isn’t in your favorites.',
  genre_not_found: 'Genre not found.',
  genre_type_mismatch: '“{genres}” isn’t available under “{type}”.',

  // Admin: manifest hash reset.
  hash_reset_failed: 'Couldn’t reset bundle hashes. Try again.',

  // Connected services (Trakt, SIMKL, MDBList).
  integration_failed: 'Couldn’t reach the connected service. Try again in a moment.',
  integration_http_error: 'The connected service returned an error (HTTP {status}). Try again in a moment.',
  integration_inactive: 'This service isn’t connected or is paused.',
  integration_invalid_response: 'Received an invalid response from the connected service. Try again in a moment.',
  integration_network_error: 'Couldn’t reach the connected service. Check your connection and try again.',
  integration_not_configured: 'This service isn’t configured yet.',
  integration_unauthorized: 'Service authorization is invalid or expired. Reconnect your account.',

  // Input validation and links.
  invalid_api_key: 'Invalid API key. Check it and try again.',
  invalid_approval: 'Specify a valid approval status.',
  invalid_body: 'The submitted data isn’t valid.',
  invalid_callback_url: 'Callback URI must be a valid http or https address.',
  invalid_card_link: 'This card link isn’t valid.',
  invalid_catalog_sort: 'Invalid sort option.',
  invalid_download_format: 'Unsupported download format. Choose MKV or MP4.',
  invalid_episode: 'Invalid episode number.',
  invalid_episode_coordinates: 'Invalid season or episode.',
  invalid_episode_number: 'Invalid episode number.',
  invalid_favorites_sort: 'Invalid favorites sort option.',
  invalid_file_path: 'Invalid file path.',
  invalid_language: 'The selected interface language isn’t supported.',
  invalid_link: 'This stream link isn’t valid. Start playback again.',
  invalid_list_id: 'Invalid list ID.',
  invalid_list_name: 'List name must be between 1 and 120 characters.',
  invalid_manifest_url:
    'Invalid manifest URL. Only https is accepted; http requires the host to be in MANIFEST_HOST_ALLOWLIST.',
  invalid_media_id: 'Invalid title ID.',
  invalid_media_record: 'Invalid title record.',
  invalid_media_type: 'Invalid media type.',
  invalid_provider: 'Invalid service. Only Trakt, SIMKL, and MDBList are supported.',
  invalid_provider_id: 'Invalid provider ID.',
  invalid_redirect_uri: 'Invalid Redirect URI.',
  invalid_season: 'Invalid season number.',
  invalid_season_or_episode: 'Invalid season or episode.',
  invalid_source_id: 'Invalid source ID. Refresh the source list.',
  invalid_source_request: 'Invalid source request.',
  invalid_subtitle_link: 'Invalid subtitle link. Refresh the page and try again.',
  invalid_track_choice: 'Couldn’t read the submitted audio or subtitle selection.',
  invalid_track_language: 'The selected audio or subtitle language isn’t supported.',
  invalid_watch_action: 'Invalid watched action.',
  legacy_media_unavailable: 'This entry is from an older archive and can no longer be opened.',
  link_expired: 'This link has expired. Start playback again.',
  link_forbidden: 'You don’t have access to this link.',
  list_not_found: 'List not found.',

  // Admin: manifest management.
  manifest_create_failed: 'Couldn’t add the manifest. Try again.',
  manifest_delete_failed: 'Couldn’t delete the manifest. Try again.',
  manifest_exists: 'This manifest URL is already added.',
  manifest_not_found: 'Manifest not found.',
  manifest_sync_failed: 'Couldn’t sync the manifest. Check the URL and try again.',
  manifest_update_failed: 'Couldn’t update the manifest. Try again.',
  manifest_url_check_failed: 'Couldn’t verify the manifest URL. Try again.',
  manifest_url_required: 'Manifest URL can’t be empty.',
  manifests_not_configured: 'Manifest service isn’t configured.',

  // Media, sync matching and playback.
  media_not_found: 'Title not found.',
  media_type_mismatch: 'Media type doesn’t match the title ID.',
  missing_access_token: 'The service returned an empty access token. Try reconnecting.',
  missing_playlist: 'The provider didn’t return a stream playlist. Try another source.',
  missing_tmdb_episode_mapping: 'No TMDB episode mapping found.',
  missing_tmdb_id: 'TMDB ID not found.',
  movie_episode_forbidden: 'Movies don’t have seasons or episodes.',
  negative_progress: 'Watch progress can’t be negative.',
  not_live_channel: 'This card isn’t a live TV channel.',
  playback_not_configured: 'Playback service isn’t configured right now.',
  playback_request_rejected: 'Playback request was rejected for this title. Try another source.',
  playback_session_not_found: 'Your playback session ended. Start playback again.',
  playback_start_failed: 'Couldn’t start playback. Try another source.',
  playlist_fetch_failed: 'Couldn’t fetch the stream. Try another source.',
  playlist_not_found: 'Stream not found. Start playback again.',
  playlist_prepare_failed: 'Couldn’t prepare the stream. Try again.',
  playlist_read_failed: 'Couldn’t read the stream. Try again.',
  positive_episode_required: 'Season and episode numbers must be greater than zero.',

  // Providers and rate limiting.
  provider_cut_off: 'Provider hit the time limit.',
  provider_failed: 'Provider failed to return sources.',
  provider_load_failed: 'Couldn’t load the provider bundle.',
  provider_not_configured: 'Provider service isn’t configured.',
  provider_not_found: 'Provider not found.',
  provider_timeout: 'Provider didn’t respond in time.',
  provider_unavailable: 'The provider service isn’t reachable right now. Try again in a few minutes.',
  provider_update_failed: 'Couldn’t update provider status. Try again.',
  push_not_found: 'Item wasn’t found on the connected service.',
  // Returned both with and without `retry_after`, so never interpolate `{retry_after}`.
  rate_limited: 'Too many requests in a short time. Wait a moment and try again.',

  // Integration redirect and sync warnings.
  redirect_host_required: 'A server host is required to build the Callback URI.',
  redirect_mismatch: 'Redirect URI must match this server and the {path} path.',
  refresh_credentials_required: 'Missing session refresh details. Reconnect the service.',
  removals_id_fetch_failed: '{bucket}: skipped removals because the ID list couldn’t be fetched.',
  removals_incomplete_pagination: '{bucket}: skipped removals because not all pages were fetched.',
  removals_invalid_page_count: '{bucket}: skipped removals due to an invalid page count.',
  removals_invalid_simkl_id: '{bucket}: skipped removals due to an invalid SIMKL ID.',
  removals_page_cap_reached: '{bucket}: skipped removals because the page limit was reached.',
  removals_page_fetch_failed: '{bucket}: skipped removals because list pages couldn’t be fetched.',

  // Server state, SIMKL specifics, sources and subtitles.
  request_failed: 'Request failed. Try again.',
  self_revocation_forbidden: 'You can’t revoke approval on your own account.',
  server_busy: 'The server is busy right now. Try again shortly.',
  server_shutdown: 'The server is restarting. Try again in a moment.',
  second_factor_required: 'Complete the second verification step to continue.',
  session_check_failed: 'Couldn’t verify your session. Refresh the page and try again.',
  simkl_episode_fallback: plural({
    one: '{count} episode was matched using SIMKL numbering because no TMDB mapping was found.',
    other: '{count} episodes were matched using SIMKL numbering because no TMDB mapping was found.',
  }),
  simkl_history_removal_blocked: 'SIMKL: titles with watch history can’t be removed from a list on their own.',
  source_gone: 'This source is no longer available. Refresh the source list.',
  source_request_rejected: 'Source request was rejected for this title.',
  source_resolution_failed: 'Couldn’t open this source. Try picking another one.',
  source_stale: 'This source is out of date. Refresh the source list.',
  source_timeout: 'This source didn’t respond in time. Try again or pick another one.',
  source_url_forbidden: 'This source URL was blocked by security rules.',
  sources_unavailable: 'Sources aren’t available right now. Try again.',
  stream_file_not_found: 'Stream file not found. Start playback again.',
  subtitle_download_failed: 'Couldn’t download the subtitle. Try another one.',
  subtitle_link_expired: 'This subtitle link has expired. Refresh the page and try again.',
  subtitle_not_found: 'Subtitle not found. Refresh the page and try again.',

  // Sync cooldown, lists, tokens and misc.
  sync_cooldown: 'Wait {retry_after} s before syncing again.',
  sync_start_failed: 'Couldn’t start sync. Try again.',
  sync_warning: 'A warning occurred during sync.',
  system_list_protected: 'Built-in lists can’t be deleted.',
  token_creation_failed: 'Couldn’t create a playback token. Refresh the page and try again.',
  too_many_source_requests: 'Too many source searches are running for this title. Wait a moment and try again.',
  tracking_unavailable: 'The watch history service isn’t reachable right now. Try again in a moment.',
  unknown_genre: 'Unknown genre: {genres}.',
  unmatched: 'Couldn’t match with a title in the archive.',
  unsupported_device_provider: 'Device code sign-in is only supported for Trakt and SIMKL.',
  unsupported_integration: 'This action is only supported for Trakt and SIMKL.',
  unsupported_media_type: 'Unsupported request format (must be application/json).',
  unsupported_oauth_provider: 'OAuth sign-in is only supported for Trakt and SIMKL.',
  upstream_unavailable: 'This video source isn’t reachable right now. Try another source.',
} as const
