import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import { axe } from '../../test/axe'
import { renderWithRouter } from '../../test/render'
import { makeMediaItem } from '../../test/factories'
import MediaCard, { RatingBadge, TypeBadge, episodeHref, mediaHref } from './MediaCard'

/**
 * The catalogue card is the app's most repeated element, so its regressions are
 * the cheapest ones to get wrong and the most expensive in aggregate:
 *
 *  1. It used to be a `<div onClick>`. That removed the href, so the card was
 *     not focusable, not announced as a link, could not be middle-clicked or
 *     copied as a link, and could not be opened in a new tab. The single
 *     `getByRole('link')` assertions below are the guard.
 *  2. The image has no intrinsic size: without `width`/`height` the grid
 *     reflows as posters load (CLS), and without `loading="lazy"` a long shelf
 *     eagerly fetches dozens of images.
 *  3. A title with no votes rendered an empty "—" rating box. It must render
 *     nothing at all.
 *  4. `actions` (the favourite/remove buttons) must stay *outside* the anchor.
 *     Nested interactive content is invalid HTML and breaks keyboard
 *     activation, because activating the link also activates the button.
 */
describe('MediaCard navigation', () => {
  it('TestMediaCardRendersAnchorWithHref', () => {
    renderWithRouter(<MediaCard item={makeMediaItem({ id: 'tmdb:movie:7', title: 'Yedi', type: 'movie' })} />)

    const link = screen.getByRole('link', { name: /Yedi/ })
    expect(link).toHaveAttribute('href', '/media/tmdb:movie:7?type=movie')
    expect(link.tagName).toBe('A')
  })

  it('TestMediaCardLinkIsFocusableAndCarriesTheDetailLabel', () => {
    // The accessible name is on the link (not on the decorative image), which is
    // what a screen reader announces when the card is reached by keyboard.
    renderWithRouter(<MediaCard item={makeMediaItem({ id: 'tmdb:serie:7', title: 'Yedi', type: 'serie' })} />)

    const link = screen.getByRole('link')
    expect(link).toHaveAccessibleName('Yedi — Dizi detaylarını aç')
    expect(link).not.toHaveAttribute('tabindex', '-1')
  })

  it('TestMediaCardBuildsTheHrefFromIdAndType', () => {
    expect(mediaHref({ id: 'tmdb:anime:12', type: 'anime' })).toBe('/media/tmdb:anime:12?type=anime')
  })

  it('TestMediaCardHonoursAnExplicitToOverride', () => {
    // Episode shelves deep-link to the episode they name, so a card in the
    // "Yeni Bölümler" row has to land on S1E3, not just on the show.
    renderWithRouter(
      <MediaCard item={makeMediaItem({ id: 'tmdb:serie:12', type: 'serie' })} to="/media/tmdb:serie:12?type=serie&season=1&ep=3" />,
    )

    expect(screen.getByRole('link')).toHaveAttribute('href', '/media/tmdb:serie:12?type=serie&season=1&ep=3')
  })

  it('TestEpisodeHrefAppendsSeasonAndEpisode', () => {
    expect(episodeHref({ id: 'tmdb:serie:12', type: 'serie' }, 2, 5)).toBe(
      '/media/tmdb:serie:12?type=serie&season=2&ep=5',
    )
  })
})

describe('MediaCard image', () => {
  it('TestMediaCardImageIsLazyAndIntrinsicallySized', () => {
    // width/height are what reserve the box before the poster arrives; without
    // them the grid jumps on every image load.
    renderWithRouter(<MediaCard item={makeMediaItem({ poster: '/poster/a.jpg' })} />)

    const image = screen.getByRole('presentation', { hidden: true })
    expect(image.tagName).toBe('IMG')
    expect(image).toHaveAttribute('loading', 'lazy')
    expect(image).toHaveAttribute('width', '400')
    expect(image).toHaveAttribute('height', '600')
    expect(image).toHaveAttribute('src', '/poster/a.jpg')
  })

  it('TestMediaCardImageAlwaysHasAnAltAttribute', () => {
    // Empty alt is deliberate — the link already carries the accessible name,
    // so a repeated image description would be announced twice. What must never
    // happen is a *missing* alt, which screen readers read as the file name.
    renderWithRouter(<MediaCard item={makeMediaItem()} />)

    expect(screen.getByRole('presentation', { hidden: true })).toHaveAttribute('alt', '')
  })

  it('TestMediaCardBackdropVariantUsesBackdropDimensions', () => {
    renderWithRouter(
      <MediaCard item={makeMediaItem({ poster: '/p.jpg', backdrop: '/b.jpg' })} variant="backdrop" />,
    )

    const image = screen.getByRole('presentation', { hidden: true })
    expect(image).toHaveAttribute('src', '/b.jpg')
    expect(image).toHaveAttribute('width', '640')
    expect(image).toHaveAttribute('height', '360')
  })

  it('TestMediaCardFallsBackToPosterWhenBackdropIsEmpty', () => {
    renderWithRouter(
      <MediaCard item={makeMediaItem({ poster: '/p.jpg', backdrop: '' })} variant="backdrop" />,
    )

    expect(screen.getByRole('presentation', { hidden: true })).toHaveAttribute('src', '/p.jpg')
  })

  it('TestMediaCardRendersAPlaceholderWhenThereIsNoImage', () => {
    renderWithRouter(<MediaCard item={makeMediaItem({ poster: '', backdrop: '' })} />)

    expect(screen.getByText('Poster yok')).toBeInTheDocument()
    expect(screen.queryByRole('presentation', { hidden: true })).toBeNull()
  })
})

describe('RatingBadge', () => {
  it('TestRatingBadgeRendersNothingWhenThereAreNoVotes', () => {
    // The regression: vote_average === 0 produced a "—" box that read as a
    // data gap and pulled the eye away from real ratings.
    renderWithRouter(
      <MediaCard item={makeMediaItem({ vote_average: 0 })} badge={<RatingBadge value={0} />} />,
    )

    expect(screen.queryByText('0.0')).toBeNull()
    expect(screen.queryByText('—')).toBeNull()
  })

  it('TestRatingBadgeRendersOneDecimalWhenThereIsAVote', () => {
    renderWithRouter(
      <MediaCard item={makeMediaItem({ vote_average: 7.42 })} badge={<RatingBadge value={7.42} />} />,
    )

    const chip = screen.getByText('7.4')
    expect(chip).toBeInTheDocument()
    expect(screen.getByText('puan')).toHaveClass('sr-only')
  })
})

describe('MediaCard caption', () => {
  it('TestMediaCardSetsTheRatingAndTypeInTheCaptionInsteadOfOnTheArt', () => {
    const { container } = renderWithRouter(
      <MediaCard
        item={makeMediaItem({ year: '2019' })}
        badge={
          <>
            <TypeBadge type="serie" />
            <RatingBadge value={8.5} />
          </>
        }
      />,
    )
    const art = container.querySelector('.aspect-poster') as HTMLElement

    for (const text of ['2019', 'Dizi', '8.5']) expect(art.contains(screen.getByText(text))).toBe(false)
  })

  it('TestMediaCardKeepsOtherBadgesOnTheArt', () => {
    const { container } = renderWithRouter(<MediaCard item={makeMediaItem()} badge={<span>3. sıra</span>} />)

    expect(container.querySelector('.aspect-poster')).toContainElement(screen.getByText('3. sıra'))
  })

  it('TestMediaCardShowsTheItemsOwnRatingWithoutABadge', () => {
    renderWithRouter(<MediaCard item={makeMediaItem({ vote_average: 6.44 })} />)

    expect(screen.getByText('6.4')).toBeInTheDocument()
  })

  it('TestMediaCardKeepsTheSynopsisOutOfTheDocumentText', () => {
    // It is a hover hint drawn as generated content; real text here would be
    // announced and found on every card of a grid.
    const { container } = renderWithRouter(<MediaCard item={makeMediaItem({ overview: 'Uzun bir özet.' })} />)

    expect(container.textContent).not.toContain('Uzun bir özet.')
    expect(container.querySelector('[data-overview]')).toHaveAttribute('data-overview', 'Uzun bir özet.')
  })
})

describe('MediaCard actions', () => {
  it('TestMediaCardRendersActionsAsASiblingOfTheLink', () => {
    // Interactive content inside an <a> is invalid and swallows the keyboard
    // activation of the link, so the button is rendered next to it.
    renderWithRouter(
      <MediaCard item={makeMediaItem({ title: 'Yedi' })} actions={<button type="button">kaldır</button>} />,
    )

    const link = screen.getByRole('link', { name: /Yedi/ })
    const action = screen.getByRole('button', { name: 'kaldır' })
    expect(link.contains(action)).toBe(false)
    expect(within(link).queryByRole('button')).toBeNull()
  })
})

describe('MediaCard accessibility', () => {
  it('TestMediaCardHasNoAxeViolations', async () => {
    const { container } = renderWithRouter(
      <MediaCard
        item={makeMediaItem({ title: 'Yedi', vote_average: 8.1 })}
        badge={<RatingBadge value={8.1} />}
        caption="S1E1"
        actions={<button type="button" aria-label="favorilerden çıkar" />}
      />,
    )

    expect(await axe(container)).toHaveNoViolations()
  })
})
