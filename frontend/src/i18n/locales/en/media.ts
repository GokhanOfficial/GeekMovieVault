import { plural } from '../../message'

export default {
  type: { movie: 'Movie', serie: 'Series', anime: 'Anime' },
  shelfTitle: { movie: 'Movies', serie: 'Series', anime: 'Anime', other: 'Catalog' },
  rating: 'rating',
  noPoster: 'No poster',
  noImage: 'No image',
  openDetails: {
    movie: '{title} — Open movie details',
    serie: '{title} — Open series details',
    anime: '{title} — Open anime details',
  },
  continueWatching: {
    title: 'Continue watching',
    openLibrary: 'Open library',
    nextEpisode: 'Next episode',
    completed: 'Completed',
    underMinute: 'Less than 1m left',
    minutesLeft: plural({ one: '{count}m left', other: '{count}m left' }),
    hoursLeft: plural({ one: '{count}h left', other: '{count}h left' }),
    hoursMinutesLeft: '{hours}h {minutes}m left',
    watched: '{percent}% watched',
    progress: '{title} watch progress',
    removeAria: '{title} — remove from Continue watching',
    remove: 'Remove from list',
  },
} as const
