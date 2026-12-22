import { Loader2 } from 'lucide-react'
import type { Manifest } from '../../api/admin'
import { useT } from '../../i18n'
import { Button } from '../ui/button'
import { hostOf } from './format'

interface HashMismatchBannerProps {
  entries: { manifest: Manifest; errorCount: number }[]
  busyId: string | null
  approvingId: string | null
  onApprove: (manifest: Manifest) => void
}

/** The one thing on this page that needs a decision, so it is the one thing that is lit. */
export function HashMismatchBanner({ entries, busyId, approvingId, onApprove }: HashMismatchBannerProps) {
  const t = useT()
  const total = entries.reduce((sum, entry) => sum + entry.errorCount, 0)
  return (
    <div
      data-testid="hash-mismatch-banner"
      role="status"
      className="grid gap-x-12 gap-y-5 rounded-lg bg-primary/[0.12] p-6 shadow-[inset_0_0_0_1px_hsl(var(--primary)/0.35)] lg:grid-cols-[minmax(0,1fr)_auto] lg:items-center lg:p-8"
    >
      <div>
        <h2 className="display-title text-4xl text-primary">{t('admin.hashBanner.title', { count: total })}</h2>
        <p className="mt-3 max-w-[72ch] text-sm">
          {t('admin.hashBanner.description', {
            count: total,
            inManifests: t('admin.hashBanner.inManifests', { count: entries.length }),
          })}
        </p>
      </div>
      <div className="flex flex-wrap gap-2 lg:flex-col lg:items-stretch">
        {entries.map(({ manifest, errorCount }) => {
          const approving = approvingId === manifest.id
          return (
            <Button
              key={manifest.id}
              className="max-w-full whitespace-normal"
              disabled={busyId === manifest.id}
              onClick={() => onApprove(manifest)}
            >
              {approving ? (
                <>
                  <Loader2 className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />
                  {t('admin.hashBanner.approving')}
                </>
              ) : (
                t('admin.hashBanner.approve', { name: manifest.label || hostOf(manifest.url), count: errorCount })
              )}
            </Button>
          )
        })}
      </div>
    </div>
  )
}
