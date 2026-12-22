export default {
  language: {
    title: 'Language',
    description:
      'Choose the language for the interface as well as movie and series titles, descriptions, and genres (English is used when a translation isn’t available). Your choice is saved to your account and applies on all your devices.',
    label: 'Interface language',
    saveFailed: 'Couldn’t save your language preference. Try again.',
    loadFailed: 'Couldn’t load the selected language pack. Check your connection and try again.',
  },
  playback: {
    title: 'Audio & subtitles',
    description:
      'Titles open with your preferred languages when available. A manual pick in the player always takes priority.',
    groups: {
      movie: 'Movies',
      series: 'Series and anime',
    },
    audioPrimary: '1st audio language',
    audioSecondary: '2nd audio language',
    subtitlePrimary: '1st subtitle language',
    subtitleSecondary: '2nd subtitle language',
    none: 'No preference',
    subtitleHint: 'If audio already plays in your preferred subtitle language, subtitles start off.',
    remember: 'Remember my picks',
    rememberDescription:
      'Audio and subtitle picks made in the player are remembered per title, so the next episode or a resume opens the same way.',
    clear: 'Delete remembered picks',
    clearConfirm: 'Delete remembered audio and subtitle picks for all titles?',
    clearAction: 'Delete',
    clearCancel: 'Cancel',
    cleared: 'Remembered picks deleted.',
    clearFailed: 'Couldn’t delete remembered picks. Try again.',
    saveFailed: 'Couldn’t save your preference. Try again.',
    loadFailed: 'Couldn’t load playback preferences. Try again.',
    retry: 'Try again',
  },
  documentTitle: 'Settings',
  title: 'Settings',
  connections: {
    title: 'Connections',
    description:
      'Sync your watch history and lists with the services you use. Your keys are stored privately for your account and never shown in plain text. Leave secret fields blank to keep their saved values.',
    loadFailed: 'Couldn’t load your connections. Try again.',
  },
  skip: {
    title: 'Skip intros and credits',
    description: 'By default, a “Skip” button appears in the player. Turn on any segment below to skip it automatically.',
    autoSkipIntro: 'Auto-skip intros',
    autoSkipRecap: 'Auto-skip recaps',
    autoSkipOutro: 'Auto-skip credits',
  },
  account: {
    title: 'Account',
    description: 'Contact your admin to change these details.',
    displayName: 'Display name',
    username: 'Username',
    memberSince: 'Member since',
    memberSinceUnknown: 'Unknown',
  },
  shortcuts: {
    title: 'Keyboard shortcuts',
    openSearch: 'Open search',
    moveResults: 'Move between results',
    openResult: 'Open selected result',
    close: 'Close search or active dialog',
    or: 'or',
  },
} as const
