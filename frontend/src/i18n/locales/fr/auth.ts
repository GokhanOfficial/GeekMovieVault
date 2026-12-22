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
    // While the form is being prepared.
    opening: 'Préparation de la connexion…',
    // Name of the tab list, for screen readers.
    methods: 'Méthode de connexion',
    tabs: { passkey: 'Clé d’accès', password: 'Mot de passe' },
    passkeyText: 'Connecte-toi avec ton empreinte, la reconnaissance faciale ou ta clé de sécurité.',
    passkeyUnavailable: 'Les clés d’accès ne sont pas disponibles sur ce navigateur. Connecte-toi avec ton mot de passe.',
    withPasskey: 'Se connecter avec une clé d’accès',
    identifier: 'E-mail ou identifiant',
    password: 'Mot de passe',
    submit: 'Se connecter',
    // Shown to a signed-in viewer before changing security settings.
    confirmAccount: 'Saisis le mot de passe de {account} pour continuer.',
    // Second step: a code from an authenticator app, or a one-time recovery code.
    totpText: 'Saisis le code à 6 chiffres de ton application d’authentification.',
    totpLabel: 'Code de vérification',
    lookupText: 'Saisis l’un de tes codes de récupération. Chaque code ne sert qu’une fois.',
    lookupLabel: 'Code de récupération',
    verify: 'Vérifier',
    useLookup: 'Utiliser un code de récupération',
    useTotp: 'Utiliser l’application d’authentification',
    switchAccount: 'Se connecter avec un autre compte',
  },
  // Why a sign-in or an account change was refused, shown above the form.
  error: {
    generic: 'L’opération a échoué. Réessaie.',
    // The form was too old; a fresh one is already on screen.
    expired: 'Le formulaire a expiré et a été rechargé. Réessaie.',
    credentials: 'E-mail, identifiant ou mot de passe incorrect.',
    noAccount: 'Aucun compte ne correspond à ces informations.',
    unverified: 'L’adresse e-mail de ce compte n’est pas encore vérifiée.',
    locked: 'Ce compte est verrouillé ou désactivé.',
    tooMany: 'Trop de tentatives. Patiente un instant avant de réessayer.',
    unreachable: 'Le service de connexion est injoignable. Réessaie un peu plus tard.',
    // The browser did not send the new session cookie to this site.
    cookie: 'Tu es connecté, mais la session n’est pas parvenue à ce site. Vérifie les réglages de cookies de ton navigateur.',
    required: 'Ce champ est obligatoire.',
    passkeyCancelled: 'La vérification par clé d’accès a été annulée ou a expiré.',
    passkeyUnknown: 'Cette clé d’accès n’est associée à aucun compte.',
    totp: 'Code de vérification incorrect. Réessaie.',
    lookup: 'Code de récupération incorrect.',
    lookupUsed: 'Ce code de récupération a déjà été utilisé.',
    passwordRefused: 'Ce mot de passe ne peut pas être utilisé. Choisis-en un plus long et plus difficile à deviner.',
    passwordSimilar: 'Le mot de passe ressemble trop à ton adresse e-mail ou à ton identifiant.',
    passwordShort: 'Le mot de passe est trop court.',
    passwordLeaked: 'Ce mot de passe apparaît dans une fuite de données connue. Choisis-en un autre.',
  },
  // A small bar over the page; what is playing goes on.
  session: {
    expired: 'Ta session a expiré. Reconnecte-toi pour continuer.',
    unreachable: 'Serveur injoignable. Tu pourras reprendre dès le retour de la connexion.',
    logoutFailed: 'Déconnexion impossible, ta session est toujours active. Réessaie un peu plus tard.',
    signIn: 'Se connecter',
    dismiss: 'Fermer l’avis',
  },
  // Account security on the settings page.
  security: {
    title: 'Sécurité du compte',
    description: 'Gère tes clés d’accès, ton mot de passe et la double authentification.',
    // Button, and link in the account menu.
    open: 'Compte et clés d’accès',
    saved: 'Modifications enregistrées.',
    expired: 'Le formulaire a expiré. Ouvre-le de nouveau.',
    passkeys: 'Clés d’accès',
    // A passkey without a name of its own.
    passkey: 'Clé d’accès',
    passkeyAdd: 'Ajouter une clé d’accès',
    passkeyRemove: 'Supprimer la clé d’accès {name}',
    password: 'Mot de passe',
    passwordNew: 'Nouveau mot de passe',
    passwordChange: 'Changer le mot de passe',
    totp: 'Application d’authentification',
    totpText: 'Scanne le code QR avec ton application d’authentification, puis saisis le code affiché.',
    totpQr: 'Code QR pour l’application d’authentification',
    totpEnable: 'Activer',
    totpRemove: 'Retirer l’application d’authentification',
    codes: 'Codes de récupération',
    codesConfirm: 'J’ai enregistré ces codes',
    codesReveal: 'Afficher les codes',
    codesNew: 'Générer de nouveaux codes',
    codesDisable: 'Désactiver les codes',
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
