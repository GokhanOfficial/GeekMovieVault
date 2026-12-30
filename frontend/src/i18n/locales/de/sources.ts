import { plural } from '../../message'

export default {
  auto: 'Automatisch',
  autoShort: 'Auto',
  notFound: 'Für diesen Titel wurden keine Quellen gefunden.',
  timedOut: 'Die Anbieter haben nicht rechtzeitig geantwortet. Versuche es erneut.',
  timedOutNamed: 'Die Anbieter haben nicht rechtzeitig geantwortet ({providers}). Versuche es erneut.',
  partial: 'Einige Anbieter haben nicht rechtzeitig geantwortet. Ein neuer Versuch findet vielleicht weitere Quellen.',
  partialNamed:
    'Einige Anbieter haben nicht rechtzeitig geantwortet ({providers}). Ein neuer Versuch findet vielleicht weitere Quellen.',
  download: {
    preparing: 'Download wird vorbereitet…',
    includesSubtitle: 'Die Datei enthält die ausgewählten externen Untertitel. Du kannst sie ein- und ausschalten.',
    without: 'Ohne Untertitel herunterladen',
  },
  stream: {
    failed: 'Quellen konnten nicht abgerufen werden. Versuche es erneut.',
    failedLater: 'Quellen konnten nicht abgerufen werden. Versuche es in ein paar Minuten erneut.',
    signIn: 'Melde dich an, um Quellen zu sehen.',
    rateLimited: 'Zu viele Anfragen. Versuche es gleich noch einmal.',
    unexpected: 'Der Server hat eine unerwartete Antwort geliefert.',
  },
  tokenFailed: 'Player-Link konnte nicht erstellt werden: kein Zugriffstoken vom Server erhalten. Versuche es erneut.',
  panel: {
    title: 'Quellen',
    hide: 'Quellen ausblenden',
    searching: 'Quellen werden gesucht. Das kann ein paar Sekunden dauern.',
    filtered: plural({
      one: '{count} von {total} Quellen',
      other: '{count} von {total} Quellen',
    }),
    found: plural({
      one: '{count} Quelle gefunden',
      other: '{count} Quellen gefunden',
    }),
    answered: plural({
      one: 'Antwort von {answered}/{count} Anbieter',
      other: 'Antwort von {answered}/{count} Anbietern',
    }),
    filters: 'Quellen filtern',
    pickEpisode: 'Wähle eine Folge, um Quellen anzuzeigen.',
    signIn: 'Für Quellen bitte anmelden.',
    list: 'Quellenliste',
    noMatch: 'Keine Quelle passt zu diesem Filter.',
    clearFilter: 'Filter zurücksetzen',
    pendingList: 'Anbieter ohne Antwort',
    pending: 'Ausstehend',
    pendingOne: 'Sucht',
    morePending: plural({
      one: 'und {count} weiterer Anbieter',
      other: 'und {count} weitere Anbieter',
    }),
    headerNote:
      'Ein direkter Link überträgt keine anbieterspezifischen Sitzungsdaten. Falls ein externer Player ihn nicht öffnet, lade das Video herunter.',
  },
  filter: {
    dub: 'Synchro',
    sub: 'Untertitel',
  },
  // "TR" marks Turkish audio/subtitle tracks, not the UI language.
  lang: {
    dub: 'TR Synchro',
    sub: 'TR Untertitel',
    dubSub: 'TR Synchro / Untertitel',
  },
  row: {
    play: 'Quelle „{source}“ abspielen',
    more: '{source}: Download und Link',
    downloadMkv: 'Quelle „{source}“ herunterladen (MKV)',
    downloadMkvTitle: 'Alle Tonspuren und Untertitel bleiben erhalten',
    downloadMp4: 'Quelle „{source}“ als MP4 herunterladen',
    copyAria: 'Direkten Link für „{source}“ kopieren',
    copy: 'Link',
    playing: 'Läuft',
    direct: 'Direkt',
    audioSummary: 'Ton · {summary}',
    subtitleSummary: 'Untertitel · {summary}',
    audioCount: plural({
      one: '{count} Tonspur',
      other: '{count} Tonspuren',
    }),
    subtitleCount: plural({
      one: '{count} Untertitel',
      other: '{count} Untertitel',
    }),
  },
  copy: {
    done: 'Kopiert',
    failed: 'Kopieren fehlgeschlagen: {reason}',
    noLink: 'Kein Link erhalten',
    emptyLink: 'Der Server hat keinen Link zurückgegeben.',
  },
} as const
