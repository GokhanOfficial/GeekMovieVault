import { plural } from '../../message'

export default {
  shelf: {
    top_rated: 'Top rated',
    new_releases: 'New releases',
    new_episodes: 'New episodes',
    anime: 'Anime',
    korean: 'Korean series',
  },
  rail: {
    previous: '{title}, previous items',
    next: '{title}, next items',
  },
  episodeLabel: 'S{season} E{episode}',
  episodeName: 'Episode {episode}',
  ratingLabel: 'Rated {rating}',
  hero: { region: 'Featured', picks: 'Featured titles' },
  goTo: { movie: 'Go to movie', serie: 'Go to series', anime: 'Go to anime' },
  loadFailed: 'Couldn’t load the home page',
  checkConnection: 'Check your connection and try again.',
  empty: {
    title: 'The screen is empty for now',
    degraded: 'The catalog source can’t be reached right now. Titles will appear here once it’s back.',
    none: 'There are no titles to show right now. You can explore the archive on the Discover page.',
  },
  partial: 'Some content sources didn’t respond, so this page may be incomplete.',
  catalogs: {
    title: 'Catalogs',
    all: 'All catalogs',
    search: 'Search by genre or theme',
    close: 'Close',
    found: plural({ one: '{count} catalog found', other: '{count} catalogs found' }),
    noMatch: 'No catalog matches “{query}”.',
  },
  catalog: {
    back: 'Back to featured',
    moreFailed: 'Couldn’t load more from this catalog.',
    more: 'Load more',
    loadFailed: 'Couldn’t load catalog',
    loadFailedHint: 'Check your connection and try again. The addon may not be responding right now.',
    emptyTitle: 'This catalog is empty right now',
    emptyHint: 'The addon didn’t return any titles for this catalog. Try choosing another one.',
  },
  catalogGroup: { lists: 'Lists', genres: 'Genres', themes: 'Themes' },
} as const
