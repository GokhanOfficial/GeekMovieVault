import { plural } from '../../message'

export default {
  shelf: {
    top_rated: 'Les mieux notés',
    new_releases: 'Nouveautés',
    new_episodes: 'Nouveaux épisodes',
    anime: 'Animes',
    korean: 'Séries coréennes',
  },
  rail: {
    previous: '{title}, éléments précédents',
    next: '{title}, éléments suivants',
  },
  episodeLabel: 'S{season} E{episode}',
  episodeName: 'Épisode {episode}',
  ratingLabel: 'Note\u00a0: {rating}',
  hero: { region: 'À l’affiche', picks: 'Sélection à l’affiche' },
  goTo: { movie: 'Voir le film', serie: 'Voir la série', anime: 'Voir l’anime' },
  loadFailed: 'Impossible de charger l’accueil',
  checkConnection: 'Vérifie ta connexion et réessaie.',
  empty: {
    title: 'L’écran est encore vide',
    degraded: 'La source de contenu est inaccessible pour le moment. Les titres apparaîtront dès que le catalogue sera de retour.',
    none: 'Aucun titre à afficher pour le moment. Tu peux parcourir l’archive depuis la page Explorer.',
  },
  partial: 'Certaines sources n’ont pas répondu\u202f; la sélection peut être incomplète.',
  catalogs: {
    title: 'Catalogues',
    all: 'Tous les catalogues',
    search: 'Rechercher un genre ou un thème',
    close: 'Fermer',
    found: plural({
      one: '{count}\u00a0catalogue trouvé',
      many: '{count}\u00a0catalogues trouvés',
      other: '{count}\u00a0catalogues trouvés',
    }),
    noMatch: 'Aucun catalogue nommé «\u00a0{query}\u00a0».',
  },
  catalog: {
    back: 'Retour à la sélection',
    moreFailed: 'Impossible de charger la suite du catalogue.',
    more: 'Voir plus',
    loadFailed: 'Impossible de charger le catalogue',
    loadFailedHint: 'Vérifie ta connexion et réessaie. L’extension ne répond peut-être pas en ce moment.',
    emptyTitle: 'Ce catalogue est vide',
    emptyHint: 'L’extension n’a renvoyé aucun titre pour ce catalogue. Tu peux en choisir un autre.',
  },
  catalogGroup: { lists: 'Listes', genres: 'Genres', themes: 'Thèmes' },
} as const
