import { plural } from '../../message'

/** Title cards and the "continue watching" shelf. */
export default {
  // Noun shown as a badge on cards.
  type: { movie: 'Film', serie: 'Dizi', anime: 'Anime' },
  // Heading of an addon shelf whose catalogue has no name of its own.
  shelfTitle: { movie: 'Filmler', serie: 'Diziler', anime: 'Animeler', other: 'Katalog' },
  // Screen-reader word after a rating number.
  rating: 'puan',
  // Placeholder text on a card that has no artwork.
  noPoster: 'Poster yok',
  noImage: 'Görsel yok',
  // Accessible name of a card link, one entry per title type; {title} is the title's name.
  openDetails: {
    movie: '{title} — Film detaylarını aç',
    serie: '{title} — Dizi detaylarını aç',
    anime: '{title} — Anime detaylarını aç',
  },
  continueWatching: {
    // Heading of the shelf; also shown on a card with no known progress.
    title: 'İzlemeye devam et',
    openLibrary: 'Kütüphaneyi aç',
    // Card status: the next episode is waiting.
    nextEpisode: 'Sonraki bölüm',
    // Card status: watched to the end.
    completed: 'Tamamlandı',
    underMinute: '1 dakikadan az kaldı',
    // Time remaining. "sa" is hours, "dk" is minutes.
    minutesLeft: plural({ other: '{count} dk kaldı' }),
    hoursLeft: plural({ other: '{count} sa kaldı' }),
    hoursMinutesLeft: '{hours} sa {minutes} dk kaldı',
    // {percent} is 0-100.
    watched: '%{percent} izlendi',
    // Accessible name of the progress bar.
    progress: '{title} izleme ilerlemesi',
    // Accessible name of the remove button.
    removeAria: '{title} — devam et listesinden çıkar',
    // Tooltip of the same button.
    remove: 'Listeden çıkar',
  },
} as const
