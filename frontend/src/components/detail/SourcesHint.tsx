import type { SourceStreamState } from '../../hooks/useSourceStream'
import { emptySourcesMessage } from '../../lib/sourceCopy'
import { useT } from '../../i18n'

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
  const t = useT()
  const found = state.sources.length
  const answered = state.providers.filter((p) => p.state === 'ready').length
  const retry = (
    <button
      type="button"
      onClick={onRetry}
      className="inline-flex min-h-11 items-center font-semibold text-foreground underline decoration-primary underline-offset-4"
    >
      {t('common.retry')}
    </button>
  )

  const searchingLine = () => {
    const total = state.providers.length
    if (total === 0) {
      return found > 0 ? t('detail.sourcesHint.found', { count: found }) : t('detail.sourcesHint.searching')
    }
    return found > 0
      ? t('detail.sourcesHint.foundProgress', { count: found, answered, total })
      : t('detail.sourcesHint.searchingProgress', { answered, total })
  }

  if (!signedIn) return <p className="text-sm text-muted-foreground">{t('detail.sourcesHint.signIn')}</p>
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
  if (state.status === 'done') return <p className="text-sm text-muted-foreground">{t('detail.sourcesHint.ready', { count: found })}</p>
  return (
    <p className="text-sm text-muted-foreground">
      {searchingLine()}
    </p>
  )
}
