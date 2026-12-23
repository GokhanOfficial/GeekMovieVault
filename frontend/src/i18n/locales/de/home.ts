import { plural } from '../../message'

export default {
  shelf: {
    top_rated: 'Bestbewertet',
    new_releases: 'Neu hinzugefügt',
    new_episodes: 'Neue Folgen',
    anime: 'Anime',
    korean: 'K-Dramen',
  },
  rail: {
    previous: '{title}, vorherige Einträge',
    next: '{title}, nächste Einträge',
  },
  episodeLabel: 'S{season} F{episode}',
  episodeName: 'Folge {episode}',
  ratingLabel: 'Bewertung {rating}',
  hero: { region: 'Highlight', picks: 'Ausgewählte Titel' },
  goTo: { movie: 'Zum Film', serie: 'Zur Serie', anime: 'Zum Anime' },
  loadFailed: 'Startseite konnte nicht geladen werden',
  checkConnection: 'Prüfe deine Verbindung und versuche es erneut.',
  empty: {
    title: 'Die Leinwand ist noch leer',
    degraded: 'Die Inhaltsquelle ist gerade nicht erreichbar. Sobald der Katalog aktualisiert ist, erscheint er hier.',
    none: 'Gerade gibt es nichts anzuzeigen. Stöbere unter „Entdecken“ im Archiv.',
  },
  partial: 'Einige Inhaltsquellen haben nicht geantwortet; die Liste könnte unvollständig sein.',
  catalogs: {
    title: 'Kataloge',
    all: 'Alle Kataloge',
    search: 'Genre oder Thema suchen',
    close: 'Schließen',
    found: plural({
      one: '{count} Katalog gefunden',
      other: '{count} Kataloge gefunden',
    }),
    noMatch: 'Kein Katalog mit dem Namen „{query}“.',
  },
  catalog: {
    back: 'Zurück zu Highlights',
    moreFailed: 'Weitere Einträge konnten nicht geladen werden.',
    more: 'Mehr laden',
    loadFailed: 'Katalog konnte nicht geladen werden',
    loadFailedHint: 'Prüfe deine Verbindung und versuche es erneut. Vielleicht antwortet das Add-on gerade nicht.',
    emptyTitle: 'Dieser Katalog ist gerade leer',
    emptyHint: 'Das Add-on hat keine Titel für diesen Katalog geliefert. Wähle einfach einen anderen.',
  },
  catalogGroup: { lists: 'Listen', genres: 'Genres', themes: 'Themen' },
} as const
