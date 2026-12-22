import { plural } from '../../message'

export default {
  logout: 'Abmelden',
  login: {
    documentTitle: 'Anmeldung',
    sloganTop: 'Schau dort weiter,',
    sloganBottom: 'wo du aufgehört hast',
    pendingTitle: 'Freigabe ausstehend',
    title: 'Anmelden',
    pendingText: 'Dein Konto muss erst von einem Administrator freigegeben werden, bevor du das Archiv nutzen kannst.',
    text: 'Deine Filme und Serien warten auf dich.',
    checkApproval: 'Freigabestatus prüfen',
    // While the form is being prepared.
    opening: 'Anmeldung wird vorbereitet…',
    // Name of the tab list, for screen readers.
    methods: 'Anmeldemethode',
    tabs: { passkey: 'Passkey', password: 'Passwort' },
    passkeyText: 'Melde dich per Fingerabdruck, Gesichtserkennung oder Sicherheitsschlüssel an.',
    passkeyUnavailable: 'Passkeys werden in diesem Browser nicht unterstützt. Melde dich mit deinem Passwort an.',
    withPasskey: 'Mit Passkey anmelden',
    identifier: 'E-Mail oder Benutzername',
    password: 'Passwort',
    submit: 'Anmelden',
    // Shown to a signed-in viewer before changing security settings.
    confirmAccount: 'Gib zum Fortfahren das Passwort für {account} ein.',
    // Second step: a code from an authenticator app, or a one-time recovery code.
    totpText: 'Gib den 6-stelligen Code aus deiner Authenticator-App ein.',
    totpLabel: 'Bestätigungscode',
    lookupText: 'Gib einen deiner Wiederherstellungscodes ein. Jeder Code gilt nur einmal.',
    lookupLabel: 'Wiederherstellungscode',
    verify: 'Bestätigen',
    useLookup: 'Wiederherstellungscode verwenden',
    useTotp: 'Authenticator-App verwenden',
    switchAccount: 'Mit anderem Konto anmelden',
  },
  // Why a sign-in or an account change was refused, shown above the form.
  error: {
    generic: 'Aktion fehlgeschlagen. Versuche es erneut.',
    // The form was too old; a fresh one is already on screen.
    expired: 'Das Formular war abgelaufen und wurde neu geladen. Versuche es erneut.',
    credentials: 'E-Mail, Benutzername oder Passwort ist falsch.',
    noAccount: 'Zu diesen Angaben wurde kein Konto gefunden.',
    unverified: 'Die E-Mail-Adresse dieses Kontos wurde noch nicht bestätigt.',
    locked: 'Dieses Konto ist gesperrt oder deaktiviert.',
    tooMany: 'Zu viele Versuche. Warte kurz und versuche es erneut.',
    unreachable: 'Der Anmeldedienst ist nicht erreichbar. Versuche es gleich noch einmal.',
    // The browser did not send the new session cookie to this site.
    cookie: 'Du bist angemeldet, aber die Sitzung kam auf dieser Seite nicht an. Prüfe die Cookie-Einstellungen deines Browsers.',
    required: 'Dieses Feld ist erforderlich.',
    passkeyCancelled: 'Passkey-Bestätigung abgebrochen oder abgelaufen.',
    passkeyUnknown: 'Dieser Passkey ist keinem Konto zugeordnet.',
    totp: 'Falscher Bestätigungscode. Versuche es erneut.',
    lookup: 'Falscher Wiederherstellungscode.',
    lookupUsed: 'Dieser Wiederherstellungscode wurde bereits verwendet.',
    passwordRefused: 'Dieses Passwort kann nicht verwendet werden. Wähle ein längeres, schwerer zu erratendes Passwort.',
    passwordSimilar: 'Das Passwort ähnelt deiner E-Mail-Adresse oder deinem Benutzernamen zu sehr.',
    passwordShort: 'Das Passwort ist zu kurz.',
    passwordLeaked: 'Dieses Passwort stammt aus einem bekannten Datenleck. Wähle ein anderes Passwort.',
  },
  // A small bar over the page; what is playing goes on.
  session: {
    expired: 'Deine Sitzung ist abgelaufen. Melde dich erneut an, um fortzufahren.',
    unreachable: 'Server nicht erreichbar. Sobald die Verbindung steht, kannst du einfach weiterschauen.',
    logoutFailed: 'Abmelden fehlgeschlagen – du bist noch angemeldet. Versuche es gleich noch einmal.',
    signIn: 'Anmelden',
    dismiss: 'Hinweis schließen',
  },
  // Account security on the settings page.
  security: {
    title: 'Kontosicherheit',
    description: 'Verwalte deine Passkeys, dein Passwort und die zweistufige Bestätigung.',
    // Button, and link in the account menu.
    open: 'Konto- & Passkey-Einstellungen',
    saved: 'Änderungen gespeichert.',
    expired: 'Das Formular ist abgelaufen. Öffne es erneut.',
    passkeys: 'Passkeys',
    // A passkey without a name of its own.
    passkey: 'Passkey',
    passkeyAdd: 'Passkey hinzufügen',
    passkeyRemove: 'Passkey {name} entfernen',
    password: 'Passwort',
    passwordNew: 'Neues Passwort',
    passwordChange: 'Passwort ändern',
    totp: 'Authenticator-App',
    totpText: 'Scanne den QR-Code mit deiner Authenticator-App und gib dann den angezeigten Code ein.',
    totpQr: 'QR-Code für die Authenticator-App',
    totpEnable: 'Aktivieren',
    totpRemove: 'Authenticator-App entfernen',
    codes: 'Wiederherstellungscodes',
    codesConfirm: 'Codes gespeichert',
    codesReveal: 'Codes anzeigen',
    codesNew: 'Neue Codes erzeugen',
    codesDisable: 'Codes deaktivieren',
  },
  outage: {
    limitedTitle: 'Zu viele Anfragen',
    unreachableTitle: 'Server nicht erreichbar',
    limitedDetail: 'Es wurden zu viele Anfragen in kurzer Zeit gesendet. Warte kurz und versuche es erneut.',
    unreachableDetail: 'Derzeit liegt ein vorübergehendes Problem vor. Versuche es in ein paar Minuten erneut.',
    errorCode: 'Fehlercode:',
    noConnection: 'Keine Verbindung',
    // Directly follows the error status with no separator in JSX.
    retryAfter: plural({
      one: ', in {count} Sekunde erneut versuchen',
      other: ', in {count} Sekunden erneut versuchen',
    }),
    retrying: 'Wird versucht…',
  },
} as const
