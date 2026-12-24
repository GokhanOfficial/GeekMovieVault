import { StrictMode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { render } from '@testing-library/react'
import CardImage from '../components/media/CardImage'

const POSTER = 'https://images.example.com/w342/a.jpg'
const SRC_SET = 'https://images.example.com/w185/a.jpg 185w, https://images.example.com/w342/a.jpg 342w'

function renderImage(complete: boolean) {
  vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(complete)
  const view = render(
    <StrictMode>
      <CardImage src={POSTER} srcSet={SRC_SET} alt="" />
    </StrictMode>,
  )
  return { img: view.container.querySelector('img')!, unmount: view.unmount }
}

afterEach(() => {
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
})
