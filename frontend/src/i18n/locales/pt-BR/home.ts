import { plural } from '../../message'

export default {
  shelf: {
    top_rated: 'Mais bem avaliados',
    new_releases: 'Recém-adicionados',
    new_episodes: 'Novos episódios',
    anime: 'Animes',
    korean: 'Séries coreanas',
  },
  rail: {
    previous: '{title}, itens anteriores',
    next: '{title}, próximos itens',
  },
  episodeLabel: 'T{season} E{episode}',
  episodeName: 'Episódio {episode}',
  ratingLabel: 'Nota {rating}',
  hero: { region: 'Destaque', picks: 'Títulos em destaque' },
  goTo: { movie: 'Ir para o filme', serie: 'Ir para a série', anime: 'Ir para o anime' },
  loadFailed: 'Não foi possível carregar a página inicial',
  checkConnection: 'Verifique sua conexão e tente novamente.',
  empty: {
    title: 'A tela ainda está vazia',
    degraded: 'A fonte de conteúdo está indisponível no momento. Assim que o catálogo atualizar, os títulos aparecerão aqui.',
    none: 'Nenhum título para mostrar agora. Você pode navegar pelo acervo na página Explorar.',
  },
  partial: 'Algumas fontes de conteúdo não responderam; a lista pode estar incompleta.',
  catalogs: {
    title: 'Catálogos',
    all: 'Todos os catálogos',
    search: 'Buscar gênero ou tema',
    close: 'Fechar',
    found: plural({
      one: '{count} catálogo encontrado',
      many: '{count} catálogos encontrados',
      other: '{count} catálogos encontrados',
    }),
    noMatch: 'Nenhum catálogo chamado “{query}”.',
  },
  catalog: {
    back: 'Voltar aos destaques',
    moreFailed: 'Não foi possível carregar o restante do catálogo.',
    more: 'Ver mais',
    loadFailed: 'Não foi possível carregar o catálogo',
    loadFailedHint: 'Verifique sua conexão e tente novamente. A extensão também pode estar fora do ar no momento.',
    emptyTitle: 'Este catálogo está vazio',
    emptyHint: 'A extensão não enviou nenhum título para este catálogo. Você pode escolher outro.',
  },
  catalogGroup: { lists: 'Listas', genres: 'Gêneros', themes: 'Temas' },
} as const
