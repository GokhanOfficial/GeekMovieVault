import { plural } from '../../message'

/** Title cards and the "continue watching" shelf. */
export default {
  type: { movie: 'Película', serie: 'Serie', anime: 'Anime' },
  shelfTitle: { movie: 'Películas', serie: 'Series', anime: 'Anime', other: 'Catálogo' },
  rating: 'puntuación',
  noPoster: 'Sin póster',
  noImage: 'Sin imagen',
  openDetails: {
    movie: '{title} — Abrir detalles de la película',
    serie: '{title} — Abrir detalles de la serie',
    anime: '{title} — Abrir detalles del anime',
  },
  continueWatching: {
    title: 'Seguir viendo',
    openLibrary: 'Abrir biblioteca',
    nextEpisode: 'Siguiente episodio',
    completed: 'Completado',
    underMinute: 'Queda menos de 1 min',
    minutesLeft: plural({
      one: 'Queda {count} min',
      many: 'Quedan {count} min',
      other: 'Quedan {count} min',
    }),
    hoursLeft: plural({
      one: 'Queda {count} h',
      many: 'Quedan {count} h',
      other: 'Quedan {count} h',
    }),
    hoursMinutesLeft: '{hours} h {minutes} min restantes',
    watched: '{percent}\u00A0% visto',
    progress: 'Progreso de visualización de {title}',
    removeAria: '{title} — quitar de Seguir viendo',
    remove: 'Quitar de la lista',
  },
} as const
