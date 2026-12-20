import type { SourceStreamState } from '../../hooks/useSourceStream'
import { emptySourcesMessage } from '../../lib/sourceCopy'

interface SourcesHintProps {
  state: SourceStreamState
  signedIn: boolean
  /** False while the sheet is open and says the same thing itself. */
  announce: boolean
  onRetry: () => void
}

/**
 * A film starts looking for its sources as soon as it opens, behind a closed
 * sheet. This is the line that says how that is going, failure included.
 */
export default function SourcesHint({ state, signedIn, announce, onRetry }: SourcesHintProps) {
  const found = state.sources.length
  const answered = state.providers.filter((p) => p.state === 'ready').length
  const retry = (
    <button
      type="button"
      onClick={onRetry}
      className="inline-flex min-h-11 items-center font-semibold text-foreground underline decoration-primary underline-offset-4"
    >
      Tekrar dene
    </button>
  )

  if (!signedIn) return <p className="text-sm text-muted-foreground">Kaynaklar için giriş yap.</p>
  if (state.status === 'error') {
    return (
      <div className="flex flex-wrap items-center gap-x-3 text-sm">
        <p role={announce ? 'alert' : undefined} className="text-destructive">
          {state.error}
        </p>
        {retry}
      </div>
    )
  }
  if (state.status === 'idle') return null
  if (state.status === 'done' && found === 0) {
    return (
      <div className="flex flex-wrap items-center gap-x-3 text-sm text-muted-foreground">
        <p>{emptySourcesMessage({ partial: state.partial, missing_providers: state.missing })}</p>
        {retry}
      </div>
    )
  }
  if (state.status === 'done') return <p className="text-sm text-muted-foreground">{found} kaynak hazır</p>
  return (
    <p className="text-sm text-muted-foreground">
      {found > 0 ? `${found} kaynak bulundu, arama sürüyor` : 'Kaynaklar aranıyor'}
      {state.providers.length > 0 && ` (${answered}/${state.providers.length})`}
    </p>
  )
}
