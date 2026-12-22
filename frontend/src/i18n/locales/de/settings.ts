export default {
  language: {
    title: 'Sprache',
    description:
      'Wähle die Sprache für die Oberfläche sowie für Titel, Beschreibungen und Genres von Filmen und Serien (fehlt eine Übersetzung, wird Englisch genutzt). Deine Auswahl wird in deinem Konto gespeichert und gilt auf allen Geräten.',
    label: 'Oberflächensprache',
    saveFailed: 'Spracheinstellung konnte nicht gespeichert werden. Versuche es erneut.',
    loadFailed: 'Das gewählte Sprachpaket konnte nicht geladen werden. Prüfe deine Verbindung und versuche es erneut.',
  },
  playback: {
    title: 'Ton & Untertitel',
    description:
      'Titel starten nach Möglichkeit in deinen gewählten Sprachen. Eine manuelle Auswahl im Player hat immer Vorrang.',
    groups: {
      movie: 'Filme',
      series: 'Serien und Anime',
    },
    audioPrimary: '1. Tonsprache',
    audioSecondary: '2. Tonsprache',
    subtitlePrimary: '1. Untertitelsprache',
    subtitleSecondary: '2. Untertitelsprache',
    none: 'Keine Präferenz',
    subtitleHint: 'Läuft der Ton bereits in deiner bevorzugten Untertitelsprache, starten Untertitel ausgeschaltet.',
    remember: 'Meine Auswahl merken',
    rememberDescription:
      'Im Player gewählter Ton und Untertitel werden je Titel gemerkt, sodass die nächste Folge oder das Fortsetzen genauso startet.',
    clear: 'Gemerkte Auswahl löschen',
    clearConfirm: 'Gemerkte Ton- und Untertitel-Auswahl für alle Titel löschen?',
    clearAction: 'Löschen',
    clearCancel: 'Abbrechen',
    cleared: 'Gemerkte Auswahl gelöscht.',
    clearFailed: 'Gemerkte Auswahl konnte nicht gelöscht werden. Versuche es erneut.',
    saveFailed: 'Einstellung konnte nicht gespeichert werden. Versuche es erneut.',
    loadFailed: 'Wiedergabeeinstellungen konnten nicht geladen werden. Versuche es erneut.',
    retry: 'Erneut versuchen',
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
