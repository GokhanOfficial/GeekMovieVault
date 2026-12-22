import { useEffect, useState } from 'react'
import { getSimilar, type MediaItem, type MediaType } from '../../api/media'
import MediaCard from '../media/MediaCard'
import Rail from './Rail'
import { useT } from '../../i18n'

/** A quiet last row. It never reports a failure: the page is complete without it. */
export default function SimilarTitles({ mediaId, type }: { mediaId: string; type: MediaType }) {
  const t = useT()
  const [items, setItems] = useState<MediaItem[]>([])

  useEffect(() => {
    const controller = new AbortController()
    getSimilar(mediaId, type, 18, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return
        const list = Array.isArray(res.data?.items) ? res.data.items : []
        setItems(list.filter((item) => item.id !== mediaId))
      })
      .catch(() => {
        // Silent by design.
      })
    return () => controller.abort()
  }, [mediaId, type])

  if (items.length === 0) return null
  return (
    <Rail title={t('detail.similar')}>
      {items.map((item) => (
        <li key={item.id} className="w-32 shrink-0 md:w-44">
          <MediaCard item={item} />
        </li>
      ))}
    </Rail>
  )
}
