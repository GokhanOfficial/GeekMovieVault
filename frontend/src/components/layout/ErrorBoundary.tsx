import { Component, type ErrorInfo, type ReactNode } from 'react'
import { useT } from '../../i18n/react'
import { ChunkLoadError, isVideoPlaying } from '../../lib/lazyRoute'
import { reloadPage } from '../../lib/reload'
import { Button } from '../ui/button'
import { EmptyState } from '../ui/empty-state'

const RELOADED_AT_KEY = 'gmv_chunk_reload_at'
/** A chunk that is still missing after a reload must not reload the page again and again. */
const RELOAD_COOLDOWN_MS = 5 * 60_000

/** True once per cooldown. Without storage there is no loop guard, so never. */
function claimAutoReload(): boolean {
  try {
    const last = Number(sessionStorage.getItem(RELOADED_AT_KEY))
    if (last && Date.now() - last < RELOAD_COOLDOWN_MS) return false
    sessionStorage.setItem(RELOADED_AT_KEY, String(Date.now()))
    return true
  } catch {
    return false
  }
}

/** Uses no React context: it also stands in when a provider is what failed. */
function CrashScreen() {
  const t = useT()
  return (
    <div className="page">
      <EmptyState
        role="alert"
        as="h1"
        title={t('common.crash.title')}
        description={t('common.crash.description')}
        action={<Button onClick={reloadPage}>{t('common.crash.reload')}</Button>}
      />
    </div>
  )
}

interface Props {
  /** A change clears the error, e.g. the route's pathname. */
  resetKey?: string
  children: ReactNode
}

interface State {
  resetKey?: string
  failed: boolean
}

export default class ErrorBoundary extends Component<Props, State> {
  state: State = { resetKey: this.props.resetKey, failed: false }

  // Not componentDidUpdate: that would also clear an error thrown by the navigation itself.
  static getDerivedStateFromProps(props: Props, state: State): State | null {
    return props.resetKey === state.resetKey ? null : { resetKey: props.resetKey, failed: false }
  }

  static getDerivedStateFromError(): Partial<State> {
    return { failed: true }
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    console.error(error, error instanceof ChunkLoadError ? error.reason : '', info.componentStack)
    if (error instanceof ChunkLoadError && !error.duringPlayback && !isVideoPlaying() && claimAutoReload()) {
      reloadPage()
    }
  }

  render() {
    return this.state.failed ? <CrashScreen /> : this.props.children
  }
}
