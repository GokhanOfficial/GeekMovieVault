export default {
  language: {
    title: 'Sprache',
    description: 'Wähle die Sprache für die App-Oberfläche. Deine Auswahl wird in deinem Konto gespeichert und gilt auf allen Geräten.',
    label: 'Oberflächensprache',
    saveFailed: 'Spracheinstellung konnte nicht gespeichert werden. Versuche es erneut.',
    loadFailed: 'Das gewählte Sprachpaket konnte nicht geladen werden. Prüfe deine Verbindung und versuche es erneut.',
  },
  documentTitle: 'Einstellungen',
  title: 'Einstellungen',
  connections: {
    title: 'Verbindungen',
    description:
      'Synchronisiere deinen Verlauf und deine Listen mit deinen Diensten. Deine Schlüssel bleiben privat in deinem Konto und werden nie im Klartext angezeigt. Leer gelassene geheime Felder behalten ihren gespeicherten Wert.',
    loadFailed: 'Verbindungen konnten nicht geladen werden. Versuche es erneut.',
  },
  skip: {
    title: 'Intro & Abspann überspringen',
    description: 'Standardmäßig zeigt der Player einen „Überspringen“-Button. Aktivierte Abschnitte werden automatisch übersprungen.',
    autoSkipIntro: 'Intro automatisch überspringen',
    autoSkipRecap: 'Rückblick automatisch überspringen',
    autoSkipOutro: 'Abspann automatisch überspringen',
  },
  account: {
    title: 'Konto',
    description: 'Diese Angaben kann dein Administrator ändern.',
    displayName: 'Anzeigename',
    username: 'Benutzername',
    twoFactor: 'Zweistufige Anmeldung',
    twoFactorTelegram: 'Aktiv über Telegram',
    twoFactorOff: 'Aus',
    memberSince: 'Mitglied seit',
    memberSinceUnknown: 'Unbekannt',
  },
  shortcuts: {
    title: 'Tastenkürzel',
    openSearch: 'Suche öffnen',
    moveResults: 'Durch Ergebnisse navigieren',
    openResult: 'Ausgewähltes Ergebnis öffnen',
    close: 'Suche oder offenen Dialog schließen',
    or: 'oder',
  },
} as const
