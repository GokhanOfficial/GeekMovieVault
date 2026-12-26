import { useEffect, useRef, useState } from 'react'
import { getUserListItems, type UserList } from '../../api/tracking'

/** There is no preview endpoint, so the tiles borrow the item lists: few, in turn. */
const MAX_LISTS = 12
const PARALLEL = 3
const PER_LIST = 3

/** First posters of each collection, re-fetched when a list's count or timestamp changes. */
export function useCollectionPosters(lists: UserList[], enabled: boolean): Record<number, string[]> {
  const [posters, setPosters] = useState<Record<number, string[]>>({})
  const asked = useRef(new Map<number, string>())
  const signature = lists
    .filter((list) => list.item_count > 0)
    .slice(0, MAX_LISTS)
    .map((list) => `${list.id}:${list.item_count}:${list.updated_at}`)
    .join(',')

  useEffect(() => {
    if (!enabled) return
    const controller = new AbortController()
    const seen = asked.current
    const entries = signature
      ? signature.split(',').map((entry) => {
          const [rawId, rawCount] = entry.split(':')
          return { id: Number(rawId), count: Number(rawCount), version: entry }
        })
      : []

    const activeIds = new Set(entries.map((entry) => entry.id))
    const cleared: number[] = []
    for (const id of [...seen.keys()]) {
      if (!activeIds.has(id)) {
        seen.delete(id)
        cleared.push(id)
      }
    }

    const queue: Array<{ id: number; version: string }> = []
    for (const entry of entries) {
      if (entry.count <= 0) {
        seen.delete(entry.id)
        cleared.push(entry.id)
        continue
      }
      if (seen.get(entry.id) !== entry.version) {
        queue.push({ id: entry.id, version: entry.version })
      }
    }

    if (cleared.length > 0) {
      setPosters((prev) => {
        let changed = false
        const next = { ...prev }
        for (const id of cleared) {
          if (id in next) {
            delete next[id]
            changed = true
          }
        }
        return changed ? next : prev
      })
    }

    if (queue.length === 0) return
    const pending = new Map<number, string | undefined>()

    const worker = async () => {
      for (let next = queue.shift(); next !== undefined && !controller.signal.aborted; next = queue.shift()) {
        pending.set(next.id, seen.get(next.id))
        seen.set(next.id, next.version)
        try {
          const { items } = await getUserListItems(next.id, controller.signal, { background: true })
          if (controller.signal.aborted) return
          const found = items.map((item) => item.poster).filter(Boolean).slice(0, PER_LIST)
          setPosters((prev) => ({ ...prev, [next.id]: found }))
        } catch {
          // A tile without posters is still a tile; allow a later retry if it failed.
          const previous = pending.get(next.id)
          if (previous === undefined) seen.delete(next.id)
          else seen.set(next.id, previous)
        }
        pending.delete(next.id)
      }
    }
    for (let i = 0; i < PARALLEL; i++) void worker()

    return () => {
      controller.abort()
      // Cut off mid-flight: restore the previous version so these are asked for again.
      for (const [id, previous] of pending) {
        if (previous === undefined) seen.delete(id)
        else seen.set(id, previous)
      }
    }
  }, [signature, enabled])

  return posters
}
