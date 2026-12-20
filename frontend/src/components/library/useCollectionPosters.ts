import { useEffect, useRef, useState } from 'react'
import { getUserListItems, type UserList } from '../../api/tracking'

/** There is no preview endpoint, so the tiles borrow the item lists: few, in turn. */
const MAX_LISTS = 12
const PARALLEL = 3
const PER_LIST = 3

/** First posters of each collection, fetched quietly and dropped on unmount. */
export function useCollectionPosters(lists: UserList[], enabled: boolean): Record<number, string[]> {
  const [posters, setPosters] = useState<Record<number, string[]>>({})
  const asked = useRef(new Set<number>())
  const ids = lists
    .filter((list) => list.item_count > 0)
    .slice(0, MAX_LISTS)
    .map((list) => list.id)
    .join(',')

  useEffect(() => {
    if (!enabled || !ids) return
    const controller = new AbortController()
    const seen = asked.current
    const queue = ids.split(',').map(Number).filter((id) => !seen.has(id))
    const pending = new Set<number>()

    const worker = async () => {
      for (let id = queue.shift(); id !== undefined && !controller.signal.aborted; id = queue.shift()) {
        seen.add(id)
        pending.add(id)
        try {
          const { items } = await getUserListItems(id, controller.signal)
          if (controller.signal.aborted) return
          const found = items.map((item) => item.poster).filter(Boolean).slice(0, PER_LIST)
          setPosters((prev) => ({ ...prev, [id]: found }))
        } catch {
          // A tile without posters is still a tile.
        }
        pending.delete(id)
      }
    }
    for (let i = 0; i < PARALLEL; i++) void worker()

    return () => {
      controller.abort()
      // Cut off mid-flight: these may be asked for again.
      pending.forEach((id) => seen.delete(id))
    }
  }, [ids, enabled])

  return posters
}
