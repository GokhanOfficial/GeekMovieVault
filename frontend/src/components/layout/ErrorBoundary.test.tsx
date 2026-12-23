import { Suspense } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import ErrorBoundary from './ErrorBoundary'
import { lazyRoute } from '../../lib/lazyRoute'
import { reloadPage } from '../../lib/reload'
import { t } from '../../i18n'

vi.mock('../../lib/reload', () => ({ reloadPage: vi.fn() }))

function Broken(): never {
  throw new Error('broken render')
}

/** A fresh lazy component per call: React.lazy remembers a rejection. */
function renderMissingChunk() {
  const Page = lazyRoute(() => Promise.reject(new TypeError('Failed to fetch dynamically imported module')))
  return render(
    <ErrorBoundary>
      <Suspense fallback={null}>
        <Page />
      </Suspense>
    </ErrorBoundary>,
  )
}

const crashTitle = () => screen.findByRole('heading', { name: t('common.crash.title') })

beforeEach(() => {
  sessionStorage.clear()
  vi.mocked(reloadPage).mockClear()
  vi.spyOn(console, 'error').mockImplementation(() => undefined)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('ErrorBoundary', () => {
  it('TestErrorBoundaryShowsTheFallbackForARenderErrorWithoutReloading', async () => {
    render(
      <ErrorBoundary>
        <Broken />
      </ErrorBoundary>,
    )

    expect(screen.getByRole('alert')).toHaveTextContent(t('common.crash.description'))
    expect(reloadPage).not.toHaveBeenCalled()
    expect(console.error).toHaveBeenCalled()

    await userEvent.click(screen.getByRole('button', { name: t('common.crash.reload') }))
    expect(reloadPage).toHaveBeenCalledTimes(1)
  })

  it('TestErrorBoundaryReloadsOnceForAMissingChunk', async () => {
    const first = renderMissingChunk()
    await crashTitle()
    expect(reloadPage).toHaveBeenCalledTimes(1)
    first.unmount()

    // What the reloaded page meets when the chunk is still missing.
    renderMissingChunk()
    await crashTitle()
    expect(reloadPage).toHaveBeenCalledTimes(1)
  })

  it('TestErrorBoundaryDoesNotReloadWhenSessionStorageIsBroken', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })

    renderMissingChunk()

    await crashTitle()
    expect(reloadPage).not.toHaveBeenCalled()
  })

  it('TestErrorBoundaryNeverReloadsWhileAVideoIsPlaying', async () => {
    const video = document.body.appendChild(document.createElement('video'))
    Object.defineProperty(video, 'paused', { value: false })
    try {
      renderMissingChunk()
      await crashTitle()
      expect(reloadPage).not.toHaveBeenCalled()
    } finally {
      video.remove()
    }
  })
})
