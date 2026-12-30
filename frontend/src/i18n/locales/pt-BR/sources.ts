import { plural } from '../../message'

export default {
  auto: 'Automático',
  autoShort: 'Auto',
  notFound: 'Nenhuma fonte encontrada para este título.',
  timedOut: 'Os provedores não responderam a tempo. Tente novamente.',
  timedOutNamed: 'Os provedores não responderam a tempo ({providers}). Tente novamente.',
  partial: 'Alguns provedores não responderam a tempo. Tente novamente para encontrar mais fontes.',
  partialNamed:
    'Alguns provedores não responderam a tempo ({providers}). Tente novamente para encontrar mais fontes.',
  download: {
    preparing: 'Preparando o download…',
    includesSubtitle: 'O arquivo incluirá as legendas externas selecionadas. Você poderá ativá-las ou desativá-las.',
    without: 'Baixar sem legendas',
  },
  stream: {
    failed: 'Não foi possível buscar as fontes. Tente novamente.',
    failedLater: 'Não foi possível buscar as fontes. Tente novamente em alguns minutos.',
    signIn: 'Você precisa entrar para ver as fontes.',
    rateLimited: 'Muitas solicitações. Tente novamente em instantes.',
    unexpected: 'O servidor retornou uma resposta inesperada.',
  },
  tokenFailed: 'Não foi possível gerar o link do player: o servidor não retornou o código de autorização. Tente novamente.',
  panel: {
    title: 'Fontes',
    hide: 'Ocultar fontes',
    searching: 'Buscando fontes. Isso pode levar alguns segundos.',
    filtered: plural({
      one: '{count} de {total} fontes',
      many: '{count} de {total} fontes',
      other: '{count} de {total} fontes',
    }),
    found: plural({
      one: '{count} fonte encontrada',
      many: '{count} fontes encontradas',
      other: '{count} fontes encontradas',
    }),
    answered: plural({
      one: '{answered}/{count} provedor respondeu',
      many: '{answered}/{count} provedores responderam',
      other: '{answered}/{count} provedores responderam',
    }),
    filters: 'Filtrar fontes',
    pickEpisode: 'Escolha um episódio para listar as fontes.',
    signIn: 'Entre para ver as fontes.',
    list: 'Lista de fontes',
    noMatch: 'Nenhuma fonte corresponde a este filtro.',
    clearFilter: 'Limpar filtro',
    pendingList: 'Provedores aguardando resposta',
    pending: 'Aguardando resposta',
    pendingOne: 'Buscando',
    morePending: plural({
      one: 'e mais {count} provedor',
      many: 'e mais {count} provedores',
      other: 'e mais {count} provedores',
    }),
    headerNote:
      'O link direto não carrega informações de sessão específicas do provedor. Se não abrir em um player externo, tente baixar o vídeo.',
  },
  filter: {
    dub: 'Dublado',
    sub: 'Legendas',
  },
  // Tracks specifically in Turkish (the source media's language, not the UI language).
  lang: {
    dub: 'Dublado TR',
    sub: 'Legendado TR',
    dubSub: 'Dub. / Leg. TR',
  },
  row: {
    play: 'Reproduzir {source}',
    more: '{source}: download e link',
    downloadMkv: 'Baixar {source} (MKV)',
    downloadMkvTitle: 'Mantém todas as faixas de áudio e legendas',
    downloadMp4: 'Baixar {source} em MP4',
    copyAria: 'Copiar link direto de {source}',
    copy: 'Link',
    playing: 'Reproduzindo',
    direct: 'Direto',
    audioSummary: 'Áudio · {summary}',
    subtitleSummary: 'Legendas · {summary}',
    audioCount: plural({
      one: '{count} áudio',
      many: '{count} áudios',
      other: '{count} áudios',
    }),
    subtitleCount: plural({
      one: '{count} legenda',
      many: '{count} legendas',
      other: '{count} legendas',
    }),
  },
  copy: {
    done: 'Copiado',
    failed: 'Não foi possível copiar: {reason}',
    noLink: 'Não foi possível obter o link',
    emptyLink: 'O servidor não retornou nenhum link.',
  },
} as const
