import { Skeleton } from '../ui/skeleton'

/** The shape of a poster grid, captions included, so nothing shifts on arrival. */
export default function PosterGridSkeleton({ count = 18, className = '' }: { count?: number; className?: string }) {
  return (
    <div className={`poster-grid ${className}`} aria-busy="true">
      {Array.from({ length: count }, (_, index) => (
        <div key={index}>
          <Skeleton className="aspect-poster w-full" />
          <Skeleton className="mt-3 h-4 w-3/4" />
          <Skeleton className="mt-2 h-3.5 w-1/3" />
        </div>
      ))}
    </div>
  )
}
