import { useT } from '../../i18n'
import { cn } from '../../lib/utils'

/** Stands in for a page whose code is still on its way. `nested` inside a layout that already sets the margins. */
export default function RouteLoading({ nested = false }: { nested?: boolean }) {
  const t = useT()
  return (
    <div className={cn('py-12 text-muted-foreground', !nested && 'page')} role="status">
      {t('common.loadingEllipsis')}
    </div>
  )
}
