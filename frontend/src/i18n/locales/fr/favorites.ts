import { plural } from '../../message'

export default {
  heading: 'Mes favoris',
  record: 'Entrée #{id}',
  loadFailed: 'Impossible de charger les favoris. Vérifie ta connexion et réessaie.',
  removeFailed: 'Impossible de retirer ce titre des favoris. Réessaie.',
  unreachable: 'Tes favoris sont inaccessibles',
  emptyTitle: 'Tu n’as pas encore de favoris',
  emptyText: 'Clique sur le cœur depuis la fiche d’un titre pour le retrouver ici.',
  discover: 'Explorer',
  count: plural({
    one: '{count}\u00a0titre',
    many: '{count}\u00a0titres',
    other: '{count}\u00a0titres',
  }),
  countWithUnresolved: plural({
    one: '{items}, {count}\u00a0entrée non résolue',
    many: '{items}, {count}\u00a0entrées non résolues',
    other: '{items}, {count}\u00a0entrées non résolues',
  }),
  removeLabel: '{title} — retirer des favoris',
  unresolvedHeading: 'Entrées qui ne s’ouvrent plus',
  unresolvedText:
    'Elles proviennent de l’ancienne archive et n’existent plus dans le catalogue actuel. Si tu as ajouté le nouveau titre, tu peux les supprimer.',
  confirmTitle: 'Retirer des favoris\u202f?',
  confirmText: '«\u00a0{title}\u00a0» ne figurera plus dans tes favoris. Cette action est irréversible.',
  remove: 'Retirer',
  removing: 'Suppression…',
} as const
