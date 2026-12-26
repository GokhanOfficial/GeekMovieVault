interface ActiveHold {
  cancelTimer: () => void
  onExpire?: () => void
}

const canceled = new WeakMap<HTMLImageElement, Array<[name: string, value: string]>>()
const paused = new WeakMap<HTMLImageElement, Array<[name: string, value: string]>>()
const mounted = new Set<HTMLImageElement>()
const holds = new Map<symbol, ActiveHold>()

/** Ceiling for one pause hold so a stuck or throwing caller can never freeze artwork. */
export const DEFAULT_PAUSE_TIMEOUT_MS = 8_000

/** Hard ceiling for one continuous pause session, even when multiple holds overlap. */
export const MAX_CONTINUOUS_PAUSE_MS = 20_000

export interface PauseImagesOptions {
  /** Called if the hold ends automatically due to its timeout or the continuous-pause ceiling. */
  onExpire?: () => void
}

let onlineListening = false
let retryPending = false
let sessionDeadline: number | null = null
let sessionTimer: ReturnType<typeof setTimeout> | null = null

function clearSessionTimer() {
  if (sessionTimer !== null) {
    clearTimeout(sessionTimer)
    sessionTimer = null
  }
  sessionDeadline = null
}

function expireSession() {
  clearSessionTimer()
  if (holds.size === 0) return
  const expired = [...holds.values()]
  holds.clear()
  for (const hold of expired) hold.cancelTimer()
  resumeAll()
  for (const hold of expired) hold.onExpire?.()
}

function takeAttributes(img: HTMLImageElement): Array<[string, string]> {
  const taken: Array<[string, string]> = []
  // `srcset` too: with it left in place the browser simply picks from there.
  for (const name of ['srcset', 'src']) {
    const value = img.getAttribute(name)
    if (value === null) continue
    taken.push([name, value])
    img.removeAttribute(name)
  }
  return taken
}

function restoreAttributes(img: HTMLImageElement, taken: Array<[string, string]>) {
  // Restore `src` before `srcset`, skipping any attribute React replaced while paused.
  for (let i = taken.length - 1; i >= 0; i--) {
    const [name, value] = taken[i]
    if (!img.hasAttribute(name)) img.setAttribute(name, value)
  }
}

function pauseOne(img: HTMLImageElement) {
  if (img.complete || paused.has(img)) return
  const taken = takeAttributes(img)
  if (taken.length > 0) paused.set(img, taken)
}

function pauseAll() {
  for (const img of mounted) pauseOne(img)
}

function resumeAll() {
  for (const img of mounted) {
    const taken = paused.get(img)
    if (!taken) continue
    paused.delete(img)
    if (!img.isConnected) continue
    restoreAttributes(img, taken)
  }
  if (retryPending) retryBrokenImages()
}

/** Retries mounted images that failed while offline or during a network drop. */
export function retryBrokenImages() {
  if (holds.size > 0) {
    retryPending = true
    return
  }
  retryPending = false
  for (const img of mounted) {
    if (!img.isConnected || paused.has(img)) continue
    if (!img.complete || img.naturalWidth > 0) continue
    const taken = takeAttributes(img)
    if (taken.length > 0) restoreAttributes(img, taken)
  }
}

function ensureOnlineListener() {
  if (onlineListening || typeof window === 'undefined') return
  onlineListening = true
  window.addEventListener('online', retryBrokenImages)
}

/**
 * Temporarily pauses unfinished artwork downloads so interactive API requests
 * or video playback startup/recovery do not queue behind loading posters/stills.
 *
 * Returns an idempotent release callback. Each hold has its own safety timeout
 * and shares a non-extendable continuous-pause deadline so overlapping holds
 * cannot suspend artwork indefinitely.
 */
export function pauseUnfinishedImages(
  maxMs = DEFAULT_PAUSE_TIMEOUT_MS,
  options?: PauseImagesOptions,
): () => void {
  const requestedMs =
    maxMs > 0 && Number.isFinite(maxMs)
      ? Math.min(maxMs, MAX_CONTINUOUS_PAUSE_MS)
      : DEFAULT_PAUSE_TIMEOUT_MS
  const now = Date.now()

  if (holds.size > 0 && sessionDeadline !== null && now >= sessionDeadline) {
    expireSession()
    options?.onExpire?.()
    return () => undefined
  }

  const token = Symbol('artwork-pause')
  const wasIdle = holds.size === 0
  if (wasIdle) {
    sessionDeadline = now + MAX_CONTINUOUS_PAUSE_MS
    sessionTimer = setTimeout(expireSession, MAX_CONTINUOUS_PAUSE_MS)
  }

  const remainingSessionMs =
    sessionDeadline !== null ? Math.max(0, sessionDeadline - now) : MAX_CONTINUOUS_PAUSE_MS
  const effectiveMs = Math.min(requestedMs, remainingSessionMs)

  let timer: ReturnType<typeof setTimeout> | null = null
  const cancelTimer = () => {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }
  const release = (expired = false) => {
    if (!holds.has(token)) return
    cancelTimer()
    holds.delete(token)
    if (holds.size === 0) {
      clearSessionTimer()
      resumeAll()
    }
    if (expired) options?.onExpire?.()
  }

  holds.set(token, { cancelTimer, onExpire: options?.onExpire })
  if (wasIdle) pauseAll()

  timer = setTimeout(() => release(true), effectiveMs)

  return () => release(false)
}

/** True while at least one priority action is holding unfinished artwork paused. */
export function isArtworkPaused(): boolean {
  return holds.size > 0
}

/**
 * Ref for an `<img>`: gives up its download when the picture leaves the page,
 * pauses it while a same-page priority action or playback startup is running,
 * and retries failed images when connectivity returns.
 */
export function cancelUnfinishedImage(img: HTMLImageElement | null) {
  if (!img) return
  ensureOnlineListener()
  // StrictMode runs a ref twice on the same element: put back what the first cleanup took.
  for (const [name, value] of canceled.get(img) ?? []) img.setAttribute(name, value)
  canceled.delete(img)

  mounted.add(img)
  if (holds.size > 0) pauseOne(img)

  return () => {
    mounted.delete(img)
    const held = paused.get(img)
    if (held) {
      paused.delete(img)
      canceled.set(img, held)
      return
    }
    if (img.complete) return
    const taken = takeAttributes(img)
    if (taken.length > 0) canceled.set(img, taken)
  }
}
