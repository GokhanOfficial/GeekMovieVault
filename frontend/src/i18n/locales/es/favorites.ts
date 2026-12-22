import { plural } from '../../message'

/** Favourite films and series (a page of its own and a tab of the library). */
export default {
  heading: 'Mis favoritos',
  record: 'Registro #{id}',
  loadFailed: 'No se pudieron cargar los favoritos. Revisa tu conexión e inténtalo de nuevo.',
  removeFailed: 'No se pudo quitar de favoritos. Inténtalo de nuevo.',
  unreachable: 'No se pudo acceder a tus favoritos',
  emptyTitle: 'Todavía no tienes favoritos',
  emptyText: 'Cuando toques el corazón en la página de un título, aparecerá guardado aquí.',
  discover: 'Explorar',
  count: plural({
    one: '{count} título',
    many: '{count} títulos',
    other: '{count} títulos',
  }),
  // {items} is `count` above; {count} is how many entries could not be resolved.
  countWithUnresolved: plural({
    one: '{items}, {count} registro sin resolver',
    many: '{items}, {count} registros sin resolver',
    other: '{items}, {count} registros sin resolver',
  }),
  removeLabel: '{title} — quitar de favoritos',
  unresolvedHeading: 'Registros que ya no se pueden abrir',
  unresolvedText: 'Son restos de un archivo anterior sin equivalencia en el catálogo actual. Si ya agregaste el título nuevo, puedes quitarlos.',
  confirmTitle: '¿Quitar de favoritos?',
  confirmText: '{title} se quitará de tus favoritos. Esta acción no se puede deshacer.',
  remove: 'Quitar',
  removing: 'Quitando',
} as const
