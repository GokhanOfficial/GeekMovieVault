import { useCallback, useEffect, useRef, useState } from 'react'
import { getAddonCatalog, type AddonCard, type AddonCatalogMeta } from '../../api/media'

/** On-demand browsing of one addon catalogue (for external catalogue addons). */
export function useAddonCatalog() {
  const [selected, setSelected] = useState<AddonCatalogMeta | null>(null)
  const [items, setItems] = useState<AddonCard[]>([])
  const [page, setPage] = useState(1)
  const [hasNext, setHasNext] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState(false)
  const controllerRef = useRef<AbortController | null>(null)

  const load = useCallback((cat: AddonCatalogMeta, nextPage: number, append: boolean) => {
    controllerRef.current?.abort()
    const controller = new AbortController()
    controllerRef.current = controller
    setLoading(true)
    setError(false)
    getAddonCatalog(
      { manifest_id: cat.manifest_id, catalog_id: cat.catalog_id, type: cat.type, page: nextPage },
      controller.signal,
    )
      .then((res) => {
        if (controller.signal.aborted || controllerRef.current !== controller) return
        const incoming = res.data.shelf?.items ?? []
        setItems((prev) => {
          if (!append) return incoming
          const merged = new Map<string, AddonCard>()
          for (const item of [...prev, ...incoming]) merged.set(item.token, item)
          return Array.from(merged.values())
        })
        setPage(res.data.page || nextPage)
        setHasNext(Boolean(res.data.has_next))
      })
      .catch((err) => {
        if (controller.signal.aborted || controllerRef.current !== controller) return
        console.error('Katalog yüklenemedi', err)
        setError(true)
      })
      .finally(() => {
        if (!controller.signal.aborted && controllerRef.current === controller) setLoading(false)
      })
  }, [])

  useEffect(() => () => controllerRef.current?.abort(), [])

  const select = useCallback(
    (cat: AddonCatalogMeta | null) => {
      setSelected(cat)
      setError(false)
      setItems([])
      setPage(1)
      setHasNext(false)
      if (!cat) {
        controllerRef.current?.abort()
        setLoading(false)
        return
      }
      load(cat, 1, false)
    },
    [load],
  )

  const loadMore = useCallback(() => {
    if (selected) load(selected, page + 1, true)
  }, [load, page, selected])

  const retry = useCallback(() => {
    if (!selected) return
    if (items.length > 0) load(selected, page + 1, true)
    else load(selected, 1, false)
  }, [items.length, load, page, selected])

  return { selected, select, items, hasNext, loading, error, loadMore, retry }
}
