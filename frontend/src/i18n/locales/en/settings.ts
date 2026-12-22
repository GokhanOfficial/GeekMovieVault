export default {
  language: {
    title: 'Language',
    description:
      'Choose the language used across the interface. Your choice is saved to your account and applies on all your devices.',
    label: 'Interface language',
    saveFailed: 'Couldn’t save your language preference. Try again.',
    loadFailed: 'Couldn’t load the selected language pack. Check your connection and try again.',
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
    twoFactor: 'Two-step verification',
    twoFactorTelegram: 'Enabled via Telegram',
    twoFactorOff: 'Off',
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
