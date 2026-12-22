export default {
  language: {
    title: 'Lingua',
    description:
      'Scegli la lingua dell’interfaccia. La preferenza viene salvata sul tuo account e applicata su tutti i tuoi dispositivi.',
    label: 'Lingua dell’interfaccia',
    saveFailed: 'Impossibile salvare la lingua. Riprova.',
    loadFailed: 'Impossibile caricare il pacchetto lingua selezionato. Controlla la connessione e riprova.',
  },
  documentTitle: 'Impostazioni',
  title: 'Impostazioni',
  connections: {
    title: 'Connessioni',
    description:
      'Sincronizza la cronologia e le liste con i servizi che usi. Le chiavi restano private sul tuo account e non vengono mai mostrate in chiaro. I campi segreti lasciati vuoti mantengono il valore salvato.',
    loadFailed: 'Impossibile caricare le connessioni. Riprova.',
  },
  skip: {
    title: 'Salta intro e titoli di coda',
    description:
      'Per impostazione predefinita nel player compare il pulsante “Salta”. Le parti attivate qui vengono saltate in automatico.',
    autoSkipIntro: 'Salta intro in automatico',
    autoSkipRecap: 'Salta riassunto in automatico',
    autoSkipOutro: 'Salta titoli di coda in automatico',
  },
  account: {
    title: 'Account',
    description: 'Questi dati possono essere modificati da un amministratore.',
    displayName: 'Nome visualizzato',
    username: 'Nome utente',
    twoFactor: 'Verifica in due passaggi',
    twoFactorTelegram: 'Attiva tramite Telegram',
    twoFactorOff: 'Disattivata',
    memberSince: 'Iscritto dal',
    memberSinceUnknown: 'Sconosciuto',
  },
  shortcuts: {
    title: 'Scorciatoie da tastiera',
    openSearch: 'Apri ricerca',
    moveResults: 'Spostati tra i risultati',
    openResult: 'Apri risultato selezionato',
    close: 'Chiudi ricerca o finestra aperta',
    or: 'o',
  },
} as const
