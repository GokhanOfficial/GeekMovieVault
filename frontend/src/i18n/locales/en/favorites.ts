import { plural } from '../../message'

export default {
  heading: 'My favorites',
  record: 'Entry #{id}',
  loadFailed: 'Couldn’t load favorites. Check your connection and try again.',
  removeFailed: 'Couldn’t remove from favorites. Try again.',
  unreachable: 'Couldn’t reach your favorites',
  emptyTitle: 'No favorites yet',
  emptyText: 'Tap the heart on any title’s page to keep it here.',
  discover: 'Discover',
  count: plural({ one: '{count} title', other: '{count} titles' }),
  // `{items}` is `count` above; `{count}` is the number of unresolved entries.
  countWithUnresolved: plural({
    one: '{items}, {count} entry couldn’t be resolved',
    other: '{items}, {count} entries couldn’t be resolved',
  }),
  removeLabel: '{title} — remove from favorites',
  unresolvedHeading: 'Entries that can no longer be opened',
  unresolvedText:
    'These are left over from an older archive and no longer exist in the current catalog. If you’ve added the newer version, you can remove them.',
  confirmTitle: 'Remove from favorites?',
  confirmText: '{title} will be removed from your favorites. This can’t be undone.',
  remove: 'Remove',
  removing: 'Removing',
} as const
