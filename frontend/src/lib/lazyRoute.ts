import { lazy, type ComponentType } from 'react'

/** A route's code did not arrive, typically because a redeploy removed the old hashed chunks. */
export class ChunkLoadError extends Error {
  constructor(
    readonly reason: unknown,
    /** Taken at the moment of failure: by the time a boundary renders, the video is gone. */
    readonly duringPlayback: boolean,
  ) {
    super('Route chunk failed to load')
    this.name = 'ChunkLoadError'
  }
}

export function isVideoPlaying(): boolean {
  return Array.from(document.querySelectorAll('video')).some((video) => !video.paused && !video.ended)
}

/*
 * Marking the failure here, not through Vite's `vite:preloadError`: that event
 * also fires for the player's own imports, which handle their errors themselves.
 */
// eslint-disable-next-line @typescript-eslint/no-explicit-any -- the constraint React.lazy itself uses
export function lazyRoute<T extends ComponentType<any>>(load: () => Promise<{ default: T }>) {
  return lazy(() =>
    load().catch((error: unknown) => {
      throw new ChunkLoadError(error, isVideoPlaying())
    }),
  )
}
