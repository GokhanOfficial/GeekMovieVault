import { Suspense, lazy, useState, type ComponentType, type ReactNode } from 'react'
import RouteLoading from '../components/layout/RouteLoading'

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

export type LazyRoute = ComponentType & { preload: () => Promise<void> }

/**
 * A page whose code is a separate download.
 *
 * Every page brings its own Suspense boundary. Under a shared one React treats
 * a navigation as a transition and keeps the previous page on screen, with no
 * sign that the click was seen, until the next page's code has arrived.
 *
 * `preload()` fetches the code ahead of the click, when it would have to share
 * a slow line with every picture of the page the viewer is leaving.
 */
export function lazyRoute(load: () => Promise<{ default: ComponentType }>, fallback: ReactNode = <RouteLoading />): LazyRoute {
  let loaded: ComponentType | undefined
  /*
   * Marking the failure here, not through Vite's `vite:preloadError`: that event
   * also fires for the player's own imports, which handle their errors themselves.
   */
  const Lazy = lazy(() =>
    load().catch((error: unknown) => {
      throw new ChunkLoadError(error, isVideoPlaying())
    }),
  )

  function Route() {
    // Chosen once per mount: switching later would remount the page.
    const [Page] = useState<ComponentType>(() => loaded ?? Lazy)
    return (
      <Suspense fallback={fallback}>
        <Page />
      </Suspense>
    )
  }

  Route.preload = async () => {
    try {
      loaded = (await load()).default
    } catch {
      // Not an error yet: opening the page asks again, and reports it.
    }
  }

  return Route
}
