import { plural } from '../../message'

export default {
  logout: 'Sign out',
  login: {
    documentTitle: 'Sign in',
    sloganTop: 'Pick up right',
    sloganBottom: 'where you left off',
    pendingTitle: 'Approval pending',
    title: 'Sign in',
    pendingText: 'An admin needs to approve your account before you can access the archive.',
    text: 'Your movies and series are waiting.',
    checkApproval: 'Check approval status',
    // While the form is being prepared.
    opening: 'Preparing sign-in…',
    // Name of the tab list, for screen readers.
    methods: 'Sign-in method',
    tabs: { passkey: 'Passkey', password: 'Password' },
    passkeyText: 'Sign in with your fingerprint, face, or security key.',
    passkeyUnavailable: 'Passkeys aren’t available in this browser. Sign in with your password.',
    withPasskey: 'Sign in with passkey',
    identifier: 'Email or username',
    password: 'Password',
    submit: 'Sign in',
    // Shown to a signed-in viewer before changing security settings.
    confirmAccount: 'Enter the password for {account} to continue.',
    // Second step: a code from an authenticator app, or a one-time recovery code.
    totpText: 'Enter the 6-digit code from your authenticator app.',
    totpLabel: 'Verification code',
    lookupText: 'Enter one of your recovery codes. Each code works once.',
    lookupLabel: 'Recovery code',
    verify: 'Verify',
    useLookup: 'Use a recovery code',
    useTotp: 'Use authenticator app',
    switchAccount: 'Sign in with another account',
  },
  // Why a sign-in or an account change was refused, shown above the form.
  error: {
    generic: 'Something went wrong. Try again.',
    // The form was too old; a fresh one is already on screen.
    expired: 'The form expired and was refreshed. Try again.',
    credentials: 'Incorrect email, username, or password.',
    noAccount: 'No account matches those details.',
    unverified: 'The email address for this account hasn’t been verified yet.',
    locked: 'This account is locked or disabled.',
    tooMany: 'Too many attempts. Wait a moment and try again.',
    unreachable: 'Can’t reach the sign-in service. Try again in a moment.',
    // The browser did not send the new session cookie to this site.
    cookie: 'You signed in, but this site didn’t receive the session. Check your browser’s cookie settings.',
    required: 'This field is required.',
    passkeyCancelled: 'Passkey verification was canceled or timed out.',
    passkeyUnknown: 'This passkey isn’t registered to any account.',
    totp: 'Incorrect verification code. Try again.',
    lookup: 'Incorrect recovery code.',
    lookupUsed: 'This recovery code has already been used.',
    passwordRefused: 'Can’t use this password. Pick a longer, harder-to-guess one.',
    passwordSimilar: 'Password is too similar to your email address or username.',
    passwordShort: 'Password is too short.',
    passwordLeaked: 'This password appeared in a known data breach. Pick a different one.',
  },
  // A small bar over the page; what is playing goes on.
  session: {
    expired: 'Your session ended. Sign in again to continue.',
    unreachable: 'Can’t reach the server. You can pick up where you left off once you’re back online.',
    logoutFailed: 'Couldn’t sign you out — you’re still signed in. Try again in a moment.',
    signIn: 'Sign in',
    dismiss: 'Dismiss notice',
  },
  // Account security on the settings page.
  security: {
    title: 'Account security',
    description: 'Manage your passkeys, password, and two-step verification.',
    // Button, and link in the account menu.
    open: 'Account & passkey settings',
    saved: 'Changes saved.',
    expired: 'This form expired. Open it again.',
    passkeys: 'Passkeys',
    // A passkey without a name of its own.
    passkey: 'Passkey',
    passkeyAdd: 'Add a passkey',
    passkeyRemove: 'Remove passkey {name}',
    password: 'Password',
    passwordNew: 'New password',
    passwordChange: 'Change password',
    totp: 'Authenticator app',
    totpText: 'Scan the QR code with your authenticator app, then enter the code it shows.',
    totpQr: 'QR code for authenticator app',
    totpEnable: 'Enable',
    totpRemove: 'Remove authenticator app',
    codes: 'Recovery codes',
    codesConfirm: 'I’ve saved these codes',
    codesReveal: 'Show codes',
    codesNew: 'Generate new codes',
    codesDisable: 'Disable codes',
  },
  outage: {
    limitedTitle: 'Too many requests',
    unreachableTitle: 'Can’t reach the server',
    limitedDetail: 'Too many requests were sent in a short time. Wait a moment and try again.',
    unreachableDetail: 'There’s a temporary issue on the server. Try again in a few minutes.',
    errorCode: 'Error code:',
    noConnection: 'No connection',
    // Concatenated directly after the error code, so keep the leading comma and space.
    retryAfter: plural({
      one: ', try again in {count} second',
      other: ', try again in {count} seconds',
    }),
    retrying: 'Retrying…',
  },
} as const
