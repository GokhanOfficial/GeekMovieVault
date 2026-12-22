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
    // While the form is being prepared.
    opening: 'Preparazione dell’accesso…',
    // Name of the tab list, for screen readers.
    methods: 'Metodo di accesso',
    tabs: { passkey: 'Passkey', password: 'Password' },
    passkeyText: 'Accedi con impronta, volto o chiave di sicurezza.',
    passkeyUnavailable: 'Le passkey non sono disponibili in questo browser. Accedi con la password.',
    withPasskey: 'Accedi con una passkey',
    identifier: 'E-mail o nome utente',
    password: 'Password',
    submit: 'Accedi',
    // Shown to a signed-in viewer before changing security settings.
    confirmAccount: 'Inserisci la password di {account} per continuare.',
    // Second step: a code from an authenticator app, or a one-time recovery code.
    totpText: 'Inserisci il codice a 6 cifre della tua app di autenticazione.',
    totpLabel: 'Codice di verifica',
    lookupText: 'Inserisci uno dei tuoi codici di recupero. Ogni codice vale una sola volta.',
    lookupLabel: 'Codice di recupero',
    verify: 'Verifica',
    useLookup: 'Usa un codice di recupero',
    useTotp: 'Usa l’app di autenticazione',
    switchAccount: 'Accedi con un altro account',
  },
  // Why a sign-in or an account change was refused, shown above the form.
  error: {
    generic: 'Operazione non riuscita. Riprova.',
    // The form was too old; a fresh one is already on screen.
    expired: 'Il modulo è scaduto ed è stato ricaricato. Riprova.',
    credentials: 'E-mail, nome utente o password errati.',
    noAccount: 'Nessun account corrisponde a questi dati.',
    unverified: 'L’indirizzo e-mail di questo account non è ancora stato verificato.',
    locked: 'Questo account è bloccato o disattivato.',
    tooMany: 'Troppi tentativi. Attendi qualche istante e riprova.',
    unreachable: 'Servizio di accesso irraggiungibile. Riprova tra poco.',
    // The browser did not send the new session cookie to this site.
    cookie: 'Accesso effettuato, ma questo sito non ha ricevuto la sessione. Controlla le impostazioni dei cookie del browser.',
    required: 'Questo campo è obbligatorio.',
    passkeyCancelled: 'Verifica con passkey annullata o scaduta.',
    passkeyUnknown: 'Questa passkey non è associata a nessun account.',
    totp: 'Codice di verifica errato. Riprova.',
    lookup: 'Codice di recupero errato.',
    lookupUsed: 'Questo codice di recupero è già stato usato.',
    passwordRefused: 'Questa password non può essere usata. Scegline una più lunga e difficile da indovinare.',
    passwordSimilar: 'La password è troppo simile alla tua e-mail o al tuo nome utente.',
    passwordShort: 'La password è troppo corta.',
    passwordLeaked: 'Questa password compare in violazioni di dati note. Scegline un’altra.',
  },
  // A small bar over the page; what is playing goes on.
  session: {
    expired: 'La tua sessione è scaduta. Accedi di nuovo per continuare.',
    unreachable: 'Server irraggiungibile. Appena torna la connessione potrai riprendere da dove avevi lasciato.',
    logoutFailed: 'Impossibile uscire: la sessione è ancora attiva. Riprova tra poco.',
    signIn: 'Accedi',
    dismiss: 'Chiudi avviso',
  },
  // Account security on the settings page.
  security: {
    title: 'Sicurezza dell’account',
    description: 'Gestisci le tue passkey, la password e la verifica in due passaggi.',
    // Button, and link in the account menu.
    open: 'Account e passkey',
    saved: 'Modifiche salvate.',
    expired: 'Il modulo è scaduto. Riaprilo.',
    passkeys: 'Passkey',
    // A passkey without a name of its own.
    passkey: 'Passkey',
    passkeyAdd: 'Aggiungi passkey',
    passkeyRemove: 'Rimuovi passkey {name}',
    password: 'Password',
    passwordNew: 'Nuova password',
    passwordChange: 'Cambia password',
    totp: 'App di autenticazione',
    totpText: 'Scansiona il codice QR con la tua app di autenticazione, poi inserisci il codice mostrato.',
    totpQr: 'Codice QR per l’app di autenticazione',
    totpEnable: 'Attiva',
    totpRemove: 'Rimuovi app di autenticazione',
    codes: 'Codici di recupero',
    codesConfirm: 'Ho salvato questi codici',
    codesReveal: 'Mostra codici',
    codesNew: 'Genera nuovi codici',
    codesDisable: 'Disattiva codici',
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
