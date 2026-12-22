import { plural } from '../../message'

/** Title cards and the "continue watching" shelf. */
export default {
  type: { movie: 'Film', serie: 'Serie', anime: 'Anime' },
  shelfTitle: { movie: 'Filme', serie: 'Serien', anime: 'Anime', other: 'Katalog' },
  rating: 'Bewertung',
  noPoster: 'Kein Poster',
  noImage: 'Kein Bild',
  openDetails: {
    movie: '{title} — Filmdetails öffnen',
    serie: '{title} — Seriendetails öffnen',
    anime: '{title} — Animedetails öffnen',
  },
  continueWatching: {
    title: 'Weiterschauen',
    openLibrary: 'Mediathek öffnen',
    nextEpisode: 'Nächste Folge',
    completed: 'Abgeschlossen',
    underMinute: 'Weniger als 1 Min. übrig',
    minutesLeft: plural({
      one: 'Noch {count} Min.',
      other: 'Noch {count} Min.',
    }),
    hoursLeft: plural({
      one: 'Noch {count} Std.',
      other: 'Noch {count} Std.',
    }),
    hoursMinutesLeft: 'Noch {hours} Std. {minutes} Min.',
    watched: '{percent} % gesehen',
    progress: 'Wiedergabefortschritt für {title}',
    removeAria: '{title} — aus „Weiterschauen“ entfernen',
    remove: 'Entfernen',
  },
} as const
