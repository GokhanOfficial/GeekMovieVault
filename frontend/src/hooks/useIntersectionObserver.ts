import { useCallback, useEffect, useRef, useState } from 'react'

interface UseIntersectionObserverProps {
  threshold?: number
  root?: Element | null
  rootMargin?: string
  onIntersect?: () => void
}

/**
 * Intersection observer with a **callback ref**.
 *
 * The previous version used a `useRef` object read inside `useEffect`, which
 * only ever saw `ref.current` as of the first commit. The sentinel in the
 * search results is rendered *conditionally* (it only exists once there are
 * results), so the effect ran while the node was still `null` and `observe()`
 * was never called — infinite scroll silently did nothing. A callback ref runs
 * on every mount/unmount of the node, which is exactly the lifecycle an
 * observer needs.
 */
export function useIntersectionObserver<T extends Element = HTMLDivElement>({
  threshold = 0,
  root = null,
  rootMargin = '0%',
  onIntersect,
}: UseIntersectionObserverProps = {}) {
  const [isIntersecting, setIsIntersecting] = useState(false)
  const observerRef = useRef<IntersectionObserver | null>(null)
  const onIntersectRef = useRef(onIntersect)

  useEffect(() => {
    onIntersectRef.current = onIntersect
  })

  const ref = useCallback(
    (node: T | null) => {
      observerRef.current?.disconnect()
      observerRef.current = null
      // Whatever the previous observer last reported no longer describes
      // anything: it has just been disconnected, and the state it wrote is the
      // only thing a caller reads. SearchPage arms its "must leave the band and
      // come back" gate from `isIntersecting === false`, so a `true` left behind
      // here keeps that gate closed until the *new* observer reports something —
      // and if the new configuration is one the node does not intersect at all,
      // that report may never come. A fresh observer starts out not
      // intersecting, so this is the state to start from.
      setIsIntersecting(false)
      if (!node) return

      const observer = new IntersectionObserver(
        ([entry]) => {
          setIsIntersecting(entry.isIntersecting)
          if (entry.isIntersecting) onIntersectRef.current?.()
        },
        { threshold, root, rootMargin }
      )
      observer.observe(node)
      observerRef.current = observer
    },
    [root, rootMargin, threshold]
  )

  return { ref, isIntersecting }
}
