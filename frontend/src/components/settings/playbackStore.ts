/**
 * The playback preferences as the settings page edits them: a change is shown at
 * once and then saved. It lives outside React so queued saves still finish, in
 * order, after the viewer has left the page.
 */
import {
  getPreferences,
  updatePreferences,
  type PlaybackGroup,
  type PlaybackPreferences,
  type Preferences,
  type PreferencesPatch,
} from '../../api/preferences'

export interface PlaybackSettings extends Record<PlaybackGroup, PlaybackPreferences> {
  remember_tracks: boolean
}

export interface PlaybackState {
  /** Null while loading and after a failed load. */
  values: PlaybackSettings | null
  loadFailed: boolean
  /** A change was undone because it could not be saved. */
  saveFailed: boolean
}

type Key = keyof PlaybackSettings

const IDLE: PlaybackState = { values: null, loadFailed: false, saveFailed: false }

let state = IDLE
const listeners = new Set<() => void>()

/** What the account holds, as far as the server has answered. */
let confirmed: PlaybackSettings | null = null
/** Changed, but not yet part of a request. */
const unsent = new Set<Key>()
/** Undone by a failure and not saved since. */
const failed = new Set<Key>()
/** Saves run one at a time, so the server cannot receive them out of order. */
let queue: Promise<void> = Promise.resolve()
let latestLoad = 0

export const getPlaybackState = () => state

export function subscribePlayback(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

function update(patch: Partial<PlaybackState>) {
  state = { ...state, ...patch }
  listeners.forEach((listener) => listener())
}

const fromResponse = ({ remember_tracks, playback }: Preferences): PlaybackSettings => ({
  remember_tracks,
  movie: playback.movie,
  series: playback.series,
})

export async function loadPlayback(): Promise<void> {
  const id = ++latestLoad
  update(IDLE)
  // Reading before the earlier saves are through would show what they replace.
  await queue
  try {
    const { data } = await getPreferences()
    if (id !== latestLoad) return
    confirmed = fromResponse(data)
    failed.clear()
    update({ values: confirmed, loadFailed: false, saveFailed: false })
  } catch (error) {
    if (id !== latestLoad) return
    console.error('Could not load the playback preferences', error)
    update({ loadFailed: true })
  }
}

/** Sends everything that changed since the last request, in its newest form. */
async function flush() {
  const values = state.values
  if (!values || unsent.size === 0) return
  const keys = [...unsent]
  unsent.clear()

  const patch: PreferencesPatch = {}
  for (const key of keys) {
    if (key === 'remember_tracks') patch.remember_tracks = values.remember_tracks
    else patch.playback = { ...patch.playback, [key]: values[key] }
  }

  try {
    const { data } = await updatePreferences(patch)
    confirmed = fromResponse(data)
    keys.forEach((key) => failed.delete(key))
  } catch (error) {
    console.error('Could not save the playback preferences', error)
    // A newer change to the same field is still on its way and decides instead.
    keys.filter((key) => !unsent.has(key)).forEach((key) => failed.add(key))
  }

  if (!state.values || !confirmed) return
  // Settled fields show what the account holds; newer changes stay on screen.
  const next: PlaybackSettings = { ...state.values }
  for (const key of keys) {
    if (!unsent.has(key)) Object.assign(next, { [key]: confirmed[key] })
  }
  update({ values: next, saveFailed: failed.size > 0 })
}

export function changePlayback(patch: Partial<PlaybackSettings>): void {
  if (!state.values) return
  unsent.add('remember_tracks' in patch ? 'remember_tracks' : 'movie' in patch ? 'movie' : 'series')
  failed.clear()
  update({ values: { ...state.values, ...patch }, saveFailed: false })
  queue = queue.then(flush)
}

/** Test seam. */
export function resetPlaybackStore() {
  state = IDLE
  confirmed = null
  unsent.clear()
  failed.clear()
  queue = Promise.resolve()
  latestLoad += 1
}
