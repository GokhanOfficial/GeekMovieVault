import { plural } from '../../message'

export default {
  heading: 'Meine Favoriten',
  record: 'Eintrag #{id}',
  loadFailed: 'Favoriten konnten nicht geladen werden. Prüfe deine Verbindung und versuche es erneut.',
  removeFailed: 'Konnte nicht aus den Favoriten entfernt werden. Versuche es erneut.',
  unreachable: 'Favoriten nicht erreichbar',
  emptyTitle: 'Noch keine Favoriten',
  emptyText: 'Tippe auf das Herz auf einer Titelseite, um den Titel hier zu speichern.',
  discover: 'Entdecken',
  count: plural({
    one: '{count} Titel',
    other: '{count} Titel',
  }),
  // {items} is `count` above; {count} is how many entries could not be resolved.
  countWithUnresolved: plural({
    one: '{items}, {count} Eintrag nicht auflösbar',
    other: '{items}, {count} Einträge nicht auflösbar',
  }),
  removeLabel: '{title} — aus Favoriten entfernen',
  unresolvedHeading: 'Nicht mehr aufrufbare Einträge',
  unresolvedText: 'Diese stammen aus dem alten Archiv und existieren im aktuellen Katalog nicht mehr. Wenn du sie neu hinzugefügt hast, kannst du sie entfernen.',
  confirmTitle: 'Aus Favoriten entfernen?',
  confirmText: '{title} wird aus deinen Favoriten entfernt. Das lässt sich nicht rückgängig machen.',
  remove: 'Entfernen',
  removing: 'Wird entfernt',
} as const
