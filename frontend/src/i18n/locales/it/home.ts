import { plural } from '../../message'

export default {
  shelf: {
    top_rated: 'Più votati',
    new_releases: 'Nuove uscite',
    new_episodes: 'Nuovi episodi',
    anime: 'Anime',
    korean: 'Serie coreane',
  },
  rail: {
    previous: '{title}, elementi precedenti',
    next: '{title}, elementi successivi',
  },
  episodeLabel: 'S{season} E{episode}',
  episodeName: 'Episodio {episode}',
  ratingLabel: 'Voto {rating}',
  hero: { region: 'In evidenza', picks: 'Titoli in evidenza' },
  goTo: { movie: 'Vai al film', serie: 'Vai alla serie', anime: 'Vai all’anime' },
  loadFailed: 'Impossibile caricare la home',
  checkConnection: 'Controlla la connessione e riprova.',
  empty: {
    title: 'Lo schermo è ancora vuoto',
    degraded: 'La fonte del catalogo non è raggiungibile al momento. I titoli appariranno appena tornerà disponibile.',
    none: 'Nessun titolo da mostrare al momento. Puoi sfogliare l’archivio dalla pagina Esplora.',
  },
  partial: 'Alcune fonti non hanno risposto: l’elenco potrebbe essere incompleto.',
  catalogs: {
    title: 'Cataloghi',
    all: 'Tutti i cataloghi',
    search: 'Cerca un genere o un tema',
    close: 'Chiudi',
    found: plural({
      one: '{count} catalogo trovato',
      many: '{count} cataloghi trovati',
      other: '{count} cataloghi trovati',
    }),
    noMatch: 'Nessun catalogo trovato per “{query}”.',
  },
  catalog: {
    back: 'Torna in evidenza',
    moreFailed: 'Impossibile caricare altri titoli del catalogo.',
    more: 'Mostra altri',
    loadFailed: 'Impossibile caricare il catalogo',
    loadFailedHint: 'Controlla la connessione e riprova. L’estensione potrebbe non rispondere al momento.',
    emptyTitle: 'Questo catalogo è vuoto',
    emptyHint: 'L’estensione non ha restituito titoli per questo catalogo. Puoi sceglierne un altro.',
  },
  catalogGroup: { lists: 'Liste', genres: 'Generi', themes: 'Temi' },
} as const
