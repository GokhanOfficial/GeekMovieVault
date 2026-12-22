export default {
  language: {
    title: 'Langue',
    description:
      'Choisis la langue de l’interface. Ton choix est enregistré sur ton compte et appliqué sur tous tes appareils.',
    label: 'Langue de l’interface',
    saveFailed: 'Impossible d’enregistrer la langue. Réessaie.',
    loadFailed: 'Impossible de charger le pack de langue sélectionné. Vérifie ta connexion et réessaie.',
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
