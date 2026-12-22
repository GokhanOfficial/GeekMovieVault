/**
 * One entry per backend error `code` (backend/internal/httputil/codes.go).
 */
import { plural } from '../../message'

export default {
  generic: 'Algo deu errado. Tente novamente.',

  // Integration OAuth callbacks (Trakt, SIMKL).
  oauth_exchange_failed: 'Não foi possível concluir a verificação da conexão. Tente conectar novamente.',
  invalid_or_expired_state: 'A solicitação de autorização é inválida ou expirou. Inicie a conexão novamente.',
  missing_code_or_state: 'Faltam dados de autorização. Inicie a conexão novamente.',
  oauth_failed: 'Não foi possível concluir a conexão com o serviço. Tente novamente.',

  // Account, session and admin access.
  account_check_failed: 'Não foi possível verificar o status da sua conta agora. Tente novamente em instantes.',
  account_not_found: 'Conta não encontrada.',
  accounts_load_failed: 'Não foi possível carregar a lista de contas. Tente novamente.',
  addon_unresolved: 'Este título não foi encontrado no catálogo do TMDB.',
  admin_check_failed: 'Não foi possível verificar a permissão de administrador agora. Tente novamente em instantes.',
  admin_request_rejected: 'A solicitação administrativa não passou na verificação de segurança.',
  admin_required: 'Esta ação exige permissão de administrador.',
  already_favorite: 'Este título já está nos seus favoritos.',
  api_key_required: 'Informe sua chave de API para continuar.',
  application_membership_required:
    'Sua conta do Trakt não está adicionada a este app. Peça ao responsável para incluir você na lista Members.',
  approval_required: 'Sua conta ainda não foi aprovada. É preciso aprovação de um administrador para continuar.',
  approval_update_failed: 'Não foi possível atualizar o status de aprovação. Tente novamente.',
  authentication_required: 'Você precisa entrar para fazer isso.',

  // Request body parsing.
  body_read_failed: 'Não foi possível ler os dados da solicitação. Tente novamente.',
  body_too_large: 'Os dados enviados são grandes demais (máximo de 1 MB).',

  // Admin: provider bundle loading in the sidecar.
  bundle_hash_changed: 'Não carregado porque o hash do pacote mudou. Se você confia na fonte, aprove o novo hash.',
  bundle_download_failed: 'Não foi possível baixar o pacote do provedor.',
  invalid_bundle_filename: 'Nome de arquivo inválido para o pacote do provedor.',
  missing_stream_export: 'O pacote do provedor não exporta uma função getStreams utilizável.',

  // Catalogue and live TV.
  catalog_not_configured: 'O serviço de catálogo não está configurado.',
  catalog_not_found: 'Catálogo não encontrado.',
  catalog_timeout: 'O catálogo não está respondendo agora. Tente novamente em instantes.',
  catalog_unavailable: 'O serviço de catálogo está indisponível agora. Tente novamente em instantes.',
  catalog_update_failed: 'Não foi possível atualizar a configuração do catálogo. Tente novamente.',
  channel_resolution_failed: 'Não foi possível resolver a transmissão deste canal ao vivo agora. Tente novamente.',
  channel_timeout: 'O canal ao vivo não respondeu a tempo. Tente novamente.',

  // Integration credentials and device auth.
  client_credentials_required: 'Client ID e Client Secret são obrigatórios juntos.',
  client_id_required: 'Client ID é obrigatório.',
  database_error: 'Ocorreu uma instabilidade temporária no banco de dados. Tente novamente.',
  database_unavailable: 'O banco de dados está indisponível no momento.',
  device_code_required: 'É preciso informar o código de dispositivo para verificar a conexão.',
  device_credentials_required: 'Client ID e código de dispositivo são obrigatórios para verificação.',

  // Downloads, episodes, favourites and genres.
  download_start_failed: 'Não foi possível iniciar o download. Tente outra fonte ou formato.',
  episode_pair_required: 'Temporada e episódio devem ser informados juntos.',
  episode_unavailable: 'Episódio não encontrado ou ainda não lançado.',
  favorite_not_found: 'Este título não foi encontrado nos seus favoritos.',
  genre_not_found: 'O gênero procurado não foi encontrado.',
  // {genres} and {type} arrive as raw server keys.
  genre_type_mismatch: 'O gênero “{genres}” não existe na categoria “{type}”.',

  // Admin: manifest hash reset.
  hash_reset_failed: 'Não foi possível redefinir os hashes dos pacotes. Tente novamente.',

  // Connected services (Trakt, SIMKL, MDBList).
  integration_failed: 'Não foi possível se comunicar com o serviço conectado. Tente novamente em instantes.',
  integration_http_error: 'O serviço conectado retornou um erro (HTTP {status}). Tente novamente em instantes.',
  integration_inactive: 'Este serviço não está conectado ou está desativado.',
  integration_invalid_response: 'O serviço conectado retornou uma resposta inválida. Tente novamente em instantes.',
  integration_network_error: 'Não foi possível alcançar o serviço conectado. Verifique sua conexão e tente novamente.',
  integration_not_configured: 'Este serviço ainda não está configurado.',
  integration_unauthorized: 'A autorização do serviço é inválida ou expirou. Conecte novamente.',

  // Input validation and links.
  invalid_api_key: 'Chave de API inválida. Confira e tente novamente.',
  invalid_approval: 'Informe um status de aprovação válido.',
  invalid_body: 'Os dados enviados são inválidos.',
  invalid_callback_url: 'O endereço de retorno deve ser uma URL http ou https válida.',
  invalid_card_link: 'Este link de card é inválido.',
  invalid_catalog_sort: 'Opção de ordenação inválida.',
  invalid_download_format: 'Formato de download não suportado. Escolha apenas MKV ou MP4.',
  invalid_episode: 'Número de episódio inválido.',
  invalid_episode_coordinates: 'Temporada ou episódio inválidos.',
  invalid_episode_number: 'Número de episódio inválido.',
  invalid_favorites_sort: 'Opção de ordenação de favoritos inválida.',
  invalid_file_path: 'Caminho de arquivo inválido.',
  invalid_language: 'O idioma de interface selecionado não é suportado.',
  invalid_link: 'Link de reprodução inválido. Reinicie a reprodução.',
  invalid_list_id: 'ID de lista inválido.',
  invalid_list_name: 'O nome da lista deve ter entre 1 e 120 caracteres.',
  invalid_manifest_url:
    'URL de manifesto inválida. Apenas https é aceito; para http, o host precisa estar em MANIFEST_HOST_ALLOWLIST.',
  invalid_media_id: 'ID de título inválido.',
  invalid_media_record: 'Registro de título inválido.',
  invalid_media_type: 'Tipo de conteúdo inválido.',
  invalid_provider: 'Serviço inválido. Apenas Trakt, SIMKL ou MDBList são suportados.',
  invalid_provider_id: 'ID de provedor inválido.',
  invalid_redirect_uri: 'Endereço de retorno (Redirect URI) inválido.',
  invalid_season: 'Número de temporada inválido.',
  invalid_season_or_episode: 'Temporada ou episódio inválidos.',
  invalid_source_id: 'ID de fonte inválido. Atualize a lista de fontes.',
  invalid_source_request: 'Solicitação de fonte inválida.',
  invalid_subtitle_link: 'Link de legenda inválido. Recarregue a página e tente novamente.',
  invalid_track_choice: 'Não foi possível ler a escolha de áudio ou legenda enviada.',
  invalid_track_language: 'O idioma de áudio ou legenda selecionado não é suportado.',
  invalid_watch_action: 'Ação de assistido inválida.',
  legacy_media_unavailable: 'Este registro é de um acervo antigo e não pode mais ser aberto.',
  link_expired: 'O link expirou. Reinicie a reprodução.',
  link_forbidden: 'Você não tem permissão para acessar este link.',
  list_not_found: 'Lista não encontrada.',

  // Admin: manifest management.
  manifest_create_failed: 'Não foi possível adicionar o manifesto. Tente novamente.',
  manifest_delete_failed: 'Não foi possível excluir o manifesto. Tente novamente.',
  manifest_exists: 'Esta URL de manifesto já está adicionada.',
  manifest_not_found: 'Manifesto não encontrado.',
  manifest_sync_failed: 'Não foi possível sincronizar o manifesto. Confira a URL e tente novamente.',
  manifest_update_failed: 'Não foi possível atualizar o manifesto. Tente novamente.',
  manifest_url_check_failed: 'Não foi possível verificar a URL do manifesto. Tente novamente.',
  manifest_url_required: 'A URL do manifesto não pode ficar vazia.',
  manifests_not_configured: 'O serviço de manifestos não está configurado.',

  // Media, sync matching and playback.
  media_not_found: 'Este título não foi encontrado.',
  media_type_mismatch: 'O tipo de conteúdo não corresponde ao ID do título.',
  missing_access_token: 'O serviço retornou um access token vazio. Tente conectar novamente.',
  missing_playlist: 'O provedor não retornou uma lista de reprodução. Tente outra fonte.',
  missing_tmdb_episode_mapping: 'Correspondência de episódio no TMDB não encontrada.',
  missing_tmdb_id: 'ID do TMDB não encontrado.',
  movie_episode_forbidden: 'Filmes não podem ter temporada nem episódio.',
  negative_progress: 'O tempo assistido não pode ser negativo.',
  not_live_channel: 'Este card não é um canal de TV ao vivo.',
  oidc_account_not_found: 'Conta do Casdoor não encontrada.',
  playback_not_configured: 'O serviço de reprodução não está configurado no momento.',
  playback_request_rejected: 'A solicitação de reprodução para este título foi recusada. Tente outra fonte.',
  playback_session_not_found: 'A sessão de reprodução expirou. Reinicie a reprodução.',
  playback_start_failed: 'Não foi possível iniciar a reprodução. Tente escolher outra fonte.',
  playlist_fetch_failed: 'Não foi possível obter a transmissão. Tente outra fonte.',
  playlist_not_found: 'Transmissão não encontrada. Reinicie a reprodução.',
  playlist_prepare_failed: 'Não foi possível preparar a transmissão. Tente novamente.',
  playlist_read_failed: 'Não foi possível ler a transmissão. Tente novamente.',
  positive_episode_required: 'Os números de temporada e episódio devem ser maiores que zero.',

  // Providers and rate limiting.
  provider_cut_off: 'O provedor atingiu o limite de tempo.',
  provider_failed: 'O provedor não conseguiu retornar fontes.',
  provider_load_failed: 'Não foi possível carregar o pacote do provedor.',
  provider_not_configured: 'O serviço de provedores não está configurado.',
  provider_not_found: 'Provedor não encontrado.',
  provider_timeout: 'O provedor não respondeu a tempo.',
  provider_unavailable: 'O serviço de provedores está indisponível no momento. Tente novamente em alguns minutos.',
  provider_update_failed: 'Não foi possível atualizar o status do provedor. Tente novamente.',
  push_not_found: 'Item não encontrado no serviço conectado.',
  // Returned both with and without `retry_after`, so it must not interpolate it.
  rate_limited: 'Muitas solicitações em pouco tempo. Aguarde um pouco e tente novamente.',

  // Integration redirect and sync warnings.
  redirect_host_required: 'É preciso informar o host do servidor para montar o endereço de retorno.',
  redirect_mismatch: 'O endereço de retorno deve corresponder a este servidor e ao caminho {path}.',
  refresh_credentials_required: 'Faltam dados para renovar a sessão. Reconecte o serviço.',
  // {bucket} is a raw sync bucket name such as "watchlist", "movies", "shows" or "anime".
  removals_id_fetch_failed: '{bucket}: remoções ignoradas porque não foi possível obter a lista de IDs.',
  removals_incomplete_pagination: '{bucket}: remoções ignoradas porque as páginas vieram incompletas.',
  removals_invalid_page_count: '{bucket}: remoções ignoradas por contagem de páginas inválida.',
  removals_invalid_simkl_id: '{bucket}: remoções ignoradas por ID do SIMKL inválido.',
  removals_page_cap_reached: '{bucket}: remoções ignoradas ao atingir o limite de páginas.',
  removals_page_fetch_failed: '{bucket}: remoções ignoradas porque não foi possível obter as páginas da lista.',

  // Server state, SIMKL specifics, sources and subtitles.
  request_failed: 'Não foi possível concluir a solicitação. Tente novamente.',
  self_revocation_forbidden: 'Você não pode revogar a aprovação da sua própria conta.',
  server_busy: 'O servidor está ocupado agora. Tente novamente em breve.',
  server_shutdown: 'O servidor está reiniciando no momento. Tente novamente em instantes.',
  session_check_failed: 'Não foi possível verificar sua sessão. Recarregue a página e tente novamente.',
  simkl_episode_fallback: plural({
    one: '{count} episódio foi associado pela numeração do SIMKL porque não havia correspondência no TMDB.',
    many: '{count} episódios foram associados pela numeração do SIMKL porque não havia correspondência no TMDB.',
    other: '{count} episódios foram associados pela numeração do SIMKL porque não havia correspondência no TMDB.',
  }),
  simkl_history_removal_blocked: 'SIMKL: um título com histórico de visualização não pode ser removido só da lista.',
  source_gone: 'Esta fonte não está mais disponível. Atualize a lista de fontes.',
  source_request_rejected: 'A solicitação de fontes para este título foi recusada.',
  source_resolution_failed: 'Não foi possível abrir a fonte. Tente escolher outra.',
  source_stale: 'Esta fonte ficou desatualizada. Atualize a lista de fontes.',
  source_timeout: 'A fonte não respondeu a tempo. Tente novamente ou escolha outra.',
  source_url_forbidden: 'Não foi possível abrir o endereço desta fonte por motivos de segurança.',
  sources_unavailable: 'As fontes estão indisponíveis no momento. Tente novamente.',
  stream_endpoint_retired: 'Este endereço de transmissão não está mais em uso.',
  stream_file_not_found: 'Arquivo de vídeo não encontrado. Reinicie a reprodução.',
  subtitle_download_failed: 'Não foi possível baixar a legenda. Tente escolher outra.',
  subtitle_link_expired: 'O link da legenda expirou. Recarregue a página e tente novamente.',
  subtitle_not_found: 'Legenda não encontrada. Recarregue a página e tente novamente.',

  // Sync cooldown, lists, tokens and misc.
  sync_cooldown: 'Aguarde {retry_after} s para sincronizar novamente.',
  sync_start_failed: 'Não foi possível iniciar a sincronização. Tente novamente.',
  sync_warning: 'Ocorreu um aviso durante a sincronização.',
  system_list_protected: 'Listas padrão não podem ser excluídas.',
  token_creation_failed: 'Não foi possível gerar a autorização de reprodução. Recarregue a página e tente novamente.',
  too_many_source_requests: 'Há muitas buscas simultâneas de fontes para este título. Aguarde um pouco e tente novamente.',
  tracking_unavailable: 'O serviço de histórico está indisponível no momento. Tente novamente em instantes.',
  unknown_genre: 'Gênero desconhecido: {genres}.',
  unmatched: 'Sem correspondência no acervo.',
  unsupported_device_provider: 'A conexão por código de dispositivo só funciona com Trakt e SIMKL.',
  unsupported_integration: 'Esta ação só funciona com Trakt e SIMKL.',
  unsupported_media_type: 'Formato de solicitação não suportado (precisa ser application/json).',
  unsupported_oauth_provider: 'A conexão OAuth só funciona com Trakt e SIMKL.',
  upstream_unavailable: 'A fonte de vídeo está indisponível no momento. Tente escolher outra.',
} as const
