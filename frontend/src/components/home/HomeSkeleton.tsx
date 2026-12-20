import { Skeleton } from '../ui/skeleton'
import { HERO_BOX } from './Hero'
import { SLOT } from './Rail'

export function HeroSkeleton() {
  return (
    <div className={HERO_BOX} data-testid="hero-skeleton">
      <div className="gutter flex h-full flex-col justify-end gap-5 pb-10 md:pb-28">
        <Skeleton className="h-20 w-full max-w-xl md:h-32" />
        <Skeleton className="h-5 w-64 max-w-full" />
        <Skeleton className="h-16 w-full max-w-lg" />
        <Skeleton className="h-[3.25rem] w-36 rounded-full" />
      </div>
    </div>
  )
}

export function RowsSkeleton() {
  return (
    <>
      {[0, 1].map((row) => (
        <div key={row} className="gutter overflow-hidden">
          <Skeleton className="mb-4 h-8 w-56" />
          <div className="flex gap-4 md:gap-5">
            {Array.from({ length: 10 }, (_, i) => (
              <div key={i} className={`shrink-0 ${SLOT.poster}`}>
                <Skeleton className="aspect-poster" />
                <Skeleton className="mt-2.5 h-4 w-3/4" />
              </div>
            ))}
          </div>
        </div>
      ))}
    </>
  )
}
