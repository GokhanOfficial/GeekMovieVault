import { plural } from '../../message'

export default {
  type: { movie: 'Film', serie: 'Série', anime: 'Anime' },
  shelfTitle: { movie: 'Films', serie: 'Séries', anime: 'Animes', other: 'Catalogue' },
  rating: 'sur 10',
  noPoster: 'Aucune affiche',
  noImage: 'Aucune image',
  openDetails: {
    movie: '{title} — Ouvrir la fiche du film',
    serie: '{title} — Ouvrir la fiche de la série',
    anime: '{title} — Ouvrir la fiche de l’anime',
  },
  continueWatching: {
    title: 'Reprendre la lecture',
    openLibrary: 'Ouvrir la bibliothèque',
    nextEpisode: 'Épisode suivant',
    completed: 'Terminé',
    underMinute: 'Moins d’une minute',
    minutesLeft: plural({
      one: '{count}\u00a0min restante',
      many: '{count}\u00a0min restantes',
      other: '{count}\u00a0min restantes',
    }),
    hoursLeft: plural({
      one: '{count}\u00a0h restante',
      many: '{count}\u00a0h restantes',
      other: '{count}\u00a0h restantes',
    }),
    hoursMinutesLeft: 'Reste {hours}\u00a0h\u00a0{minutes}\u00a0min',
    watched: '{percent}\u202f% visionné',
    progress: 'Progression de lecture\u00a0: {title}',
    removeAria: '{title} — retirer de «\u00a0Reprendre\u00a0»',
    remove: 'Retirer de la liste',
  },
} as const
