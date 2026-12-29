import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import EpisodeBrowser from './EpisodeBrowser'
import type { Season } from '../../api/media'

const SEASONS: Season[] = [
  {
    season_number: 1,
    name: 'Season 1',
    episodes: [
      { episode_number: 1, name: 'S1E1', overview: 'One', still: 'https://images.example.com/s1e1.jpg', air_date: '2025-01-01', runtime: 45 },
    ],
  },
  {
    season_number: 2,
    name: 'Season 2',
    episodes: [
      { episode_number: 1, name: 'S2E1', overview: 'Two', still: 'https://images.example.com/s2e1.jpg', air_date: '2026-01-01', runtime: 45 },
    ],
  },
]

function Harness() {
  const [selected, setSelected] = useState(0)
  return (
    <EpisodeBrowser
      seasons={SEASONS}
      selectedSeason={selected}
      onSelectSeason={setSelected}
      progressMap={new Map()}
      watchedKeys={new Set()}
      onOpen={() => undefined}
    />
  )
}

afterEach(() => vi.restoreAllMocks())

describe('EpisodeBrowser season switch', () => {
  it('unmounts and cancels unfinished stills from the previous season when switching seasons', async () => {
    vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(false)
    const view = render(<Harness />)
    const s1Img = view.container.querySelector('img')!
    expect(s1Img).toHaveAttribute('src', 'https://images.example.com/s1e1.jpg')

    await userEvent.click(screen.getByRole('button', { name: 'Sezon 2' }))

    // The previous season's unfinished image must have been unmounted and cancelled.
    expect(s1Img.isConnected).toBe(false)
    expect(s1Img).not.toHaveAttribute('src')
    expect(s1Img).not.toHaveAttribute('srcset')

    const s2Img = view.container.querySelector('img')!
    expect(s2Img).toHaveAttribute('src', 'https://images.example.com/s2e1.jpg')
  })
})
