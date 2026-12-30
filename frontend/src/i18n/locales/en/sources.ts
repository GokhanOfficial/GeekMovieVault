import { plural } from '../../message'

export default {
  auto: 'Auto',
  autoShort: 'Auto',
  notFound: 'No sources found for this title.',
  timedOut: 'Providers didn’t respond in time. Try again.',
  timedOutNamed: 'Providers didn’t respond in time ({providers}). Try again.',
  partial: 'Some providers didn’t respond in time. Try again to find more sources.',
  partialNamed: 'Some providers didn’t respond in time ({providers}). Try again to find more sources.',
  download: {
    preparing: 'Preparing your download…',
    includesSubtitle: 'The file will include the selected external subtitles. You can turn them on or off.',
    without: 'Download without subtitles',
  },
  stream: {
    failed: 'Couldn’t load sources. Try again.',
    failedLater: 'Couldn’t load sources. Try again in a few minutes.',
    signIn: 'Sign in to view sources.',
    rateLimited: 'Too many requests. Try again in a moment.',
    unexpected: 'The server returned an unexpected response.',
  },
  tokenFailed: 'Couldn’t create a player link because the server didn’t return an access token. Try again.',
  panel: {
    title: 'Sources',
    hide: 'Hide sources',
    searching: 'Searching for sources. This may take a few seconds.',
    // `{count}` selects the plural form, not `{total}`, so keep wording grammatical for any `count` of `total`.
    filtered: plural({ one: 'Showing {count} of {total}', other: 'Showing {count} of {total}' }),
    found: plural({ one: '{count} source found', other: '{count} sources found' }),
    answered: plural({
      one: '{answered}/{count} provider replied',
      other: '{answered}/{count} providers replied',
    }),
    filters: 'Filter sources',
    pickEpisode: 'Pick an episode to list its sources.',
    signIn: 'Sign in for sources.',
    list: 'Source list',
    noMatch: 'No sources match this filter.',
    clearFilter: 'Clear filter',
    pendingList: 'Providers still searching',
    pending: 'Waiting for',
    pendingOne: 'Searching',
    morePending: plural({ one: 'and {count} more provider', other: 'and {count} more providers' }),
    headerNote:
      'Direct links don’t include provider-specific session details. If a stream won’t open in an external player, try downloading the video instead.',
  },
  filter: {
    dub: 'Dubbed',
    sub: 'Subtitles',
  },
  // "TR" indicates Turkish audio/subtitle tracks offered by the source, not the interface language.
  lang: {
    dub: 'TR Dub',
    sub: 'TR Sub',
    dubSub: 'TR Dub / Sub',
  },
  row: {
    play: 'Play {source}',
    more: '{source}: download and link options',
    downloadMkv: 'Download {source} (MKV)',
    downloadMkvTitle: 'Keeps all audio and subtitle tracks',
    downloadMp4: 'Download {source} as MP4',
    copyAria: 'Copy direct link for {source}',
    copy: 'Link',
    playing: 'Playing',
    direct: 'Direct',
    audioSummary: 'Audio · {summary}',
    subtitleSummary: 'Subtitles · {summary}',
    audioCount: plural({ one: '{count} audio', other: '{count} audio' }),
    subtitleCount: plural({ one: '{count} subtitle', other: '{count} subtitles' }),
  },
  copy: {
    done: 'Copied',
    failed: 'Couldn’t copy: {reason}',
    noLink: 'Couldn’t get link',
    emptyLink: 'The server returned an empty link.',
  },
} as const
