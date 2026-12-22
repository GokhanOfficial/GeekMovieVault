import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  getPreferences,
  getTrackChoice,
  type PlaybackGroup,
  type PlaybackPreferences,
  type TrackChoice,
} from '../api/preferences'
import { retryUnsaved, saveInBackground, unsavedChoice } from './trackChoiceSaver'

export interface TrackMemory {
  /** Loaded, or failed to: playback never waits for this. */
  ready: boolean
  defaults: PlaybackPreferences
  /** The picks that hold for this episode. */
  choice: TrackChoice
  onPick: (part: TrackChoice) => void
}

interface Loaded {
  ready: boolean
  /** Null when loading failed: nothing says whether picks may be used. */
  remember: boolean | null
  defaults: PlaybackPreferences
  saved: TrackChoice
}

const NO_DEFAULTS: PlaybackPreferences = { audio: ['', ''], subtitle: ['', ''] }
const NOTHING: Loaded = { ready: false, remember: null, defaults: NO_DEFAULTS, saved: {} }

/**
 * The viewer's default languages and what they picked by hand for one title.
 * Loaded when the title opens, so a change made in Settings holds from the next
 * title page on. Picks made here count at once, whether or not they are saved.
 */
export function useTrackMemory(
  userId: number | undefined,
  mediaId: string,
  group: PlaybackGroup,
  /** Changes with the episode; '' while nothing plays. */
  episode: string,
): TrackMemory {
  const [loaded, setLoaded] = useState(NOTHING)
  const [titlePicks, setTitlePicks] = useState<TrackChoice>({})
  const [episodePicks, setEpisodePicks] = useState<{ episode: string; choice: TrackChoice }>({ episode, choice: {} })
  const [attempt, setAttempt] = useState(0)
  const failedRef = useRef(false)

  useEffect(() => {
    if (userId === undefined) return
    const controller = new AbortController()
    failedRef.current = false
    void Promise.allSettled([getPreferences(controller.signal), getTrackChoice(mediaId, controller.signal)]).then(
      ([preferences, choice]) => {
        if (controller.signal.aborted) return
        failedRef.current = preferences.status === 'rejected' || choice.status === 'rejected'
        const settings = preferences.status === 'fulfilled' ? preferences.value.data : undefined
        const remember = settings?.remember_tracks ?? null
        const saved = choice.status === 'fulfilled' ? choice.value.data?.choice : null
        setLoaded({
          ready: true,
          remember,
          defaults: settings?.playback?.[group] ?? NO_DEFAULTS,
          saved: remember === false ? {} : { ...saved, ...(remember && unsavedChoice(userId, mediaId)) },
        })
      },
    )
    return () => controller.abort()
  }, [userId, mediaId, group, attempt])

  // The next episode is another chance for whatever failed before.
  useEffect(() => {
    if (userId === undefined || !episode) return
    retryUnsaved(userId, mediaId)
    if (failedRef.current) setAttempt((n) => n + 1)
  }, [userId, mediaId, episode])

  const { ready, remember, defaults, saved } = loaded
  const onPick = useCallback(
    (part: TrackChoice) => {
      if (userId === undefined) return
      setEpisodePicks((prev) => ({
        episode,
        choice: prev.episode === episode ? { ...prev.choice, ...part } : part,
      }))
      setTitlePicks((prev) => ({ ...prev, ...part }))
      // Not known yet: the server checks the switch itself.
      if (remember !== false) saveInBackground(userId, mediaId, part)
    },
    [userId, mediaId, episode, remember],
  )

  return useMemo(
    () => ({
      ready,
      defaults,
      choice: {
        ...saved,
        ...(remember && titlePicks),
        // Another source for the same episode keeps the pick even with remembering off.
        ...(episodePicks.episode === episode && episodePicks.choice),
      },
      onPick,
    }),
    [ready, defaults, saved, remember, titlePicks, episodePicks, episode, onPick],
  )
}
