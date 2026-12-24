import { tmdbSize } from '../../lib/image'
import { cancelUnfinishedImage } from '../../lib/cancelImage'

/**
 * The light a film throws on the room.
 *
 * One heavily blurred, low-resolution copy of the artwork fixed behind the
 * page. It is the only decorative colour in the app, and it always belongs to
 * a title the viewer is looking at. A w300 rendition is plenty: nothing sharper
 * than an 80px blur ever reaches the screen.
 */
export default function Ambient({ src, strength = 0.5 }: { src?: string | null; strength?: number }) {
  if (!src) return null
  return (
    <div className="pointer-events-none fixed inset-0 -z-10 overflow-hidden" aria-hidden="true">
      <img
        ref={cancelUnfinishedImage}
        key={src}
        src={tmdbSize(src, 'w300')}
        alt=""
        decoding="async"
        className="h-full w-full scale-125 animate-fade-in object-cover blur-[80px] saturate-150"
        style={{ opacity: strength }}
      />
      <div className="absolute inset-0 bg-background/55" />
    </div>
  )
}
