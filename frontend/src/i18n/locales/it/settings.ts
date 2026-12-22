export default {
  language: {
    title: 'Lingua',
    description:
      'Scegli la lingua dell’interfaccia e di titoli, descrizioni e generi di film e serie (in mancanza di traduzione viene usato l’inglese). La preferenza viene salvata sul tuo account e applicata su tutti i tuoi dispositivi.',
    label: 'Lingua dell’interfaccia',
    saveFailed: 'Impossibile salvare la lingua. Riprova.',
    loadFailed: 'Impossibile caricare il pacchetto lingua selezionato. Controlla la connessione e riprova.',
  },
  playback: {
    title: 'Audio e sottotitoli',
    description:
      'I titoli si aprono nelle lingue scelte quando sono disponibili. Una scelta manuale nel player ha sempre la precedenza.',
    groups: {
      movie: 'Film',
      series: 'Serie e anime',
    },
    audioPrimary: '1ª lingua audio',
    audioSecondary: '2ª lingua audio',
    subtitlePrimary: '1ª lingua sottotitoli',
    subtitleSecondary: '2ª lingua sottotitoli',
    none: 'Nessuna preferenza',
    subtitleHint: 'Se l’audio è già nella lingua scelta per i sottotitoli, i sottotitoli partono disattivati.',
    remember: 'Ricorda le mie scelte',
    rememberDescription:
      'Audio e sottotitoli scelti nel player vengono memorizzati per ogni titolo, così il prossimo episodio o la ripresa si aprono allo stesso modo.',
    clear: 'Elimina scelte memorizzate',
    clearConfirm: 'Eliminare le scelte di audio e sottotitoli memorizzate per tutti i titoli?',
    clearAction: 'Elimina',
    clearCancel: 'Annulla',
    cleared: 'Scelte memorizzate eliminate.',
    clearFailed: 'Impossibile eliminare le scelte memorizzate. Riprova.',
    saveFailed: 'Impossibile salvare la preferenza. Riprova.',
    loadFailed: 'Impossibile caricare le preferenze di riproduzione. Riprova.',
    retry: 'Riprova',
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
