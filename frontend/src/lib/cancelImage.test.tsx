import { StrictMode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, render } from '@testing-library/react'
import CardImage from '../components/media/CardImage'
import { isArtworkPaused, pauseUnfinishedImages } from './cancelImage'

const POSTER = 'https://images.example.com/w342/a.jpg'
const POSTER_B = 'https://images.example.com/w342/b.jpg'
const SRC_SET = 'https://images.example.com/w185/a.jpg 185w, https://images.example.com/w342/a.jpg 342w'

function renderImage(complete: boolean, src = POSTER, srcSet = SRC_SET) {
  vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(complete)
  const view = render(
    <StrictMode>
      <CardImage src={src} srcSet={srcSet} alt="" />
    </StrictMode>,
  )
  return { img: view.container.querySelector('img')!, ...view }
}

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('cancelUnfinishedImage', () => {
  it('TestCancelUnfinishedImageGivesUpTheDownloadWhenThePictureLeaves', () => {
    const { img, unmount } = renderImage(false)
    // StrictMode has already run the cleanup once; the picture must have survived it.
    expect(img).toHaveAttribute('src', POSTER)
    expect(img).toHaveAttribute('srcset', SRC_SET)

    unmount()
    expect(img).not.toHaveAttribute('src')
    expect(img).not.toHaveAttribute('srcset')
  })

  it('TestCancelUnfinishedImageLeavesAFinishedPictureAlone', () => {
    const { img, unmount } = renderImage(true)
    unmount()
    expect(img).toHaveAttribute('src', POSTER)
    expect(img).toHaveAttribute('srcset', SRC_SET)
  })

  it('TestPauseUnfinishedImagesPausesSrcAndSrcSetAndResumesWithoutClobberingUpdates', () => {
    const first = renderImage(false, POSTER, SRC_SET)
    const release = pauseUnfinishedImages(5_000)

    expect(isArtworkPaused()).toBe(true)
    expect(first.img).not.toHaveAttribute('src')
    expect(first.img).not.toHaveAttribute('srcset')

    // A new unfinished image mounted while paused is also held until release.
    const second = render(<CardImage src={POSTER_B} alt="" />)
    const secondImg = second.container.querySelector('img')!
    expect(secondImg).not.toHaveAttribute('src')

    // If React updates src on the first image while paused, resume must keep the newer value.
    first.img.setAttribute('src', POSTER_B)

    release()
    expect(isArtworkPaused()).toBe(false)
    expect(first.img).toHaveAttribute('src', POSTER_B)
    expect(first.img).toHaveAttribute('srcset', SRC_SET)
    expect(secondImg).toHaveAttribute('src', POSTER_B)

    first.unmount()
    second.unmount()
  })

  it('TestPauseUnfinishedImagesAutoReleasesOnSafetyTimeout', () => {
    vi.useFakeTimers()
    const { img, unmount } = renderImage(false)
    pauseUnfinishedImages(500)

    expect(isArtworkPaused()).toBe(true)
    expect(img).not.toHaveAttribute('src')

    act(() => {
      vi.advanceTimersByTime(500)
    })

    expect(isArtworkPaused()).toBe(false)
    expect(img).toHaveAttribute('src', POSTER)
    expect(img).toHaveAttribute('srcset', SRC_SET)
    unmount()
  })

  it('TestOnlineEventRetriesBrokenImagesAndSkipsLoadedOnes', () => {
    vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(true)
    const broken = render(<CardImage src={POSTER} srcSet={SRC_SET} alt="" />)
    const brokenImg = broken.container.querySelector('img')!
    Object.defineProperty(brokenImg, 'naturalWidth', { configurable: true, get: () => 0 })

    const loaded = render(<CardImage src={POSTER_B} alt="" />)
    const loadedImg = loaded.container.querySelector('img')!
    Object.defineProperty(loadedImg, 'naturalWidth', { configurable: true, get: () => 342 })

    const brokenSet = vi.spyOn(brokenImg, 'setAttribute')
    const loadedSet = vi.spyOn(loadedImg, 'setAttribute')

    window.dispatchEvent(new Event('online'))

    expect(brokenSet).toHaveBeenCalledWith('src', POSTER)
    expect(brokenSet).toHaveBeenCalledWith('srcset', SRC_SET)
    expect(loadedSet).not.toHaveBeenCalled()

    broken.unmount()
    loaded.unmount()
  })

  it('TestOverlappingHoldsCannotExceedContinuousPauseCeilingAndFreshSearchGetsNewWindow', () => {
    vi.useFakeTimers()
    const { img, unmount } = renderImage(false)

    // Repeated overlapping 8s holds every 7s used to suspend artwork for 70+ seconds.
    pauseUnfinishedImages(8_000)
    expect(isArtworkPaused()).toBe(true)
    expect(img).not.toHaveAttribute('src')

    for (let step = 0; step < 3; step += 1) {
      act(() => {
        vi.advanceTimersByTime(7_000)
      })
      if (step < 2) {
        expect(isArtworkPaused()).toBe(true)
        pauseUnfinishedImages(8_000)
      }
    }

    // By 21s elapsed (past the 20s continuous pause ceiling), artwork must have resumed.
    expect(isArtworkPaused()).toBe(false)
    expect(img).toHaveAttribute('src', POSTER)
    expect(img).toHaveAttribute('srcset', SRC_SET)

    // After artwork has resumed, a fresh user search gets its own full 8s hold window.
    const releaseFresh = pauseUnfinishedImages(8_000)
    expect(isArtworkPaused()).toBe(true)
    expect(img).not.toHaveAttribute('src')

    act(() => {
      vi.advanceTimersByTime(7_500)
    })
    expect(isArtworkPaused()).toBe(true)

    act(() => {
      vi.advanceTimersByTime(500)
    })
    expect(isArtworkPaused()).toBe(false)
    expect(img).toHaveAttribute('src', POSTER)

    releaseFresh()
    unmount()
  })
})
