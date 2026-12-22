import { plural } from '../../message'

export default {
  logout: 'Déconnexion',
  login: {
    documentTitle: 'Connexion',
    sloganTop: 'Reprends juste',
    sloganBottom: 'là où tu en étais',
    pendingTitle: 'Validation en attente',
    title: 'Connexion',
    pendingText: 'Ton compte doit être approuvé par un administrateur pour accéder à l’archive.',
    text: 'Tes films et séries t’attendent.',
    checkApproval: 'Vérifier le statut',
    withCasdoor: 'Se connecter avec Casdoor',
  },
  callback: {
    cancelled: 'Connexion Casdoor annulée. Tu peux réessayer.',
    expired: 'La demande de connexion a expiré. Reconnecte-toi avec Casdoor.',
    failed: 'La connexion Casdoor n’a pas pu aboutir. Tu peux réessayer.',
    email: 'Vérifie ton adresse e-mail sur Casdoor pour ta première connexion, puis réessaie.',
    unavailable: 'Impossible de finaliser la connexion pour le moment. Réessaie un peu plus tard.',
  },
  outage: {
    limitedTitle: 'Trop de requêtes envoyées',
    unreachableTitle: 'Serveur injoignable',
    limitedDetail: 'Trop de requêtes ont été envoyées en peu de temps. Patiente un instant avant de réessayer.',
    unreachableDetail: 'Le service rencontre un problème temporaire. Réessaie dans quelques minutes.',
    errorCode: 'Code d’erreur\u00a0:',
    noConnection: 'Aucune connexion',
    // Concatenated directly after the status code without a separator.
    retryAfter: plural({
      one: ', réessaie dans {count}\u00a0seconde',
      many: ', réessaie dans {count}\u00a0secondes',
      other: ', réessaie dans {count}\u00a0secondes',
    }),
    retrying: 'Nouvelle tentative…',
  },
} as const
