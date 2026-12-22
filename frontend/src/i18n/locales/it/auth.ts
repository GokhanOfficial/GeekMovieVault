import { plural } from '../../message'

export default {
  logout: 'Esci',
  login: {
    documentTitle: 'Accesso',
    sloganTop: 'Riprendi da dove',
    sloganBottom: 'avevi lasciato',
    pendingTitle: 'In attesa di approvazione',
    title: 'Accedi',
    pendingText: 'Per accedere all’archivio il tuo account deve essere approvato da un amministratore.',
    text: 'I tuoi film e le tue serie ti aspettano.',
    checkApproval: 'Verifica stato',
    withCasdoor: 'Accedi con Casdoor',
  },
  callback: {
    cancelled: 'Accesso con Casdoor annullato. Puoi riprovare.',
    expired: 'La richiesta di accesso è scaduta. Accedi di nuovo con Casdoor.',
    failed: 'Impossibile completare l’accesso con Casdoor. Puoi riprovare.',
    email: 'Conferma il tuo indirizzo e-mail su Casdoor per il primo accesso, poi riprova.',
    unavailable: 'Impossibile completare l’accesso in questo momento. Riprova tra poco.',
  },
  outage: {
    limitedTitle: 'Troppe richieste inviate',
    unreachableTitle: 'Server irraggiungibile',
    limitedDetail: 'Sono state inviate troppe richieste in poco tempo. Attendi qualche istante e riprova.',
    unreachableDetail: 'C’è un problema temporaneo sul server. Riprova tra qualche minuto.',
    errorCode: 'Codice errore:',
    noConnection: 'Nessuna connessione',
    // Concatenated directly after the status code without a separator.
    retryAfter: plural({
      one: ', riprova tra {count} secondo',
      many: ', riprova tra {count} secondi',
      other: ', riprova tra {count} secondi',
    }),
    retrying: 'Nuovo tentativo…',
  },
} as const
