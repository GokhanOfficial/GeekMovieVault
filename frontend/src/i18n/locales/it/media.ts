import { plural } from '../../message'

export default {
  type: { movie: 'Film', serie: 'Serie', anime: 'Anime' },
  shelfTitle: { movie: 'Film', serie: 'Serie', anime: 'Anime', other: 'Catalogo' },
  rating: 'su 10',
  noPoster: 'Nessuna locandina',
  noImage: 'Nessuna immagine',
  openDetails: {
    movie: '{title} — Apri scheda del film',
    serie: '{title} — Apri scheda della serie',
    anime: '{title} — Apri scheda dell’anime',
  },
  continueWatching: {
    title: 'Continua a guardare',
    openLibrary: 'Apri libreria',
    nextEpisode: 'Prossimo episodio',
    completed: 'Completato',
    underMinute: 'Meno di un minuto',
    minutesLeft: plural({
      one: '{count} min rimasto',
      many: '{count} min rimasti',
      other: '{count} min rimasti',
    }),
    hoursLeft: plural({
      one: '{count} h rimasta',
      many: '{count} h rimaste',
      other: '{count} h rimaste',
    }),
    hoursMinutesLeft: '{hours} h {minutes} min al termine',
    watched: '{percent}% visto',
    progress: 'Avanzamento: {title}',
    removeAria: '{title} — rimuovi da “Continua a guardare”',
    remove: 'Rimuovi dalla lista',
  },
} as const
