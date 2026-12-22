export default {
  language: {
    title: 'Langue',
    description:
      'Choisis la langue de l’interface ainsi que des titres, descriptions et genres de films et séries (l’anglais est utilisé si une traduction manque). Ton choix est enregistré sur ton compte et appliqué sur tous tes appareils.',
    label: 'Langue de l’interface',
    saveFailed: 'Impossible d’enregistrer la langue. Réessaie.',
    loadFailed: 'Impossible de charger le pack de langue sélectionné. Vérifie ta connexion et réessaie.',
  },
  playback: {
    title: 'Audio et sous-titres',
    description:
      'Les titres s’ouvrent dans tes langues préférées lorsqu’elles sont disponibles. Un choix manuel dans le lecteur prime toujours.',
    groups: {
      movie: 'Films',
      series: 'Séries et animes',
    },
    audioPrimary: '1re langue audio',
    audioSecondary: '2e langue audio',
    subtitlePrimary: '1re langue de sous-titres',
    subtitleSecondary: '2e langue de sous-titres',
    none: 'Aucune préférence',
    subtitleHint: 'Si l’audio est déjà dans ta langue de sous-titres préférée, les sous-titres démarrent désactivés.',
    remember: 'Mémoriser mes choix',
    rememberDescription:
      'L’audio et les sous-titres choisis dans le lecteur sont mémorisés par titre, pour que l’épisode suivant ou une reprise s’ouvre de la même façon.',
    clear: 'Supprimer les choix mémorisés',
    clearConfirm: 'Supprimer les choix audio et sous-titres mémorisés pour tous les titres\u00a0?',
    clearAction: 'Supprimer',
    clearCancel: 'Annuler',
    cleared: 'Choix mémorisés supprimés.',
    clearFailed: 'Impossible de supprimer les choix mémorisés. Réessaie.',
    saveFailed: 'Impossible d’enregistrer cette préférence. Réessaie.',
    loadFailed: 'Impossible de charger les préférences de lecture. Réessaie.',
    retry: 'Réessayer',
  },
  documentTitle: 'Paramètres',
  title: 'Paramètres',
  connections: {
    title: 'Connexions',
    description:
      'Synchronise ton historique et tes listes avec tes services. Tes clés restent propres à ton compte et ne s’affichent jamais en clair. Un champ secret laissé vide conserve sa valeur enregistrée.',
    loadFailed: 'Impossible de charger tes connexions. Réessaie.',
  },
  skip: {
    title: 'Passage d’intro et de générique',
    description:
      'Par défaut, un bouton «\u00a0Passer\u00a0» s’affiche dans le lecteur. Les segments activés ici sont passés automatiquement.',
    autoSkipIntro: 'Passer l’intro automatiquement',
    autoSkipRecap: 'Passer le résumé automatiquement',
    autoSkipOutro: 'Passer le générique automatiquement',
  },
  account: {
    title: 'Compte',
    description: 'Ces informations peuvent être modifiées par un administrateur.',
    displayName: 'Nom affiché',
    username: 'Identifiant',
    twoFactor: 'Double authentification',
    twoFactorTelegram: 'Activée via Telegram',
    twoFactorOff: 'Désactivée',
    memberSince: 'Membre depuis',
    memberSinceUnknown: 'Inconnu',
  },
  shortcuts: {
    title: 'Raccourcis clavier',
    openSearch: 'Ouvrir la recherche',
    moveResults: 'Parcourir les résultats',
    openResult: 'Ouvrir le résultat sélectionné',
    close: 'Fermer la recherche ou la fenêtre ouverte',
    or: 'ou',
  },
} as const
