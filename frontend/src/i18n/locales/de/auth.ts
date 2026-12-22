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
    withCasdoor: 'Mit Casdoor anmelden',
  },
  callback: {
    cancelled: 'Anmeldung bei Casdoor abgebrochen. Du kannst es erneut versuchen.',
    expired: 'Die Anmeldeanfrage ist abgelaufen. Melde dich erneut über Casdoor an.',
    failed: 'Anmeldung bei Casdoor fehlgeschlagen. Du kannst es erneut versuchen.',
    email: 'Bestätige für die erste Anmeldung deine E-Mail-Adresse bei Casdoor und versuche es erneut.',
    unavailable: 'Anmeldung derzeit nicht möglich. Versuche es gleich noch einmal.',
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
