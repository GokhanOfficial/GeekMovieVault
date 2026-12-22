import { saveTrackChoice, type TrackChoice } from '../api/preferences'

/**
 * Saves picks in the background, outside React so that leaving the page does
 * not lose one. One request per title at a time, always with the newest picks:
 * the server cannot receive them out of order.
 */
const unsaved = new Map<string, TrackChoice>()
const sending = new Set<string>()

/** Per account: another viewer on this browser must not get them. */
const keyOf = (userId: number, mediaId: string) => `${userId} ${mediaId}`

async function flush(key: string, mediaId: string) {
  if (sending.has(key)) return
  sending.add(key)
  for (let next = unsaved.get(key); next; ) {
    let failed = false
    try {
      await saveTrackChoice(mediaId, next)
    } catch (error) {
      console.error('Could not save the audio and subtitle choice', error)
      failed = true
    }
    const newest = unsaved.get(key)
    if (newest !== next) {
      next = newest
      continue
    }
    // A failed one stays, and goes out with the next pick or the next episode.
    if (!failed) unsaved.delete(key)
    break
  }
  sending.delete(key)
}

export function saveInBackground(userId: number, mediaId: string, part: TrackChoice) {
  const key = keyOf(userId, mediaId)
  unsaved.set(key, { ...unsaved.get(key), ...part })
  void flush(key, mediaId)
}

/** Tries a failed save again; does nothing when everything is saved. */
export function retryUnsaved(userId: number, mediaId: string) {
  void flush(keyOf(userId, mediaId), mediaId)
}

/** Picks the server does not have yet. */
export const unsavedChoice = (userId: number, mediaId: string): TrackChoice => unsaved.get(keyOf(userId, mediaId)) ?? {}

/** After the viewer deleted the saved picks: a failed save must not bring one back. */
export const forgetUnsaved = () => unsaved.clear()
