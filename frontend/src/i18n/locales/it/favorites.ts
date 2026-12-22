import { plural } from '../../message'

export default {
  heading: 'Preferiti',
  record: 'Elemento #{id}',
  loadFailed: 'Impossibile caricare i preferiti. Controlla la connessione e riprova.',
  removeFailed: 'Impossibile rimuovere dai preferiti. Riprova.',
  unreachable: 'Impossibile accedere ai preferiti',
  emptyTitle: 'Non hai ancora preferiti',
  emptyText: 'Tocca il cuore nella scheda di un titolo per salvarlo qui.',
  discover: 'Esplora',
  count: plural({
    one: '{count} titolo',
    many: '{count} titoli',
    other: '{count} titoli',
  }),
  countWithUnresolved: plural({
    one: '{items}, {count} elemento non risolto',
    many: '{items}, {count} elementi non risolti',
    other: '{items}, {count} elementi non risolti',
  }),
  removeLabel: '{title} — rimuovi dai preferiti',
  unresolvedHeading: 'Elementi non più apribili',
  unresolvedText:
    'Provengono dal vecchio archivio e non hanno corrispondenza nel catalogo attuale. Se hai aggiunto il nuovo titolo, puoi rimuoverli.',
  confirmTitle: 'Rimuovere dai preferiti?',
  confirmText: 'Il titolo “{title}” verrà rimosso dai preferiti. Questa azione non può essere annullata.',
  remove: 'Rimuovi',
  removing: 'Rimozione…',
} as const
