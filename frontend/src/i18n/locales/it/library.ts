import { plural } from '../../message'

export default {
  title: 'Libreria',
  tabs: {
    continue: 'Continua',
    watchlist: 'Da vedere',
    watched: 'Visti',
    collections: 'Collezioni',
    favorites: 'Preferiti',
  },
  defaultList: {
    watchlist: 'Da vedere',
    watched: 'Visti',
  },
  localSource: 'Locale',
  tabsLabel: 'Sezioni della libreria',
  syncLink: 'Sincronizzazione Trakt, SIMKL e MDBList',
  syncLinkShort: 'Sincronizza liste',
  errors: {
    heading: 'Impossibile aprire la libreria',
    load: 'Impossibile caricare i contenuti. Controlla la connessione e riprova.',
    collectionLoad: 'Impossibile caricare i titoli della collezione.',
    collectionDelete: 'Impossibile eliminare la collezione.',
    collectionCreate: 'Impossibile creare la collezione.',
    removeContinue: 'Impossibile rimuovere il titolo da “Continua”.',
    removeItem: 'Impossibile rimuovere il titolo dalla lista.',
  },
  empty: {
    continueTitle: 'Nulla in sospeso',
    continueText: 'I film e gli episodi che inizi a guardare restano qui, pronti per riprendere da dove avevi lasciato.',
    continueAction: 'Trova cosa guardare',
    watchlistTitle: 'La tua lista “Da vedere” è vuota',
    watchlistText:
      'Aggiungi qui i titoli che ti incuriosiscono dalla loro scheda, oppure importa le tue liste da Trakt, SIMKL e MDBList.',
    watchlistAction: 'Riempi la lista',
    importAction: 'Importa liste',
    watchedTitle: 'Non hai ancora visto nulla',
    watchedText:
      'I titoli che completi vengono aggiunti automaticamente qui. Puoi anche segnare come visti quelli già guardati dalla loro scheda.',
    watchedAction: 'Cosa guardo stasera?',
    collectionsTitle: 'Crea la tua prima collezione',
    collectionsText:
      'Raccogli i titoli per serata, regista o atmosfera. Anche le tue liste Trakt e MDBList sincronizzate compaiono qui.',
  },
  remove: {
    watchlist: '{title} — rimuovi da “Da vedere”',
    watched: '{title} — rimuovi dai visti',
    collection: '{title} — rimuovi dalla collezione “{name}”',
  },
  collection: {
    new: 'Nuova collezione',
    all: 'Tutte le collezioni',
    delete: 'Elimina collezione',
    deleteNamed: 'Elimina la collezione “{name}”',
    deleteTitle: 'Eliminare la collezione?',
    deleteText:
      'La collezione “{name}” verrà eliminata. I titoli restano nell’archivio; questa azione non può essere annullata.',
    deleting: 'Eliminazione…',
    itemCount: plural({
      one: '{count} titolo',
      many: '{count} titoli',
      other: '{count} titoli',
    }),
    tileLabel: plural({
      one: '{name}, {count} titolo',
      many: '{name}, {count} titoli',
      other: '{name}, {count} titoli',
    }),
    emptyTile: 'Ancora vuota',
    openFailed: 'Impossibile aprire la collezione',
    emptyTitle: 'Questa collezione è vuota',
    emptyText: 'Puoi aggiungervi film, serie o anime direttamente dalla loro scheda.',
    emptyAction: 'Trova un titolo da aggiungere',
    nameLabel: 'Nome della nuova collezione',
    namePlaceholder: 'Classici di fantascienza',
    create: 'Crea',
    creating: 'Creazione…',
  },
} as const
