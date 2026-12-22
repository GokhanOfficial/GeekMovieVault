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
    withCasdoor: 'Sign in with Casdoor',
  },
  callback: {
    cancelled: 'Casdoor sign-in was canceled. You can try again.',
    expired: 'Your sign-in request expired. Sign in with Casdoor again.',
    failed: 'Couldn’t finish signing in with Casdoor. You can try again.',
    email: 'Verify your email address in Casdoor before signing in for the first time, then try again.',
    unavailable: 'Sign-in isn’t available right now. Try again in a moment.',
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
