import { plural } from '../../message'

export default {
  title: 'Bibliothèque',
  tabs: {
    continue: 'Reprendre',
    watchlist: 'À voir',
    watched: 'Vus',
    collections: 'Collections',
    favorites: 'Favoris',
  },
  defaultList: {
    watchlist: 'À voir',
    watched: 'Vus',
  },
  localSource: 'Locale',
  tabsLabel: 'Sections de la bibliothèque',
  syncLink: 'Synchronisation Trakt, SIMKL et MDBList',
  syncLinkShort: 'Synchroniser',
  errors: {
    heading: 'Impossible d’ouvrir la bibliothèque',
    load: 'Impossible de charger tes titres. Vérifie ta connexion et réessaie.',
    collectionLoad: 'Impossible de charger cette collection.',
    collectionDelete: 'Impossible de supprimer la collection.',
    collectionCreate: 'Impossible de créer la collection.',
    removeContinue: 'Impossible de retirer ce titre de «\u00a0Reprendre\u00a0».',
    removeItem: 'Impossible de retirer ce titre de la liste.',
  },
  empty: {
    continueTitle: 'Rien en cours pour le moment',
    continueText:
      'Les films et épisodes que tu commences apparaissent ici pour reprendre exactement là où tu en étais.',
    continueAction: 'Trouver quoi regarder',
    watchlistTitle: 'Ta liste «\u00a0À voir\u00a0» est vide',
    watchlistText:
      'Ajoute ici les titres qui te tentent depuis leur fiche, ou importe tes listes Trakt, SIMKL et MDBList.',
    watchlistAction: 'Remplir ta liste',
    importAction: 'Importer des listes',
    watchedTitle: 'Aucun titre vu pour l’instant',
    watchedText:
      'Les titres terminés s’ajoutent ici automatiquement. Tu peux aussi marquer ceux que tu as déjà vus depuis leur fiche.',
    watchedAction: 'Quoi regarder ce soir\u202f?',
    collectionsTitle: 'Crée ta première collection',
    collectionsText:
      'Rassemble des titres autour d’une ambiance, d’un cinéaste ou d’une soirée. Tes listes Trakt et MDBList synchronisées apparaissent aussi ici.',
  },
  remove: {
    watchlist: '{title} — retirer de la liste «\u00a0À voir\u00a0»',
    watched: '{title} — retirer des titres vus',
    collection: '{title} — retirer de la collection «\u00a0{name}\u00a0»',
  },
  collection: {
    new: 'Nouvelle collection',
    all: 'Toutes les collections',
    delete: 'Supprimer la collection',
    deleteNamed: 'Supprimer la collection «\u00a0{name}\u00a0»',
    deleteTitle: 'Supprimer cette collection\u202f?',
    deleteText: 'La collection «\u00a0{name}\u00a0» sera supprimée. Les titres restent dans l’archive\u202f; cette action est irréversible.',
    deleting: 'Suppression…',
    itemCount: plural({
      one: '{count}\u00a0titre',
      many: '{count}\u00a0titres',
      other: '{count}\u00a0titres',
    }),
    tileLabel: plural({
      one: '{name}, {count}\u00a0titre',
      many: '{name}, {count}\u00a0titres',
      other: '{name}, {count}\u00a0titres',
    }),
    emptyTile: 'Vide pour l’instant',
    openFailed: 'Impossible d’ouvrir la collection',
    emptyTitle: 'Cette collection est vide',
    emptyText: 'Tu peux y ajouter un film, une série ou un anime depuis sa fiche.',
    emptyAction: 'Trouver un titre à ajouter',
    nameLabel: 'Nom de la nouvelle collection',
    namePlaceholder: 'Classiques de science-fiction',
    create: 'Créer',
    creating: 'Création…',
  },
} as const
