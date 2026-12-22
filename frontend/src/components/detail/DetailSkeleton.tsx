import { Skeleton } from '../ui/skeleton'
import { useT } from '../../i18n'

/** The stage's own proportions, so nothing jumps when the film arrives. */
export default function DetailSkeleton() {
  const t = useT()
  return (
    <div aria-busy="true">
      <p role="status" className="sr-only">
        {t('detail.page.loading')}
      </p>
      <div className="gutter flex min-h-[86svh] flex-col justify-end pb-10 pt-[calc(var(--header-h)+1rem)] md:pb-14">
        <Skeleton className="h-20 w-[min(34rem,85%)] md:h-36" />
        <div className="mt-6 grid gap-x-16 gap-y-6 lg:grid-cols-[auto_minmax(0,40rem)] lg:justify-between">
          <div className="order-2 lg:order-1">
            <Skeleton className="h-6 w-64" />
            <Skeleton className="mt-3 h-5 w-48" />
            <div className="mt-8 flex flex-wrap gap-4">
              <Skeleton className="h-[3.25rem] w-full rounded-full md:w-44" />
              <Skeleton className="h-[3.25rem] w-full rounded-full md:w-96" />
            </div>
          </div>
          <div className="order-1 w-full max-w-[40rem] space-y-3 lg:order-2 lg:w-[40rem]">
            <Skeleton className="h-7 w-1/2" />
            <Skeleton className="h-4 w-full" />
            <Skeleton className="h-4 w-full" />
            <Skeleton className="h-4 w-2/3" />
          </div>
        </div>
      </div>
      <div className="gutter flex gap-5 overflow-hidden pb-16">
        {Array.from({ length: 9 }, (_, i) => (
          <Skeleton key={i} className="aspect-[4/5] w-28 shrink-0 md:w-36" />
        ))}
      </div>
    </div>
  )
}
