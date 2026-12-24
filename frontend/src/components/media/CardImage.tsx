import type { ComponentPropsWithoutRef } from 'react'
import { cancelUnfinishedImage } from '../../lib/cancelImage'

/** Artwork on a card or a row: fetched when it nears the screen, behind everything else, and not after the viewer has left. */
export default function CardImage({ alt, ...props }: ComponentPropsWithoutRef<'img'>) {
  return <img ref={cancelUnfinishedImage} alt={alt} loading="lazy" decoding="async" fetchPriority="low" {...props} />
}
