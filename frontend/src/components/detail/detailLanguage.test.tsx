import { afterEach, describe, expect, it } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import { registerLocale, resetI18n, setLanguage } from '../../i18n'
import tr from '../../i18n/locales/tr'
import { makeEpisode, makeSeason } from '../../test/factories'
import EpisodeBrowser from './EpisodeBrowser'
import { primaryAction } from './primaryAction'

const standIn = {
  ...tr,
  detail: {
    ...tr.detail,
    action: { ...tr.detail.action, watchEpisode: 'Play S{season} E{episode}' },
    episodes: { ...tr.detail.episodes, heading: 'Episodes', markSeason: 'Mark season' },
    season: { ...tr.detail.season, label: 'Season {season}' },
  },
}

const seasons = [makeSeason({ season_number: 1, episodes: [makeEpisode({ episode_number: 3 })] })]
const episodes = [{ seasonNumber: 1, episodeNumber: 3, name: '', still: '' }]
const action = () => primaryAction({ type: 'serie', episodes, latest: null, progressMap: new Map() }).label

afterEach(() => act(() => resetI18n()))

describe('detail language', () => {
  it('TestDetailRerendersInTheChosenLanguageWithoutTurkishSuffixes', async () => {
    registerLocale('en', async () => ({ default: standIn }))
    render(
      <EpisodeBrowser
        seasons={seasons}
        selectedSeason={0}
        onSelectSeason={() => {}}
        progressMap={new Map()}
        watchedKeys={new Set()}
        onMark={() => {}}
        onOpen={() => {}}
      />,
    )
    expect(screen.getByRole('heading', { name: 'Bölümler' })).toBeInTheDocument()
    expect(action()).toBe("S1 B3'ü izle")

    await act(async () => {
      await setLanguage('en')
    })

    expect(screen.getByRole('heading', { name: 'Episodes' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Mark season' })).toBeInTheDocument()
    expect(action()).toBe('Play S1 E3')
  })
})
