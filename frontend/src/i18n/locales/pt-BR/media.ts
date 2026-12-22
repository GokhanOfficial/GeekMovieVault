import { plural } from '../../message'

/** Title cards and the "continue watching" shelf. */
export default {
  type: { movie: 'Filme', serie: 'Série', anime: 'Anime' },
  shelfTitle: { movie: 'Filmes', serie: 'Séries', anime: 'Animes', other: 'Catálogo' },
  rating: 'nota',
  noPoster: 'Sem pôster',
  noImage: 'Sem imagem',
  openDetails: {
    movie: '{title} — Abrir detalhes do filme',
    serie: '{title} — Abrir detalhes da série',
    anime: '{title} — Abrir detalhes do anime',
  },
  continueWatching: {
    title: 'Continuar assistindo',
    openLibrary: 'Abrir biblioteca',
    nextEpisode: 'Próximo episódio',
    completed: 'Concluído',
    underMinute: 'Falta menos de 1 min',
    minutesLeft: plural({
      one: 'Falta {count} min',
      many: 'Faltam {count} min',
      other: 'Faltam {count} min',
    }),
    hoursLeft: plural({
      one: 'Falta {count} h',
      many: 'Faltam {count} h',
      other: 'Faltam {count} h',
    }),
    hoursMinutesLeft: '{hours}h {minutes}min restantes',
    watched: '{percent}% assistido',
    progress: 'Progresso de visualização de {title}',
    removeAria: '{title} — remover de Continuar assistindo',
    remove: 'Remover da lista',
  },
} as const
