const canceled = new WeakMap<HTMLImageElement, Array<[name: string, value: string]>>()
const paused = new WeakMap<HTMLImageElement, Array<[name: string, value: string]>>()
const mounted = new Set<HTMLImageElement>()
const holds = new Set<symbol>()

/** Ceiling for one pause hold so a stuck or throwing caller can never freeze artwork. */
export const DEFAULT_PAUSE_TIMEOUT_MS = 8_000

let onlineListening = false
let retryPending = false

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
 * Returns an idempotent release callback. A safety timeout ensures a stuck,
 * aborted, or throwing request can never leave artwork paused indefinitely.
 */
export function pauseUnfinishedImages(maxMs = DEFAULT_PAUSE_TIMEOUT_MS): () => void {
  const token = Symbol('artwork-pause')
  const wasIdle = holds.size === 0
  holds.add(token)
  if (wasIdle) pauseAll()

  let timer: ReturnType<typeof setTimeout> | null = null
  const release = () => {
    if (!holds.has(token)) return
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
    holds.delete(token)
    if (holds.size === 0) resumeAll()
  }

  if (maxMs > 0 && Number.isFinite(maxMs)) {
    timer = setTimeout(release, maxMs)
  }

  return release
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
